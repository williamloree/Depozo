package ci

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/s3"
	"github.com/williamloree/depozo/internal/store"
)

func (d *Deployer) saves(env int64) string { return filepath.Join(d.SaveDir, fmt.Sprint(env)) }

// away is the folder of an environment in the remote storage. A later one with the same name must not find the copies.
func away(e store.Env) string { return fmt.Sprintf("%s-%d/", e.Host, e.CreatedAt) }

const saveTime = "2006-01-02_150405"

// The first versions of Depozo only wrote the database, as .sql.gz.
var saveRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}_\d{6})\.(sql|tar)\.gz$`)

// ErrNothing says that an environment has no database and no folder to keep.
var ErrNothing = errors.New("there is nothing to save here: no database and no folder to keep")

// Save is one copy of the data of an environment.
type Save struct {
	Name       string
	Size, Time int64
	Here, Away bool // on this server, in the remote storage
}

// Setting reads an encrypted setting of the server into out, and reports whether it exists.
func (d *Deployer) Setting(key string, out any) bool {
	var sealed []byte
	if d.DB.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&sealed) != nil {
		return false
	}
	src, err := d.Box.Open(sealed)
	return err == nil && json.Unmarshal([]byte(src), out) == nil
}

// SetSetting writes a setting; nil removes it.
func (d *Deployer) SetSetting(key string, v any) error {
	if v == nil {
		_, err := d.DB.Exec("DELETE FROM settings WHERE key = ?", key)
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = d.DB.Exec("INSERT INTO settings(key, value) VALUES (?,?) ON CONFLICT DO UPDATE SET value = excluded.value", key, d.Box.Seal(string(b)))
	return err
}

// Bucket is the remote storage, or nil.
func (d *Deployer) Bucket() *s3.Bucket {
	var b s3.Bucket
	if !d.Setting("storage", &b) {
		return nil
	}
	return &b
}

func (d *Deployer) local(env int64) (map[string]Save, error) {
	es, err := os.ReadDir(d.saves(env))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	m := map[string]Save{}
	for _, f := range es {
		if st, err := f.Info(); err == nil && saveRe.MatchString(f.Name()) {
			m[f.Name()] = Save{Name: f.Name(), Size: st.Size(), Here: true}
		}
	}
	return m, err
}

// Saves lists the copies, newest first. The list is still useful when the remote storage fails.
func (d *Deployer) Saves(ctx context.Context, e store.Env) ([]Save, error) {
	m, err := d.local(e.ID)
	if b := d.Bucket(); b != nil {
		ctx, stop := context.WithTimeout(ctx, 8*time.Second)
		defer stop()
		list, remote := b.List(ctx, away(e))
		err = errors.Join(err, remote)
		for _, o := range list {
			name := strings.TrimPrefix(o.Key, away(e))
			if saveRe.MatchString(name) {
				x := m[name]
				m[name] = Save{Name: name, Size: o.Size, Here: x.Here, Away: true}
			}
		}
	}
	var out []Save
	for _, x := range m {
		at, _ := time.Parse(saveTime, saveRe.FindStringSubmatch(x.Name)[1])
		x.Time = at.Unix()
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Save) int { return cmp.Compare(b.Name, a.Name) })
	return out, err
}

// OpenSave opens a copy, after bringing it back from the remote storage when needed.
func (d *Deployer) OpenSave(ctx context.Context, e store.Env, name string) (*os.File, error) {
	if !saveRe.MatchString(name) {
		return nil, os.ErrNotExist
	}
	file := filepath.Join(d.saves(e.ID), name)
	f, err := os.Open(file)
	b := d.Bucket()
	if !errors.Is(err, os.ErrNotExist) || b == nil {
		return f, err
	}
	r, err := b.Get(ctx, away(e)+name)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if err := os.MkdirAll(d.saves(e.ID), 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(d.saves(e.ID), "new-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, r)
	if err := errors.Join(err, tmp.Close(), os.Rename(tmp.Name(), file)); err != nil {
		return nil, err
	}
	return os.Open(file)
}

// Save copies the databases and the kept folders of an environment, here and in the remote storage.
func (d *Deployer) Save(ctx context.Context, e store.Env, wait time.Duration) error {
	if err := d.lock(ctx, wait); err != nil {
		return err
	}
	name, err := d.save(ctx, e)
	d.work.Unlock()
	if errors.Is(err, ErrNothing) {
		return err
	}
	if err == nil {
		err = d.send(ctx, e, name)
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	_, bad := d.DB.Exec("UPDATE envs SET saved_at = ?, save_error = ? WHERE id = ?", store.Now(), msg, e.ID)
	return errors.Join(err, bad)
}

// save writes one copy on this server, whole or not at all. The caller holds the containers.
func (d *Deployer) save(ctx context.Context, e store.Env) (string, error) {
	kinds, err := d.Databases(e.ID)
	if err != nil {
		return "", err
	}
	volumes, err := d.volumes(ctx, e.ID)
	if err != nil {
		return "", err
	}
	sql := slices.Contains(kinds, "postgres")
	if !sql && len(volumes) == 0 {
		return "", ErrNothing
	}
	dir := d.saves(e.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "new-")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if sql {
		if err := d.dump(ctx, e.ID, tw, dir); err != nil {
			return "", err
		}
	}
	if len(volumes) > 0 {
		if err := d.copyFolders(ctx, e.ID, volumes, tw); err != nil {
			return "", err
		}
	}
	if err := errors.Join(tw.Close(), gz.Close(), f.Close()); err != nil {
		return "", err
	}
	name := time.Now().UTC().Format(saveTime) + ".tar.gz"
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return "", err
	}
	old, err := d.local(e.ID)
	for _, n := range tooMany(old, e.SaveKeep) {
		err = errors.Join(err, os.Remove(filepath.Join(dir, n)))
	}
	return name, err
}

// tooMany names the oldest copies beyond keep.
func tooMany[T any](have map[string]T, keep int) []string {
	names := make([]string, 0, len(have))
	for n := range have {
		names = append(names, n)
	}
	slices.Sort(names)
	return names[:max(0, len(names)-max(1, keep))]
}

func (d *Deployer) send(ctx context.Context, e store.Env, name string) error {
	b := d.Bucket()
	if b == nil {
		return nil
	}
	ctx, stop := context.WithTimeout(ctx, 2*time.Hour)
	defer stop()
	f, err := os.Open(filepath.Join(d.saves(e.ID), name))
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := b.Put(ctx, away(e)+name, f, st.Size()); err != nil {
		return err
	}
	return Rotate(ctx, *b, away(e), e.SaveKeep)
}

// Rotate deletes the oldest remote copies under a prefix.
func Rotate(ctx context.Context, b s3.Bucket, prefix string, keep int) error {
	list, err := b.List(ctx, prefix)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, o := range list {
		if saveRe.MatchString(strings.TrimPrefix(o.Key, prefix)) {
			have[o.Key] = true
		}
	}
	for _, k := range tooMany(have, keep) {
		if err := b.Delete(ctx, k); err != nil {
			return err
		}
	}
	return nil
}

// dump adds postgres.sql to a copy.
func (d *Deployer) dump(ctx context.Context, env int64, tw *tar.Writer, dir string) error {
	f, err := os.CreateTemp(dir, "new-") // tar wants the size first
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	var msg bytes.Buffer
	code, err := d.Docker.Exec(ctx, d.dbName(env, "postgres"), f, &msg, "pg_dump", "-U", "app", "-d", "app", "--clean", "--if-exists", "--no-owner")
	if err == nil && code != 0 {
		err = fmt.Errorf("pg_dump: %s", strings.TrimSpace(msg.String()))
	}
	if err != nil {
		return err
	}
	return addFile(tw, "postgres.sql", f)
}

func addFile(tw *tar.Writer, name string, f *os.File) error {
	n, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: n, ModTime: time.Now()}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

// volumes maps a short name to each kept folder. Databases are saved another way.
func (d *Deployer) volumes(ctx context.Context, env int64) (map[string]string, error) {
	f, _ := json.Marshal(map[string][]string{"label": {"depozo.app=" + d.Label, fmt.Sprint("depozo.env=", env)}})
	var vs struct{ Volumes []struct{ Name string } }
	err := d.Docker.call(ctx, "GET", "/volumes?filters="+url.QueryEscape(string(f)), nil, &vs)
	m := map[string]string{}
	for _, v := range vs.Volumes {
		if short := strings.TrimPrefix(v.Name, d.volumeName(env, "")); short != v.Name && !strings.HasPrefix(short, "db-") {
			m[short] = v.Name
		}
	}
	return m, err
}

// shelf is a container that only holds the kept folders, under /folders.
func (d *Deployer) shelf(ctx context.Context, volumes map[string]string) (id string, done func(), err error) {
	label := d.Label + "-save"
	done = func() {
		c, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer stop()
		if err := d.Docker.Clean(c, label); err != nil {
			slog.Warn("backup cleanup", "err", err)
		}
	}
	done()
	if err := d.Docker.Pull(ctx, proxyImage); err != nil { // already here, and it has a shell
		return "", done, err
	}
	var mounts []any
	for short, v := range volumes {
		mounts = append(mounts, map[string]any{"Type": "volume", "Source": v, "Target": "/folders/" + short})
	}
	var out struct{ ID string }
	err = d.Docker.call(ctx, "POST", "/containers/create", map[string]any{
		"Image": proxyImage, "Entrypoint": []string{"sh", "-ec"}, "Cmd": []string{"find /folders -mindepth 2 -delete"}, "User": "0:0", "Labels": map[string]string{"depozo": label},
		"HostConfig": map[string]any{"Mounts": mounts, "NetworkMode": "none", "LogConfig": logConfig, "SecurityOpt": []string{"no-new-privileges"}},
	}, &out)
	return out.ID, done, err
}

// copyFolders freezes the application meanwhile: a file copied while it changes could be useless.
func (d *Deployer) copyFolders(ctx context.Context, env int64, volumes map[string]string, tw *tar.Writer) error {
	id, done, err := d.shelf(ctx, volumes)
	defer done()
	if err != nil {
		return err
	}
	cs, err := d.containers(ctx, env)
	if err != nil {
		return err
	}
	defer d.unpause(ctx, env)
	for _, c := range cs {
		if c.State == "running" && c.Labels["depozo.deploy"] != "" {
			if err := d.Docker.call(ctx, "POST", "/containers/"+c.ID+"/pause", nil, nil); err != nil {
				return err
			}
		}
	}
	r, err := d.Docker.CopyOut(ctx, id, "/folders")
	if err != nil {
		return err
	}
	defer r.Close()
	for tr := tar.NewReader(r); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		h.Format = tar.FormatPAX
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(tw, tr); err != nil {
			return err
		}
	}
}

// unpause wakes the containers of one environment, or of all when env is 0.
func (d *Deployer) unpause(ctx context.Context, env int64) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer stop()
	cs, err := d.containers(ctx, env)
	for _, c := range cs {
		if c.State == "paused" {
			err = errors.Join(err, d.Docker.call(ctx, "POST", "/containers/"+c.ID+"/unpause", nil, nil))
		}
	}
	if err != nil {
		slog.Error("backup: a container may still be frozen", "env", env, "err", err)
	}
}

// Restore replaces the data of an environment, after saving it.
func (d *Deployer) Restore(ctx context.Context, e store.Env, name string) error {
	f, err := d.OpenSave(ctx, e, name)
	if err != nil {
		return err
	}
	defer f.Close()
	sql, err := os.CreateTemp("", "restore-")
	if err != nil {
		return err
	}
	defer os.Remove(sql.Name())
	defer sql.Close()
	folders := false
	// A first look at the whole file: a damaged copy must not erase anything.
	err = d.read(f, name, func(h *tar.Header, r io.Reader) error {
		folders = folders || strings.HasPrefix(h.Name, "folders/")
		if h.Name != "postgres.sql" {
			return nil
		}
		_, err := io.Copy(sql, r)
		return err
	})
	if err != nil {
		return fmt.Errorf("this copy is damaged: %w", err)
	}
	if err := d.lock(ctx, 5*time.Second); err != nil {
		return err
	}
	defer d.work.Unlock()
	if _, err := d.save(ctx, e); err != nil && !errors.Is(err, ErrNothing) { // f is open: rotation cannot take it away
		return err
	}
	cs, err := d.containers(ctx, e.ID)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.State != "running" || c.Labels["depozo.deploy"] == "" {
			continue
		}
		if err := d.stop(ctx, c.ID); err != nil {
			return err
		}
		defer func() {
			if err := d.Docker.call(context.WithoutCancel(ctx), "POST", "/containers/"+c.ID+"/start", nil, nil); err != nil {
				slog.Error("restore: a container did not start again", "err", err)
			}
		}()
	}
	if folders {
		if err := d.putFolders(ctx, e.ID, f, name); err != nil {
			return err
		}
	}
	if n, _ := sql.Seek(0, io.SeekEnd); n == 0 {
		return nil
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := addFile(tw, "depozo-restore.sql", sql)
		pw.CloseWithError(errors.Join(err, tw.Close()))
	}()
	id := d.dbName(e.ID, "postgres")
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

// read goes through a copy from its beginning.
func (d *Deployer) read(f *os.File, name string, each func(*tar.Header, io.Reader) error) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	if strings.HasSuffix(name, ".sql.gz") {
		return each(&tar.Header{Name: "postgres.sql"}, gz)
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, gz) // verifies the checksum
			return err
		}
		if err != nil {
			return err
		}
		if err := each(h, tr); err != nil {
			return err
		}
	}
}

func (d *Deployer) putFolders(ctx context.Context, env int64, f *os.File, name string) error {
	volumes, err := d.volumes(ctx, env)
	if err != nil {
		return err
	}
	id, done, err := d.shelf(ctx, volumes)
	defer done()
	if err != nil {
		return err
	}
	if code, err := d.Docker.Run(ctx, id, io.Discard); err != nil || code != 0 {
		return errors.Join(err, errors.New("the folders cannot be emptied"))
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := d.read(f, name, func(h *tar.Header, r io.Reader) error {
			in := strings.Split(path.Clean(h.Name), "/")
			if len(in) < 2 || in[0] != "folders" || volumes[in[1]] == "" { // a folder that is not kept any more
				return nil
			}
			if err := tw.WriteHeader(h); err != nil {
				return err
			}
			_, err := io.Copy(tw, r)
			return err
		})
		pw.CloseWithError(errors.Join(err, tw.Close()))
	}()
	err = d.Docker.CopyIn(ctx, id, "/", pr)
	pr.CloseWithError(errors.New("copy ended"))
	return err
}

// Due reports whether a daily job missed its hour since the last time, even if the server was off then.
func Due(now time.Time, hour int, last int64) bool {
	return hour >= 0 && last < lastTime(now, hour).Unix()
}

func lastTime(now time.Time, hour int) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, now.Location())
	if t.After(now) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// saveDue copies the environments whose hour has come. A failed one waits for the next day.
func (d *Deployer) saveDue(ctx context.Context, now time.Time) {
	envs, err := store.List(d.DB, store.ScanEnv, store.EnvQuery+"WHERE e.save_hour >= 0 AND e.stopped = 0 AND EXISTS (SELECT 1 FROM deploys WHERE env_id = e.id AND live = 1)")
	if err != nil {
		slog.Error("backups", "err", err)
	}
	for _, e := range envs {
		if !Due(now, e.SaveHour, max(e.SavedAt, e.CreatedAt)) {
			continue
		}
		err := d.Save(ctx, e, 30*time.Minute)
		if errors.Is(err, ErrNothing) {
			d.DB.Exec("UPDATE envs SET saved_at = ?, save_error = '' WHERE id = ?", store.Now(), e.ID)
		} else if err != nil {
			d.DB.Exec("UPDATE envs SET saved_at = ?, save_error = ? WHERE id = ?", store.Now(), err.Error(), e.ID)
			slog.Error("backup", "env", e.ID, "err", err)
			d.Notify("The backup of %s failed: %s", d.Title(e), err.Error())
		}
	}
}
