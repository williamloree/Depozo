package ci

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

// DatabaseKinds are the ones Depozo can add to an environment.
var DatabaseKinds = []string{"postgres", "redis"}

const keptDumps = 7

type database struct{ Kind, password string }

func (b database) variable() string {
	if b.Kind == "redis" {
		return "REDIS_URL"
	}
	return "DATABASE_URL"
}

func (b database) url() string {
	if b.Kind == "redis" {
		return "redis://:" + b.password + "@redis:6379"
	}
	return "postgres://app:" + b.password + "@postgres:5432/app"
}

func (d *Deployer) databases(env int64) ([]database, error) {
	type row struct {
		kind   string
		sealed []byte
	}
	rows, err := store.List(d.DB, func(s store.Scanner) (row, error) {
		var r row
		return r, s.Scan(&r.kind, &r.sealed)
	}, "SELECT kind, password FROM databases WHERE env_id = ? ORDER BY kind", env)
	var out []database
	for _, r := range rows {
		p, err := d.Box.Open(r.sealed)
		if err != nil {
			return nil, err
		}
		out = append(out, database{r.kind, p})
	}
	return out, err
}

// Databases lists the kinds an environment has.
func (d *Deployer) Databases(env int64) ([]string, error) {
	return store.List(d.DB, func(s store.Scanner) (k string, err error) { return k, s.Scan(&k) }, "SELECT kind FROM databases WHERE env_id = ? ORDER BY kind", env)
}

// AddDatabase is picked up by the next deployment.
func (d *Deployer) AddDatabase(env int64, kind string) error {
	_, err := d.DB.Exec("INSERT INTO databases(env_id, kind, password) VALUES (?,?,?) ON CONFLICT DO NOTHING", env, kind, d.Box.Seal(auth.Hash(auth.NewKey(""))[:32]))
	return err
}

func (d *Deployer) dbName(env int64, kind string) string {
	return d.name(fmt.Sprintf("e%d-db-%s", env, kind))
}

