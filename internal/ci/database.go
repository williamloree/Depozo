package ci

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

// DatabaseKinds are the ones Depozo can add to an environment.
var DatabaseKinds = []string{"postgres", "redis"}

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
