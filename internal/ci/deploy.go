package ci

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/store"
)

// Kept is how many versions stay on the server to come back to.
const Kept = 5

// ErrBusy says that containers are changing already.
var ErrBusy = errors.New("a deployment is in progress")

var readyTime = 2 * time.Minute // shortened by the tests

// Deployer keeps environments online. It deploys one at a time. shortcut: a single worker, add more when a queue builds up.
type Deployer struct {
	DB      *store.DB
	Docker  *Docker
	Box     *auth.Box
	LogDir  string
	SaveDir string
	Label   string // separates two Depozo servers sharing one Docker
	Git     func(repoID int64) gitx.Repo
	Apps    *url.URL // address under which environments live; nil turns them off
	Host    string   // Depozo's own host name
	Port    string   // and its port
	Token   string   // Traefik's key
	Sites   func() []string
	Notify  func(msg string, args ...any) // tells the owner that something is wrong

	inside  bool // Depozo runs in a container
	asked   atomic.Int64
	work    sync.Mutex // held while containers change
	wake    chan struct{}
	mu      sync.Mutex
	current store.Deploy
	cancel  context.CancelFunc
	watch   watcher
}

func (d *Deployer) LogPath(id int64) string {
	return filepath.Join(d.LogDir, fmt.Sprintf("deploy-%d.log", id))
}

// Title names an environment for people.
func (d *Deployer) Title(e store.Env) string {
	repo, _ := d.DB.RepoByID(e.RepoID)
	return repo.Name + " / " + e.Name
}

// Start brings Traefik back and works until ctx ends.
func (d *Deployer) Start(ctx context.Context) {
	d.wake = make(chan struct{}, 1)
	d.DB.Exec("UPDATE task_runs SET state = 'failed', ended_at = ? WHERE state = 'running'", store.Now())
	if d.Apps == nil {
		return
	}
	d.wake <- struct{}{}
	go func() {
		d.work.Lock()
		if err := d.EnsureProxy(ctx); err != nil {
			slog.Warn("environments", "err", err)
		}
		cut, _ := store.List(d.DB, store.ScanDeploy, store.DeployQuery+"WHERE d.state = 'running'")
		for _, x := range cut { // a restart in the middle of a deployment
			d.undo(ctx, x)
			d.DB.Exec("UPDATE deploys SET state = 'failed', ended_at = ? WHERE id = ?", store.Now(), x.ID)
		}
		d.unpause(ctx, 0) // a restart in the middle of a backup
		d.work.Unlock()
		for {
			select {
			case <-ctx.Done():
				return
			case <-d.wake:
			}
			for ctx.Err() == nil {
				x, err := store.ScanDeploy(d.DB.QueryRow(store.DeployQuery + "WHERE d.state = 'queued' ORDER BY d.id LIMIT 1"))
				if err != nil {
					break
				}
				d.execute(ctx, x)
			}
		}
	}()
}

// Queue asks for a version. A waiting older one is skipped: only the last matters.
func (d *Deployer) Queue(x store.Deploy) (int64, error) {
	if _, err := d.DB.Exec("UPDATE deploys SET state = 'skipped', ended_at = ? WHERE env_id = ? AND state = 'queued'", store.Now(), x.EnvID); err != nil {
		return 0, err
	}
	res, err := d.DB.Exec("INSERT INTO deploys(env_id, sha, title, author, origin, created_at) VALUES (?,?,?,?,?,?)", x.EnvID, x.SHA, x.Title, x.Author, x.Origin, store.Now())
	if err != nil {
		return 0, err
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
	return res.LastInsertId()
}

// Cancel stops a deployment; the version online does not change.
func (d *Deployer) Cancel(id int64) {
	d.DB.Exec("UPDATE deploys SET state = 'failed', ended_at = ? WHERE id = ? AND state = 'queued'", store.Now(), id)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current.ID == id && d.cancel != nil {
		d.cancel()
	}
}

func (d *Deployer) execute(parent context.Context, x store.Deploy) {
	d.work.Lock()
	defer d.work.Unlock()
	ctx, cancel := context.WithTimeout(parent, maxTime)
	defer cancel()
	d.mu.Lock()
	d.current, d.cancel = x, cancel
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.current, d.cancel = store.Deploy{}, nil
		d.mu.Unlock()
	}()
	res, err := d.DB.Exec("UPDATE deploys SET state = 'running', started_at = ? WHERE id = ? AND state = 'queued'", store.Now(), x.ID)
	if err != nil {
		slog.Error("deploy", "id", x.ID, "err", err)
		time.Sleep(time.Second)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	f, err := os.Create(d.LogPath(x.ID))
	if err != nil {
		slog.Error("deploy", "id", x.ID, "err", err)
		f = nil
	} else {
		defer f.Close()
		err = d.deploy(ctx, x, f)
	}
	if err == nil {
		fmt.Fprintf(f, "\n✓ online\n")
		return // deploy already marked it
	}
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("stopped after %v", maxTime)
	}
	if ctx.Err() == context.Canceled {
		err = errors.New("cancelled")
	} else if e, err := store.ScanEnv(d.DB.QueryRow(store.EnvQuery+"WHERE e.id = ?", x.EnvID)); err == nil {
		d.Notify("The deployment of %s failed: %s", d.Title(e), x.Title)
	}
	if f != nil {
		fmt.Fprintf(f, "\n✗ %v\n", err)
	}
	late, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer stop()
	d.undo(late, x)
	if _, err := d.DB.Exec("UPDATE deploys SET state = 'failed', ended_at = ? WHERE id = ?", store.Now(), x.ID); err != nil {
		slog.Error("deploy", "id", x.ID, "err", err)
	}
}