func (d *Deployer) ensureDatabase(ctx context.Context, e store.Env, b database) error {
	name := d.dbName(e.ID, b.Kind)
	err := d.Docker.call(ctx, "POST", "/containers/"+name+"/start", nil, nil)
	if isCode(err, 404) {
		image, folder, env := "postgres:17-alpine", "/var/lib/postgresql/data", []string{"POSTGRES_USER=app", "POSTGRES_DB=app", "POSTGRES_PASSWORD=" + b.password}
		var cmd []string
		if b.Kind == "redis" {
			image, folder, env = "redis:8-alpine", "/data", []string{"REDISCLI_AUTH=" + b.password}
			cmd = []string{"redis-server", "--appendonly", "yes", "--requirepass", b.password}
		}
		if err := d.Docker.Pull(ctx, image); err != nil {
			return err
		}
		volume := d.volumeName(e.ID, "db-"+b.Kind)
		if err := d.Docker.call(ctx, "POST", "/volumes/create", map[string]any{"Name": volume, "Labels": d.labels(e.ID)}, nil); err != nil {
			return err
		}
		body := map[string]any{
			"Image": image, "Env": env, "Labels": d.labels(e.ID, "depozo.service", b.Kind),
			"HostConfig": map[string]any{
				"Mounts":      []any{map[string]any{"Type": "volume", "Source": volume, "Target": folder}},
				"NetworkMode": d.envNet(e.ID), "RestartPolicy": map[string]any{"Name": "unless-stopped"}, "LogConfig": logConfig,
				"Memory": int64(512 << 20), "SecurityOpt": []string{"no-new-privileges"},
			},
			"NetworkingConfig": map[string]any{"EndpointsConfig": map[string]any{d.envNet(e.ID): map[string]any{"Aliases": []string{b.Kind}}}},
		}
		if cmd != nil {
			body["Cmd"] = cmd
		}
		if err := d.Docker.call(ctx, "POST", "/containers/create?name="+name, body, nil); err != nil {
			return err
		}
		err = d.Docker.call(ctx, "POST", "/containers/"+name+"/start", nil, nil)
	}
	if err != nil {
		return err
	}
	// Over TCP: during its first start, Postgres only answers on its own socket.
	check := []string{"pg_isready", "-h", "127.0.0.1", "-U", "app", "-d", "app"}
	if b.Kind == "redis" {
		check = []string{"sh", "-c", "redis-cli ping | grep -q PONG"}
	}
	for range 60 {
		if code, err := d.Docker.Exec(ctx, name, io.Discard, io.Discard, check...); err == nil && code == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("the database %s does not answer", b.Kind)
}

func (d *Deployer) dumps(env int64) string { return filepath.Join(d.DumpDir, fmt.Sprint(env)) }

var dumpRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{6}\.sql\.gz$`)

// Dump is one saved copy of a Postgres database.
type Dump struct {
	Name string
	Size int64
	Time int64
}

func (d *Deployer) Dumps(env int64) ([]Dump, error) {
	es, err := os.ReadDir(d.dumps(env))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var out []Dump
	for _, f := range es {
		if st, err := f.Info(); err == nil && dumpRe.MatchString(f.Name()) {
			out = append(out, Dump{f.Name(), st.Size(), st.ModTime().Unix()})
		}
	}
	slices.Reverse(out)
	return out, err
}

func (d *Deployer) OpenDump(env int64, name string) (*os.File, error) {
	if !dumpRe.MatchString(name) {
		return nil, os.ErrNotExist
	}
	return os.Open(filepath.Join(d.dumps(env), name))
}

// Save writes a copy of the database, whole or not at all.
func (d *Deployer) Save(ctx context.Context, env int64) error {
	dir := d.dumps(env)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "new-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	gz := gzip.NewWriter(f)
	var msg bytes.Buffer
	code, err := d.Docker.Exec(ctx, d.dbName(env, "postgres"), gz, &msg, "pg_dump", "-U", "app", "-d", "app", "--clean", "--if-exists", "--no-owner")
	if err == nil && code != 0 {
		err = fmt.Errorf("pg_dump: %s", strings.TrimSpace(msg.String()))
	}
	if err := errors.Join(err, gz.Close(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, time.Now().UTC().Format("2006-01-02_150405")+".sql.gz")); err != nil {
		return err
	}
	old, err := d.Dumps(env)
	for i, x := range old {
		if i >= keptDumps {
			err = errors.Join(err, os.Remove(filepath.Join(dir, x.Name)))
		}
	}
	return err
}

// Restore replaces the content of the database, after saving it.
func (d *Deployer) Restore(ctx context.Context, env int64, name string) error {
	if err := d.lock(ctx, 5*time.Second); err != nil {
		return err
	}
	defer d.work.Unlock()
	f, err := d.OpenDump(env, name)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "restore-") // tar wants the size first
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, gz)
	if err != nil {
		return err
	}
	tmp.Seek(0, io.SeekStart)
	if err := d.Save(ctx, env); err != nil { // f is open: rotation cannot take it away
		return err
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := tw.WriteHeader(&tar.Header{Name: "depozo-restore.sql", Mode: 0o644, Size: n})
		if err == nil {
			_, err = io.Copy(tw, tmp)
		}
		pw.CloseWithError(errors.Join(err, tw.Close()))
	}()
	id := d.dbName(env, "postgres")
	err = d.Docker.CopyIn(ctx, id, "/tmp", pr)
	pr.CloseWithError(errors.New("copy ended"))
	if err != nil {
		return err
	}
	var msg bytes.Buffer
	code, err := d.Docker.Exec(ctx, id, io.Discard, &msg, "sh", "-c", "psql -q -U app -d app -v ON_ERROR_STOP=1 --single-transaction -f /tmp/depozo-restore.sql; c=$?; rm -f /tmp/depozo-restore.sql; exit $c")
	if err == nil && code != 0 {
		err = fmt.Errorf("psql: %s", strings.TrimSpace(msg.String()))
	}
	return err
}

// nightly saves the databases whose last copy is a day old.
func (d *Deployer) nightly(ctx context.Context) {
	ids, err := store.List(d.DB, func(s store.Scanner) (n int64, err error) { return n, s.Scan(&n) }, "SELECT b.env_id FROM databases b JOIN envs e ON e.id = b.env_id WHERE b.kind = 'postgres' AND e.stopped = 0")
	if err != nil {
		slog.Error("dumps", "err", err)
	}
	for _, id := range ids {
		if last, _ := d.Dumps(id); len(last) > 0 && time.Since(time.Unix(last[0].Time, 0)) < 24*time.Hour {
			continue
		}
		if err := d.Save(ctx, id); err != nil {
			slog.Error("dump", "env", id, "err", err)
		}
	}
}
