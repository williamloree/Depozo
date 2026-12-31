package ci

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/store"
)

const maxLog = 5 << 20

var maxTime = 30 * time.Minute // shortened by the tests

// Runner executes one run at a time. shortcut: a single worker, add more when a queue builds up.
type Runner struct {
	DB      *store.DB
	Docker  *Docker
	Box     *auth.Box
	LogDir  string
	URL     string
	Label   string // separates two Depozo servers sharing one Docker
	Git     func(repoID int64) gitx.Repo
	Publish func(repoID int64, tar io.Reader) error
	Hook    *http.Client
	Passed  func(store.Run) // may be nil
	wake    chan struct{}
	mu      sync.Mutex
	current int64
	cancel  context.CancelFunc
}

func (r *Runner) LogPath(id int64) string { return filepath.Join(r.LogDir, fmt.Sprint(id)+".log") }

// Start marks interrupted runs as failed, then works until ctx ends.
func (r *Runner) Start(ctx context.Context) {
	r.wake = make(chan struct{}, 1)
	r.DB.Exec("UPDATE runs SET state = 'failed', ended_at = ? WHERE state = 'running'", store.Now())
	r.wake <- struct{}{}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
			}
			for ctx.Err() == nil {
				run, err := store.ScanRun(r.DB.QueryRow(store.RunQuery + "WHERE state = 'queued' ORDER BY id LIMIT 1"))
				if err != nil {
					break
				}
				r.execute(ctx, run)
			}
		}
	}()
}

func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Queue adds a run when the commit has a CI file, and tells whether it did.
func (r *Runner) Queue(ctx context.Context, repo store.Repo, branch, sha string) (bool, error) {
	if !repo.CI {
		return false, nil
	}
	if _, _, err := r.Git(repo.ID).Blob(ctx, sha, File, 1); err != nil {
		return false, nil
	}
	if _, err := r.DB.Exec("INSERT INTO runs(repo_id, sha, branch, created_at) VALUES (?,?,?,?)", repo.ID, sha, branch, store.Now()); err != nil {
		return false, err
	}
	r.Wake()
	return true, nil
}

func (r *Runner) Cancel(id int64) {
	r.DB.Exec("UPDATE runs SET state = 'failed', ended_at = ? WHERE id = ? AND state = 'queued'", store.Now(), id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current == id && r.cancel != nil {
		r.cancel()
	}
}

func (r *Runner) execute(parent context.Context, run store.Run) {
	ctx, cancel := context.WithTimeout(parent, maxTime)
	defer cancel()
	r.mu.Lock()
	r.current, r.cancel = run.ID, cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.current, r.cancel = 0, nil
		r.mu.Unlock()
	}()
	res, err := r.DB.Exec("UPDATE runs SET state = 'running', started_at = ? WHERE id = ? AND state = 'queued'", store.Now(), run.ID)
	if err != nil {
		slog.Error("ci", "run", run.ID, "err", err)
		time.Sleep(time.Second) // do not spin on a broken database
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	state := "passed"
	f, err := os.Create(r.LogPath(run.ID))
	if err == nil {
		err = r.steps(ctx, run, f)
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				err = fmt.Errorf("stopped after %v", maxTime)
			} else if ctx.Err() != nil {
				err = errors.New("cancelled")
			}
			fmt.Fprintf(f, "\n✗ %v\n", err)
		} else {
			fmt.Fprintf(f, "\n✓ passed\n")
		}
		f.Close()
	}
	if err != nil {
		state = "failed"
	}
	if _, err := r.DB.Exec("UPDATE runs SET state = ?, ended_at = ? WHERE id = ?", state, store.Now(), run.ID); err != nil {
		slog.Error("ci", "run", run.ID, "err", err)
	}
	if state == "passed" && r.Passed != nil {
		r.Passed(run)
	}
}

func (r *Runner) secrets(repo int64) (map[string]string, error) {
	type kv struct {
		k string
		v []byte
	}
	rows, err := store.List(r.DB, func(s store.Scanner) (kv, error) {
		var x kv
		return x, s.Scan(&x.k, &x.v)
	}, "SELECT name, value FROM secrets WHERE repo_id = ?", repo)
	m := map[string]string{}
	for _, x := range rows {
		if m[x.k], err = r.Box.Open(x.v); err != nil {
			return nil, fmt.Errorf("secret %s cannot be read: %w", x.k, err)
		}
	}
	return m, err
}