// undo removes what a failed deployment started, and starts again what it had stopped.
func (d *Deployer) undo(ctx context.Context, x store.Deploy) {
	cs, err := d.containers(ctx, x.EnvID)
	if err != nil {
		return
	}
	var stopped bool
	d.DB.QueryRow("SELECT stopped FROM envs WHERE id = ?", x.EnvID).Scan(&stopped)
	for _, c := range cs {
		if c.Labels["depozo.deploy"] == fmt.Sprint(x.ID) {
			err = d.Docker.Remove(ctx, c.ID)
		} else if !stopped {
			err = d.Docker.call(ctx, "POST", "/containers/"+c.ID+"/start", nil, nil)
		}
		if err != nil && !isCode(err, 404) {
			slog.Error("deploy cleanup", "id", x.ID, "err", err)
		}
	}
}

type found struct {
	ID     string `json:"Id"`
	Names  []string
	State  string
	Status string
	Labels map[string]string
}

func (c found) name() string { return strings.TrimPrefix(c.Names[0], "/") }

// containers lists those of one environment, or of all when env is 0. Databases carry no deployment.
func (d *Deployer) containers(ctx context.Context, env int64) ([]found, error) {
	labels := []string{"depozo.app=" + d.Label}
	if env != 0 {
		labels = append(labels, fmt.Sprint("depozo.env=", env))
	}
	f, _ := json.Marshal(map[string][]string{"label": labels})
	var out []found
	err := d.Docker.call(ctx, "GET", "/containers/json?all=1&filters="+url.QueryEscape(string(f)), nil, &out)
	return out, err
}

func (d *Deployer) container(env int64, service string, deploy int64, copy int) string {
	return d.name(fmt.Sprintf("e%d-%s-d%d-%d", env, service, deploy, copy))
}

func (d *Deployer) image(env int64, service string) string {
	return fmt.Sprintf("depozo-app/%s-e%d-%s", d.Label, env, service)
}

var logConfig = map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "10m", "max-file": "3"}}

// Open reads encrypted variables, which may be absent.
func (d *Deployer) Open(sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	return d.Box.Open(sealed)
}

// settings is what an environment runs with: its variables over those of the project, and its databases.
type settings struct {
	vars   map[string]string
	hide   []string // values that logs must not show
	stores []database
}

func (d *Deployer) settings(e store.Env) (settings, error) {
	c := settings{vars: map[string]string{}}
	var shared []byte
	if e.Pull == 0 { // a preview runs code that nobody has accepted yet
		if err := d.DB.QueryRow("SELECT vars FROM repos WHERE id = ?", e.RepoID).Scan(&shared); err != nil {
			return c, err
		}
	}
	for _, sealed := range [][]byte{shared, e.Vars} {
		src, err := d.Open(sealed)
		if err != nil {
			return c, err
		}
		vars, err := ParseVars(src)
		if err != nil {
			return c, err
		}
		for k, v := range vars {
			if c.vars[k] = strings.ReplaceAll(v, "{url}", d.Address(e)); c.vars[k] == v {
				c.hide = append(c.hide, v)
			}
		}
	}
	var err error
	if c.stores, err = d.databases(e.ID); err != nil {
		return c, err
	}
	for _, b := range c.stores {
		if _, ok := c.vars[b.variable()]; !ok {
			c.vars[b.variable()] = b.url()
		}
		c.hide = append(c.hide, b.password)
	}
	return c, nil
}

func (d *Deployer) deploy(ctx context.Context, x store.Deploy, out io.Writer) error {
	e, err := store.ScanEnv(d.DB.QueryRow(store.EnvQuery+"WHERE e.id = ?", x.EnvID))
	if err != nil {
		return err
	}
	repo, err := d.DB.RepoByID(e.RepoID)
	if err != nil {
		return err
	}
	if !repo.CI {
		return errors.New("programs are off for this repository")
	}
	conf, err := d.settings(e)
	if err != nil {
		return err
	}
	vars, dbs := conf.vars, conf.stores
	log := newMask(out, conf.hide, maxLog)
	defer log.Flush()
	say := func(format string, args ...any) { fmt.Fprintf(log, "▶ "+format+"\n", args...) }

	if err := d.EnsureProxy(ctx); err != nil {
		return err
	}
	list, err := d.plan(ctx, e, x, vars)
	if err != nil {
		return err
	}
	images := map[string]string{}
	if x.Origin != 0 {
		var old string
		if err := d.DB.QueryRow("SELECT images FROM deploys WHERE id = ? AND env_id = ?", x.Origin, e.ID).Scan(&old); err != nil {
			return err
		}
		json.Unmarshal([]byte(old), &images)
	}
	for _, s := range list {
		if images[s.Name] != "" {
			continue
		}
		tag := fmt.Sprintf("%s:d%d", d.image(e.ID, s.Name), x.ID)
		if s.Build != nil {
			say("build %s", s.Name)
			err = d.build(ctx, d.Git(repo.ID), x, s, tag, log)
		} else {
			say("download %s", s.Image)
			if err = d.Docker.Pull(ctx, s.Image); err == nil {
				repo, version, _ := strings.Cut(tag, ":")
				err = d.Docker.call(ctx, "POST", "/images/"+s.Image+"/tag?repo="+url.QueryEscape(repo)+"&tag="+version, nil, nil)
			}
		}
		if err != nil {
			return err
		}
		images[s.Name] = tag
	}

	net := d.envNet(e.ID)
	if err := d.network(ctx, net); err != nil {
		return err
	}
	if err := d.join(ctx, net, d.name("proxy")); err != nil {
		return err
	}
	for _, b := range dbs {
		say("database %s", b.Kind)
		if err := d.ensureDatabase(ctx, e, b); err != nil {
			return err
		}
	}
	before, err := d.containers(ctx, e.ID)
	if err != nil {
		return err
	}
	web, err := visitors(list, e)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for i := range list {
		s := &list[i]
		img, err := d.inspect(ctx, images[s.Name])
		if err != nil {
			return fmt.Errorf("this version is not on the server any more: %w", err)
		}
		for v := range img.Config.Volumes { // or its data would vanish with each version
			if v = path.Clean(v); s.Volumes[v] == "" {
				s.Volumes[v] = s.Name + "-" + folderVolume(v)
			}
		}
		copies := 1
		if s.Name == web {
			if copies = e.Replicas; e.Port != 0 {
				s.Port = e.Port
			}
			if s.Port == 0 {
				s.Port = img.port()
			}
			if s.Port == 0 {
				return errors.New("which port does the application listen on? Add EXPOSE to the Dockerfile, or set the port in the environment")
			}
			if s.Env["PORT"] == "" {
				s.Env["PORT"] = strconv.Itoa(s.Port)
			}
		}
		b, _ := json.Marshal([]any{s, img.ID, e.Memory})
		hash := auth.Hash(string(b))
		var old []found
		for _, c := range before {
			if c.Labels["depozo.service"] == s.Name {
				old = append(old, c)
			}
		}
		if s.Name != web && !s.Job && len(old) == 1 && old[0].State == "running" && old[0].Labels["depozo.hash"] == hash {
			keep[old[0].ID] = true
			say("%s has not changed", s.Name)
			continue
		}
		say("start %s", s.Name)
		if len(s.Volumes) > 0 || s.Name != web {
			for _, c := range old { // two programs must not write the same files
				if err := d.stop(ctx, c.ID); err != nil {
					return err
				}
			}
		}
		for n := range copies {
			name := d.container(e.ID, s.Name, x.ID, n)
			if err := d.create(ctx, e, x, *s, name, images[s.Name], hash); err != nil {
				return err
			}
			if s.Job {
				code, err := d.Docker.Run(ctx, name, log)
				log.Flush()
				if err != nil {
					return err
				}
				if code != 0 {
					return fmt.Errorf("%s: exit code %d", s.Name, code)
				}
				continue
			}
			if err := d.Docker.call(ctx, "POST", "/containers/"+name+"/start", nil, nil); err != nil {
				return err
			}
			port := 0
			if s.Name == web {
				port = s.Port
			}
			if err := d.ready(ctx, name, port, log); err != nil {
				return fmt.Errorf("%s: %w", s.Name, err)
			}
		}
	}

	say("switch visitors to this version")
	b, _ := json.Marshal(images)
	port := 0
	for _, s := range list {
		if s.Name == web {
			port = s.Port
		}
	}
	tx, err := d.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE deploys SET live = 0 WHERE env_id = ?", e.ID); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE deploys SET live = 1, state = 'passed', images = ?, service = ?, port = ?, replicas = ?, ended_at = ? WHERE id = ?", string(b), web, port, e.Replicas, store.Now(), x.ID); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE envs SET stopped = 0 WHERE id = ?", e.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Online from here: what follows only tidies up, and must not undo it.
	late, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer stop()
	d.settle(late)
	now, err := d.containers(late, e.ID)
	for _, c := range now {
		job := slices.ContainsFunc(list, func(s service) bool { return s.Job && s.Name == c.Labels["depozo.service"] })
		if c.Labels["depozo.deploy"] == "" || keep[c.ID] || c.Labels["depozo.deploy"] == fmt.Sprint(x.ID) && !job {
			continue
		}
		d.stop(late, c.ID)
		if err := d.Docker.Remove(late, c.ID); err != nil {
			slog.Error("deploy cleanup", "id", x.ID, "err", err)
		}
	}
	d.dropImages(late, e.ID)
	return nil
}