func (r *Runner) steps(ctx context.Context, run store.Run, out io.Writer) (err error) {
	repo, err := r.DB.RepoByID(run.RepoID)
	if err != nil {
		return err
	}
	if !repo.CI {
		return errors.New("CI is off for this repository")
	}
	git := r.Git(repo.ID)
	src, _, err := git.Blob(ctx, run.SHA, File, 1<<20)
	if err != nil {
		return err
	}
	conf, err := Parse(src)
	if err != nil {
		return fmt.Errorf("%s\n%w", File, err)
	}
	secrets, err := r.secrets(repo.ID)
	if err != nil {
		return err
	}
	env := []string{"CI=true", "DEPOZO_REPO=" + repo.Name, "DEPOZO_BRANCH=" + run.Branch, "DEPOZO_SHA=" + run.SHA}
	var values []string
	for k, v := range secrets {
		env = append(env, k+"="+v)
		values = append(values, v)
	}
	log := newMask(out, values, maxLog)
	defer log.Flush()

	if err := r.Docker.Ping(ctx); err != nil {
		return fmt.Errorf("Docker is not reachable: start Depozo with -v %s:%s", Socket, Socket)
	}
	clean := func() error {
		c, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer stop()
		return r.Docker.Clean(c, r.Label)
	}
	// Leftovers of a crash go first: one run at a time, so everything with our label is stale.
	if err := clean(); err != nil {
		return err
	}
	defer func() {
		if e := clean(); e != nil {
			slog.Error("ci cleanup", "run", run.ID, "err", e)
		}
	}()
	if err := r.Docker.EnsureNetwork(ctx); err != nil {
		return err
	}
	volume := fmt.Sprintf("depozo-%s-%d", r.Label, run.ID)
	if err := r.Docker.CreateVolume(ctx, volume, r.Label); err != nil {
		return err
	}
	var last string
	for i, s := range conf.Steps {
		fmt.Fprintf(log, "▶ %s (%s)\n", s.Name, s.Image)
		if err := r.Docker.Pull(ctx, s.Image); err != nil {
			return err
		}
		last, err = r.Docker.Create(ctx, container{Image: s.Image, Label: r.Label, Volume: volume, Script: s.Run, Env: env})
		if err != nil {
			return err
		}
		if i == 0 {
			pr, pw := io.Pipe()
			go func() { pw.CloseWithError(git.Archive(ctx, run.SHA, pw)) }()
			err := r.Docker.CopyIn(ctx, last, "/work", pr)
			pr.CloseWithError(errors.New("copy ended"))
			if err != nil {
				return err
			}
		}
		code, err := r.Docker.Run(ctx, last, log)
		log.Flush()
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("%s: exit code %d", s.Name, code)
		}
	}
	if run.Branch != repo.Branch {
		return nil
	}
	if conf.Docker != nil {
		fmt.Fprintf(log, "▶ docker build %s\n", conf.Docker.Image)
		if err := r.build(ctx, conf, volume, secrets, run.SHA, log); err != nil {
			return err
		}
	}
	if conf.Pages != "" {
		fmt.Fprintf(log, "▶ pages %s\n", conf.Pages)
		if !repo.Pages {
			return errors.New("the site is off: turn it on in the repository settings")
		}
		dir := path.Clean(conf.Pages)
		tar, err := r.Docker.CopyOut(ctx, last, path.Join("/work", dir)+"/.")
		if err != nil {
			return err
		}
		err = r.Publish(repo.ID, tar)
		tar.Close()
		if err != nil {
			return err
		}
	}
	if conf.Deploy {
		fmt.Fprintln(log, "▶ deploy")
		return r.deploy(ctx, repo, run)
	}
	return nil
}

// buildScript is fixed: the repository provides the Dockerfile, never the command.
// Only the latest image stays on the server, as a cache.
const buildScript = `
if [ -n "$REGISTRY_USER" ]; then printf %s "$REGISTRY_PASSWORD" | docker login "$REGISTRY" -u "$REGISTRY_USER" --password-stdin; fi
docker build --progress=plain --label depozo.build=1 --file "./$FILE" --tag "$IMAGE:latest" --tag "$IMAGE:$TAG" .
docker push "$IMAGE:$TAG"
docker push "$IMAGE:latest"
docker image rm "$IMAGE:$TAG" >/dev/null
docker image prune --force --filter label=depozo.build=1 >/dev/null
`

func (r *Runner) build(ctx context.Context, conf Config, volume string, secrets map[string]string, sha string, log *maskWriter) error {
	const image = "docker:cli"
	if err := r.Docker.Pull(ctx, image); err != nil {
		return err
	}
	registry, _, ok := strings.Cut(conf.Docker.Image, "/")
	if !ok || !strings.ContainsAny(registry, ".:") {
		registry = "docker.io"
	}
	id, err := r.Docker.Create(ctx, container{Image: image, Label: r.Label, Volume: volume, Script: buildScript, Socket: true, Env: []string{
		"IMAGE=" + conf.Docker.Image, "TAG=" + sha[:7], "FILE=" + conf.Docker.File, "REGISTRY=" + registry,
		"REGISTRY_USER=" + secrets["REGISTRY_USER"], "REGISTRY_PASSWORD=" + secrets["REGISTRY_PASSWORD"],
	}})
	if err != nil {
		return err
	}
	code, err := r.Docker.Run(ctx, id, log)
	log.Flush()
	if err == nil && code != 0 {
		err = fmt.Errorf("docker build: exit code %d", code)
	}
	return err
}

// deploy sends a GitHub-style push event, which Dokploy and similar tools understand.
func (r *Runner) deploy(ctx context.Context, repo store.Repo, run store.Run) error {
	if len(repo.Webhook) == 0 {
		return errors.New("no deployment address: add it in the repository settings")
	}
	address, err := r.Box.Open(repo.Webhook)
	if err != nil {
		return err
	}
	link := r.URL + "/" + repo.Name
	commit := map[string]any{"id": run.SHA, "message": "Depozo run " + fmt.Sprint(run.ID), "url": link + "/commit/" + run.SHA, "added": []string{}, "modified": []string{}, "removed": []string{}}
	body, _ := json.Marshal(map[string]any{
		"ref": "refs/heads/" + run.Branch, "after": run.SHA, "head_commit": commit, "commits": []any{commit},
		"repository": map[string]any{"name": repo.Name, "full_name": repo.Name, "html_url": link, "clone_url": link + ".git", "default_branch": repo.Branch},
	})
	req, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(body))
	if err != nil {
		return errors.New("the deployment address is invalid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("User-Agent", "depozo")
	res, err := r.Hook.Do(req)
	if err != nil {
		return errors.New("the deployment address did not answer") // the error text would reveal the address
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("the deployment address answered %d", res.StatusCode)
	}
	return nil
}

var secretRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// ValidSecret refuses names that would change how steps run.
func ValidSecret(name string) bool {
	return secretRe.MatchString(name) && name != "CI" && name != "PATH" && !strings.HasPrefix(name, "DEPOZO_") && !strings.HasPrefix(name, "LD_")
}