// plan lists the containers a version needs, in starting order.
func (d *Deployer) plan(ctx context.Context, e store.Env, x store.Deploy, vars map[string]string) ([]service, error) {
	git := d.Git(e.RepoID)
	if e.Kind == "stack" {
		list, err := parseCompose(e.Compose, vars)
		for _, s := range list {
			if s.Build != nil {
				return nil, fmt.Errorf("service %s: build needs a repository, give an image", s.Name)
			}
		}
		return list, err
	}
	if e.Kind == "compose" {
		src, _, err := git.Blob(ctx, x.SHA, e.Source, 1<<20)
		if err != nil {
			return nil, fmt.Errorf("the file %s is not in this version", e.Source)
		}
		list, err := parseCompose(src, vars)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Source, err)
		}
		return list, nil
	}
	s := service{Name: "app", Env: vars, Volumes: map[string]string{}}
	for f := range strings.FieldsSeq(e.Folders) {
		s.Volumes[path.Clean(f)] = folderVolume(f)
	}
	if e.Kind == "image" {
		s.Image = e.Source
		return []service{s}, nil
	}
	s.Build = &build{Context: ".", File: e.Source, Args: vars}
	if _, _, err := git.Blob(ctx, x.SHA, e.Source, 1); err != nil {
		if _, _, err := git.Blob(ctx, x.SHA, "index.html", 1); err != nil {
			return nil, fmt.Errorf("the file %s is not in this version: it tells how to build the application", e.Source)
		}
		s.Build.File = "" // a plain web site needs no Dockerfile
	}
	return []service{s}, nil
}

// visitors names the service that receives them.
func visitors(list []service, e store.Env) (string, error) {
	if e.Kind != "compose" && e.Kind != "stack" {
		return "app", nil
	}
	pick := ""
	for _, s := range list {
		if s.Name == e.Service {
			return s.Name, nil
		}
		if pick == "" && s.Port != 0 && !s.Job {
			pick = s.Name
		}
	}
	if e.Service != "" {
		return "", fmt.Errorf("the compose file has no service %q", e.Service)
	}
	if pick == "" {
		return "", errors.New("no service has ports: choose the one visitors reach in the environment")
	}
	return pick, nil
}

type imageInfo struct {
	ID     string `json:"Id"`
	Config struct {
		ExposedPorts map[string]any
		Volumes      map[string]any
	}
}

func (i imageInfo) port() int {
	best := 0
	for p := range i.Config.ExposedPorts {
		n, proto, _ := strings.Cut(p, "/")
		if v, _ := strconv.Atoi(n); proto != "udp" && (best == 0 || v < best) {
			best = v
		}
	}
	return best
}

func (d *Deployer) inspect(ctx context.Context, image string) (imageInfo, error) {
	var i imageInfo
	return i, d.Docker.call(ctx, "GET", "/images/"+image+"/json", nil, &i)
}

// appScript is fixed: the repository provides the Dockerfile, never the command.
const appScript = `
if [ -z "$FILE" ]; then
  FILE=/tmp/Dockerfile
  printf 'FROM nginx:alpine\nCOPY . /usr/share/nginx/html\n' > "$FILE"
else
  FILE="./$FILE"
fi
for a in "$@"; do
  shift
  set -- "$@" --build-arg "$a"
done
if [ -n "$TARGET" ]; then set -- "$@" --target "$TARGET"; fi
exec docker build --progress=plain --label "depozo.app=$LABEL" --file "$FILE" --tag "$IMAGE" "$@" "./$CONTEXT"
`

func (d *Deployer) build(ctx context.Context, git gitx.Repo, x store.Deploy, s service, tag string, log *maskWriter) error {
	const image = "docker:cli"
	label := d.Label + "-build"
	if err := d.Docker.Pull(ctx, image); err != nil {
		return err
	}
	clean := func() error {
		c, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer stop()
		return d.Docker.Clean(c, label)
	}
	if err := clean(); err != nil {
		return err
	}
	defer clean()
	if err := d.Docker.EnsureNetwork(ctx); err != nil {
		return err
	}
	volume := fmt.Sprintf("depozo-%s-%d", label, x.ID)
	if err := d.Docker.CreateVolume(ctx, volume, label); err != nil {
		return err
	}
	// The container with Docker sees the files read-only, so another one receives them.
	in, err := d.Docker.Create(ctx, container{Image: image, Label: label, Volume: volume})
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(git.Archive(ctx, x.SHA, pw)) }()
	err = d.Docker.CopyIn(ctx, in, "/work", pr)
	pr.CloseWithError(errors.New("copy ended"))
	if err != nil {
		return err
	}
	env := []string{"FILE=" + s.Build.File, "CONTEXT=" + s.Build.Context, "TARGET=" + s.Build.Target, "IMAGE=" + tag, "LABEL=" + d.Label}
	var args []string
	for _, k := range slices.Sorted(maps.Keys(s.Build.Args)) {
		args = append(args, k+"="+s.Build.Args[k])
	}
	id, err := d.Docker.Create(ctx, container{Image: image, Label: label, Volume: volume, Script: appScript, Socket: true, Env: env, Args: args})
	if err != nil {
		return err
	}
	code, err := d.Docker.Run(ctx, id, log)
	log.Flush()
	if err == nil && code != 0 {
		err = fmt.Errorf("docker build: exit code %d", code)
	}
	return err
}

func (d *Deployer) volumeName(env int64, name string) string {
	return d.name(fmt.Sprintf("e%d-%s", env, name))
}

func (d *Deployer) labels(env int64, more ...string) map[string]string {
	m := map[string]string{"depozo.app": d.Label, "depozo.env": fmt.Sprint(env)}
	for i := 0; i < len(more); i += 2 {
		m[more[i]] = more[i+1]
	}
	return m
}

func (d *Deployer) create(ctx context.Context, e store.Env, x store.Deploy, s service, name, image, hash string) error {
	var mounts []any
	for _, to := range slices.Sorted(maps.Keys(s.Volumes)) {
		v := d.volumeName(e.ID, s.Volumes[to])
		if err := d.Docker.call(ctx, "POST", "/volumes/create", map[string]any{"Name": v, "Labels": d.labels(e.ID)}, nil); err != nil {
			return err
		}
		mounts = append(mounts, map[string]any{"Type": "volume", "Source": v, "Target": to, "ReadOnly": s.ReadOnly[to]})
	}
	var env []string
	for _, k := range slices.Sorted(maps.Keys(s.Env)) {
		env = append(env, k+"="+s.Env[k])
	}
	restart := "unless-stopped"
	if s.Job {
		restart = "no"
	}
	body := map[string]any{
		"Image": image, "Env": env, "User": s.User, "WorkingDir": s.Dir,
		"Labels": d.labels(e.ID, "depozo.service", s.Name, "depozo.deploy", fmt.Sprint(x.ID), "depozo.hash", hash),
		"HostConfig": map[string]any{
			"Mounts": mounts, "NetworkMode": d.envNet(e.ID), "RestartPolicy": map[string]any{"Name": restart}, "Init": true, "LogConfig": logConfig,
			"Memory": int64(e.Memory) << 20, "MemorySwap": int64(e.Memory) << 20, "PidsLimit": 1024,
			"SecurityOpt": []string{"no-new-privileges"}, "CapDrop": []string{"NET_RAW", "MKNOD", "AUDIT_WRITE"},
		},
		"NetworkingConfig": map[string]any{"EndpointsConfig": map[string]any{d.envNet(e.ID): map[string]any{"Aliases": []string{s.Name}}}},
	}
	if s.Command != nil {
		body["Cmd"] = s.Command
	}
	if s.Entrypoint != nil {
		body["Entrypoint"] = s.Entrypoint
	}
	if s.Health != nil {
		body["Healthcheck"] = s.Health
	}
	return d.Docker.call(ctx, "POST", "/containers/create?name="+name, body, nil)
}

type containerState struct {
	RestartCount int
	State        struct {
		Running  bool
		ExitCode int
		Health   *struct{ Status string }
	}
}

// ready waits until a container answers, seen from Traefik when it has a port.
func (d *Deployer) ready(ctx context.Context, name string, port int, log *maskWriter) error {
	end := time.Now().Add(readyTime)
	for first := true; ; first = false {
		var c containerState
		if err := d.Docker.call(ctx, "GET", "/containers/"+name+"/json", nil, &c); err != nil {
			return err
		}
		if !c.State.Running || c.RestartCount > 0 {
			d.tail(ctx, name, 60, log)
			return fmt.Errorf("the program stopped (exit code %d)", c.State.ExitCode)
		}
		ok := true
		if h := c.State.Health; h != nil && h.Status != "none" && h.Status != "" {
			ok = h.Status == "healthy"
		} else if port == 0 {
			ok = !first // still there a moment later
		}
		if ok && port != 0 {
			code, err := d.Docker.Exec(ctx, d.name("proxy"), io.Discard, io.Discard, "nc", "-z", "-w", "2", name, strconv.Itoa(port))
			if err != nil {
				return err
			}
			ok = code == 0
		}
		if ok {
			return nil
		}
		if time.Now().After(end) {
			d.tail(ctx, name, 60, log)
			if port != 0 {
				return fmt.Errorf("no answer on port %d after %v: the program must listen on 0.0.0.0 and on this port", port, readyTime)
			}
			return fmt.Errorf("not healthy after %v", readyTime)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (d *Deployer) tail(ctx context.Context, id string, lines int, w io.Writer) error {
	r, err := d.Docker.do(ctx, "GET", fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&tail=%d", id, lines), nil, "")
	if err != nil {
		return err
	}
	defer r.Close()
	return split(r, w, w)
}

func (d *Deployer) stop(ctx context.Context, id string) error {
	return d.Docker.call(ctx, "POST", "/containers/"+id+"/stop?t=10", nil, nil)
}

// dropImages keeps those of the last versions.
func (d *Deployer) dropImages(ctx context.Context, env int64) {
	kept := map[string]bool{}
	last, err := d.Versions(env)
	if err != nil {
		return
	}
	for _, x := range last {
		m := map[string]string{}
		json.Unmarshal([]byte(x.Images), &m)
		for _, i := range m {
			kept[i] = true
		}
	}
	d.removeImages(ctx, env, kept)
	f, _ := json.Marshal(map[string][]string{"label": {"depozo.app=" + d.Label}, "dangling": {"true"}})
	d.Docker.call(ctx, "POST", "/images/prune?filters="+url.QueryEscape(string(f)), nil, nil)
}

func (d *Deployer) removeImages(ctx context.Context, env int64, kept map[string]bool) {
	var all []struct{ RepoTags []string }
	f, _ := json.Marshal(map[string][]string{"reference": {d.image(env, "*")}})
	if err := d.Docker.call(ctx, "GET", "/images/json?filters="+url.QueryEscape(string(f)), nil, &all); err != nil {
		slog.Warn("images", "err", err)
		return
	}
	for _, i := range all {
		for _, t := range i.RepoTags {
			if strings.HasPrefix(t, d.image(env, "")) && !kept[t] {
				d.Docker.call(ctx, "DELETE", "/images/"+t, nil, nil)
			}
		}
	}
}

// Versions are the ones that worked and whose images are still here.
func (d *Deployer) Versions(env int64) ([]store.Deploy, error) {
	return store.List(d.DB, store.ScanDeploy, store.DeployQuery+"WHERE d.env_id = ? AND d.state = 'passed' ORDER BY d.live DESC, d.id DESC LIMIT ?", env, Kept)
}

// lock gives up after a while: a page must not wait for a long build.
func (d *Deployer) lock(ctx context.Context, wait time.Duration) error {
	for end := time.Now().Add(wait); !d.work.TryLock(); time.Sleep(100 * time.Millisecond) {
		if ctx.Err() != nil || time.Now().After(end) {
			return ErrBusy
		}
	}
	return nil
}

// Power stops or starts everything in an environment, databases included.
func (d *Deployer) Power(ctx context.Context, e store.Env, on bool) error {
	if err := d.lock(ctx, 5*time.Second); err != nil {
		return err
	}
	defer d.work.Unlock()
	cs, err := d.containers(ctx, e.ID)
	if err != nil {
		return err
	}
	// Databases, the ones without a deployment, start first and stop last.
	slices.SortStableFunc(cs, func(a, b found) int {
		n := strings.Compare(a.Labels["depozo.deploy"], b.Labels["depozo.deploy"])
		if !on {
			n = -n
		}
		return n
	})
	if !on {
		if _, err := d.DB.Exec("UPDATE envs SET stopped = 1 WHERE id = ?", e.ID); err != nil {
			return err
		}
	}
	for _, c := range cs {
		if on {
			err = d.Docker.call(ctx, "POST", "/containers/"+c.ID+"/start", nil, nil)
		} else {
			err = d.stop(ctx, c.ID)
		}
		if err != nil {
			return err
		}
	}
	if on {
		_, err = d.DB.Exec("UPDATE envs SET stopped = 0 WHERE id = ?", e.ID)
	}
	return err
}

// Restart keeps the same version.
func (d *Deployer) Restart(ctx context.Context, e store.Env) error {
	if err := d.lock(ctx, 5*time.Second); err != nil {
		return err
	}
	defer d.work.Unlock()
	cs, err := d.containers(ctx, e.ID)
	for _, c := range cs {
		if c.Labels["depozo.deploy"] != "" {
			err = errors.Join(err, d.Docker.call(ctx, "POST", "/containers/"+c.ID+"/restart?t=10", nil, nil))
		}
	}
	return err
}

// RestartOne restarts a single container of an environment.
func (d *Deployer) RestartOne(ctx context.Context, e store.Env, id string) error {
	if err := d.lock(ctx, 5*time.Second); err != nil {
		return err
	}
	defer d.work.Unlock()
	cs, err := d.containers(ctx, e.ID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(cs, func(c found) bool { return c.ID == id }) {
		return os.ErrNotExist
	}
	return d.Docker.call(ctx, "POST", "/containers/"+id+"/restart?t=10", nil, nil)
}

// KnowsAddress reports whether a variable holds the address of the environment.
func (d *Deployer) KnowsAddress(e store.Env) bool {
	var shared []byte
	d.DB.QueryRow("SELECT vars FROM repos WHERE id = ?", e.RepoID).Scan(&shared)
	a, _ := d.Open(shared)
	b, _ := d.Open(e.Vars)
	return strings.Contains(a+b, "{url}")
}

// Delete removes an environment with its data.
func (d *Deployer) Delete(ctx context.Context, e store.Env, wait time.Duration) error {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), wait+5*time.Minute)
	defer stop()
	d.DB.Exec("UPDATE deploys SET state = 'skipped' WHERE env_id = ? AND state = 'queued'", e.ID)
	d.mu.Lock()
	if d.current.EnvID == e.ID && d.cancel != nil {
		d.cancel()
	}
	d.mu.Unlock()
	if err := d.lock(ctx, wait); err != nil {
		return err
	}
	defer d.work.Unlock()
	var used int
	if err := d.DB.QueryRow("SELECT (SELECT COUNT(*) FROM deploys WHERE env_id = ? AND started_at IS NOT NULL) + (SELECT COUNT(*) FROM databases WHERE env_id = ?)", e.ID, e.ID).Scan(&used); err != nil {
		return err
	}
	if used > 0 {
		cs, err := d.containers(ctx, e.ID)
		if err != nil {
			return err
		}
		for _, c := range cs {
			if err := d.Docker.Remove(ctx, c.ID); err != nil && !isCode(err, 404) {
				return err
			}
		}
		f, _ := json.Marshal(map[string][]string{"label": {"depozo.app=" + d.Label, fmt.Sprint("depozo.env=", e.ID)}})
		var vs struct{ Volumes []struct{ Name string } }
		if err := d.Docker.call(ctx, "GET", "/volumes?filters="+url.QueryEscape(string(f)), nil, &vs); err != nil {
			return err
		}
		for _, v := range vs.Volumes {
			if err := d.Docker.call(ctx, "DELETE", "/volumes/"+v.Name+"?force=1", nil, nil); err != nil {
				return err
			}
		}
		net := d.envNet(e.ID)
		d.Docker.call(ctx, "POST", "/networks/"+net+"/disconnect", map[string]any{"Container": d.name("proxy"), "Force": true}, nil)
		if err := d.Docker.call(ctx, "DELETE", "/networks/"+net, nil, nil); err != nil && !isCode(err, 404) {
			return err
		}
		d.removeImages(ctx, e.ID, nil)
	}
	logs, _ := store.List(d.DB, func(r store.Scanner) (p string, err error) { return p, r.Scan(&p) },
		"SELECT 'deploy-' || id FROM deploys WHERE env_id = ? UNION ALL SELECT 'task-' || r.id FROM task_runs r JOIN tasks t ON t.id = r.task_id WHERE t.env_id = ?", e.ID, e.ID)
	if _, err := d.DB.Exec("DELETE FROM envs WHERE id = ?", e.ID); err != nil {
		return err
	}
	for _, n := range logs {
		os.Remove(filepath.Join(d.LogDir, n+".log"))
	}
	return os.RemoveAll(d.saves(e.ID))
}

// Part is a container as shown on the page of an environment.
type Part struct {
	Service, State, Status string
	Database               bool
	ID                     string
}

// Status groups the containers of every environment.
func (d *Deployer) Status(ctx context.Context, env int64) (map[int64][]Part, error) {
	ctx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	cs, err := d.containers(ctx, env)
	m := map[int64][]Part{}
	for _, c := range cs {
		id, _ := strconv.ParseInt(c.Labels["depozo.env"], 10, 64)
		m[id] = append(m[id], Part{c.Labels["depozo.service"], c.State, c.Status, c.Labels["depozo.deploy"] == "", c.ID})
	}
	for _, p := range m {
		slices.SortFunc(p, func(a, b Part) int { return strings.Compare(a.Service, b.Service) })
	}
	return m, err
}

// Load is what an environment uses now.
type Load struct {
	Memory int64   `json:"memory"`
	Limit  int64   `json:"limit"`
	CPU    float64 `json:"cpu"` // 100 is one full processor
	Parts  []Load  `json:"parts,omitempty"`
	ID     string  `json:"id,omitempty"` // of a part
}

// used reads the counters of one container.
type used struct {
	Memory struct {
		Usage, Limit int64
		Stats        struct {
			File int64 `json:"inactive_file"`
		}
	} `json:"memory_stats"`
	Networks map[string]struct {
		In  uint64 `json:"rx_bytes"`
		Out uint64 `json:"tx_bytes"`
	} `json:"networks"`
	CPU cpu `json:"cpu_stats"`
	Pre cpu `json:"precpu_stats"`
}

type cpu struct {
	Usage struct {
		Total uint64 `json:"total_usage"`
	} `json:"cpu_usage"`
	System uint64 `json:"system_cpu_usage"`
	Online int    `json:"online_cpus"`
}

func (d *Deployer) Load(ctx context.Context, env int64) (Load, error) {
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	parts, err := d.Status(ctx, env)
	if err != nil {
		return Load{}, err
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	var sum Load
	for _, p := range parts[env] {
		if p.State != "running" {
			continue
		}
		wg.Go(func() {
			var s used
			if d.Docker.call(ctx, "GET", "/containers/"+p.ID+"/stats?stream=0", nil, &s) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			one := Load{Memory: s.Memory.Usage - s.Memory.Stats.File, Limit: s.Memory.Limit, ID: p.ID}
			if total := float64(s.CPU.System) - float64(s.Pre.System); total > 0 {
				one.CPU = (float64(s.CPU.Usage.Total) - float64(s.Pre.Usage.Total)) / total * float64(s.CPU.Online) * 100
			}
			sum.Memory += one.Memory
			sum.Limit += one.Limit
			sum.CPU += one.CPU
			sum.Parts = append(sum.Parts, one)
		})
	}
	wg.Wait()
	return sum, nil
}

// Logs shows the last lines of one service, with the variables hidden.
func (d *Deployer) Logs(ctx context.Context, e store.Env, service string) (string, error) {
	parts, err := d.Status(ctx, e.ID)
	if err != nil {
		return "", err
	}
	conf, err := d.settings(e)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	n := 0
	for _, p := range parts[e.ID] {
		if p.Service != service {
			continue
		}
		if n++; n > 1 {
			fmt.Fprintf(&out, "\n── %d ──\n", n)
		}
		w := newMask(&out, conf.hide, maxLog)
		d.tail(ctx, p.ID, 300, w)
		w.Flush()
	}
	return out.String(), nil
}
