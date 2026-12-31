package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

// TestFollow checks which commits get deployed. Nothing runs: the queue is only read.
func TestFollow(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	repo, f := project(t, s, boss, "app")
	form := []string{"name", "prod", "kind", "build", "source", "Dockerfile", "branch", "main", "vars", "KEY=very-secret\nHOME_URL={url}", "postgres", "1"}
	if code, _ := boss.post("/app/env", form...); code != 400 {
		t.Fatal("created while programs are off", code)
	}
	boss.post("/app/settings/ci", "on", "1")
	if code, b := boss.post("/app/env", form...); code != 303 {
		t.Fatal(code, b)
	}
	list := func(name string) (out []string) {
		t.Helper()
		ds, err := store.List(s.DB, store.ScanDeploy, store.DeployQuery+"JOIN envs e ON e.id = d.env_id WHERE e.name = ? ORDER BY d.id", name)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range ds {
			out = append(out, d.Title+" "+d.State)
		}
		return out
	}
	want := func(name string, titles ...string) {
		t.Helper()
		if got := list(name); !slices.Equal(got, titles) {
			t.Fatalf("%s: got %q, want %q", name, got, titles)
		}
	}
	want("prod", "edit README.md queued")

	var plain int
	s.DB.QueryRow("SELECT instr(vars, 'very-secret') FROM envs").Scan(&plain)
	if _, b := boss.get("/app/env/prod/vars"); plain != 0 || !strings.Contains(b, "very-secret") || !strings.Contains(b, "HOME_URL={url}") {
		t.Fatal("variables", plain, b)
	}
	if _, b := boss.get("/app/env/prod"); strings.Contains(b, "very-secret") {
		t.Fatal("the page shows a secret")
	}

	// A push to its branch deploys once and replaces the waiting one; another branch does nothing.
	f.git("checkout", "-q", "main")
	f.commit("b.txt", "b")
	f.git("push", "-q", boss.remote("app"), "main")
	want("prod", "edit README.md skipped", "edit b.txt queued")

	// Previews: the open pull request (2) gets one, with its own variables and databases.
	boss.post("/app/settings/previews", "on", "1", "vars", "KEY=other")
	want("pr-2", "edit a.txt queued")
	if _, b := boss.get("/app/env/pr-2/vars"); strings.Contains(b, "very-secret") || !strings.Contains(b, "KEY=other") {
		t.Fatal("the preview has the wrong variables")
	}
	f.git("checkout", "-q", "side")
	f.commit("c.txt", "c")
	f.git("push", "-q", boss.remote("app"), "side")
	want("pr-2", "edit a.txt skipped", "edit c.txt queued")
	want("prod", "edit README.md skipped", "edit b.txt queued")

	// With a CI file, a commit waits for its green run.
	f.git("checkout", "-q", "main")
	f.commit(".depozo.yml", "steps: [{image: alpine, run: 'true'}]")
	s.DB.Exec("CREATE TRIGGER still AFTER INSERT ON runs BEGIN UPDATE runs SET state = 'running' WHERE id = NEW.id; END")
	f.git("push", "-q", boss.remote("app"), "main")
	want("prod", "edit README.md skipped", "edit b.txt queued")
	s.DB.Exec("UPDATE runs SET state = 'passed'")
	s.CI.Passed(store.Run{RepoID: repo.ID})
	s.CI.Passed(store.Run{RepoID: repo.ID})
	want("prod", "edit README.md skipped", "edit b.txt skipped", "edit .depozo.yml queued")

	for _, bad := range [][]string{{"name", "Prod"}, {"name", "new"}, {"name", "pr-9"}, {"name", "prod"}, {"source", "../x"}, {"source", "/x"}, {"branch", "ghost"}, {"kind", "x"}, {"replicas", "11"},
		{"vars", "nope"}, {"kind", "stack"}, {"folders", "data"}, {"folders", "/"}} {
		full := append([]string{"name", "test", "kind", "build", "source", "Dockerfile", "branch", "main"}, bad...)
		if code, _ := boss.post("/app/env", full...); code != 400 && code != 409 {
			t.Errorf("%q was accepted: %d", bad, code)
		}
	}
}

// proxy reads what Traefik is told.
func proxy(t *testing.T, s *Server) string {
	t.Helper()
	res, b := visitor(t, s).do("GET", "/api/proxy", nil, "Authorization", "Bearer "+s.Deploys.Token)
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode, b)
	}
	return b
}

func TestDomains(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	project(t, s, boss, "app")
	boss.post("/app/settings/ci", "on", "1")
	for _, name := range []string{"prod", "dev"} {
		if code, b := boss.post("/app/env", "name", name, "kind", "build", "source", "Dockerfile", "branch", "main", "vars", "HOME_URL={url}"); code != 303 {
			t.Fatal(code, b)
		}
	}
	deploys := func() (n int) { s.DB.QueryRow("SELECT COUNT(*) FROM deploys").Scan(&n); return n }
	add := func(env, host string, more ...string) int {
		code, _ := boss.post("/app/env/"+env+"/domains", append([]string{"host", host}, more...)...)
		return code
	}
	for _, bad := range []string{"", "x.apps.localhost", "a`) || Host(`b.fr", "127.0.0.1", "localhost"} {
		if code := add("prod", bad); code != 400 {
			t.Errorf("%q was accepted: %d", bad, code)
		}
	}
	before := deploys()
	if add("prod", "Shop.example.com", "redirect", "1") != 303 || add("prod", "www.example.com", "redirect", "1") != 303 {
		t.Fatal("domains")
	}
	if deploys() != before+1 {
		t.Error("the application must learn its new address once", before, deploys())
	}
	if code := add("dev", "www.example.com"); code != 409 {
		t.Error("one domain for two environments", code)
	}
	find := func(host string) (d store.Domain) {
		t.Helper()
		all, err := s.DB.Domains("WHERE host = ?", host)
		if err != nil || len(all) != 1 {
			t.Fatal(host, all, err)
		}
		return all[0]
	}
	shop, www := find("shop.example.com"), find("www.example.com")
	if !shop.Main || shop.Redirect || www.Main || !www.Redirect {
		t.Fatal("the first one is the main one and never redirects", shop, www)
	}
	s.DB.Exec("UPDATE deploys SET live = 1 WHERE env_id = 1 AND id = (SELECT MAX(id) FROM deploys WHERE env_id = 1)")
	if b := proxy(t, s); !strings.Contains(b, "Host(`www.example.com`)") || !strings.Contains(b, `"replacement":"http://shop.example.com:`) && !strings.Contains(b, `"replacement":"http://shop.example.com/`) {
		t.Error("no redirection", b)
	}
	do := func(env string, d store.Domain, what string) int {
		code, _ := boss.post("/app/env/"+env+"/domains/"+strconv.FormatInt(d.ID, 10), "do", what)
		return code
	}
	if code := do("dev", shop, "delete"); code != 404 {
		t.Error("changed through another environment", code)
	}
	do("prod", www, "main")
	if www = find("www.example.com"); !www.Main || www.Redirect || find("shop.example.com").Main {
		t.Error("main address", www)
	}
	do("prod", www, "delete")
	if !find("shop.example.com").Main {
		t.Error("nothing took the place of the main address")
	}
}

// TestWithoutCode checks that a project without repository has no trace of one.
func TestWithoutCode(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	if code, _ := user(t, s, "sam", false).post("/new/app", "project", "x", "kind", "image", "source", "nginx"); code != 403 {
		t.Fatal("anyone can start a program", code)
	}
	if code, _ := boss.post("/new/app", "project", "bad", "name", "prod", "kind", "build", "source", "Dockerfile"); code != 400 {
		t.Fatal("built without code", code)
	}
	if _, err := s.DB.Repo("bad"); err == nil {
		t.Fatal("a project that failed is still there")
	}
	if code, b := boss.post("/new/app", "project", "stats", "name", "prod", "kind", "stack", "vars", "SHARED=mine", "compose", "services:\n  web:\n    image: nginx:alpine\n    ports: ['80']\n"); code != 303 {
		t.Fatal(code, b)
	}
	repo, err := s.DB.Repo("stats")
	if err != nil || repo.Code {
		t.Fatal(repo, err)
	}
	if _, err := os.Stat(string(s.git(repo.ID))); err == nil {
		t.Error("a repository was created")
	}
	for path, want := range map[string]int{"": 200, "/issues": 200, "/env/prod": 200, "/env/prod/settings": 200, "/env/new": 200, "/settings": 200, "/tree/main": 404, "/commits/main": 404, "/pulls": 404, "/ci": 404,
		"/releases": 404, "/branches": 404} {
		if code, b := boss.get("/stats" + path); code != want {
			t.Errorf("%s: got %d, want %d\n%s", path, code, want, b)
		}
	}
	req, _ := http.NewRequest("GET", s.URL+"/stats.git/info/refs?service=git-upload-pack", nil)
	req.SetBasicAuth("boss", boss.key)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 404 {
		t.Error("git", res, err)
	}
	for _, path := range []string{"commits", "pulls", "runs", "releases"} {
		if res, _ := boss.do("GET", "/api/v1/repos/stats/"+path, nil); res.StatusCode != 404 {
			t.Errorf("api %s: %d", path, res.StatusCode)
		}
	}
	if code, b := boss.post("/stats/settings/vars", "vars", "SHARED=all\nTEAM=all"); code != 303 {
		t.Fatal(code, b)
	}
	if code, b := boss.post("/stats/settings/code"); code != 303 {
		t.Fatal(code, b)
	}
	if code, _ := boss.get("/stats/pulls"); code != 200 {
		t.Error("the repository that was added does not show", code)
	}
}

func TestTasks(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	if code, b := boss.post("/new/app", "project", "app", "name", "prod", "kind", "image", "source", "nginx:alpine"); code != 303 {
		t.Fatal(code, b)
	}
	const tasks = "/app/env/prod/tasks"
	if code, _ := boss.post(tasks, "name", "x", "command", "true", "cron", "61 * * * *"); code != 400 {
		t.Error("bad time accepted", code)
	}
	if code, b := boss.post(tasks, "name", "clean", "command", "true", "cron", "*/5 * * * *"); code != 303 {
		t.Fatal(code, b)
	}
	if code, b := boss.get(tasks); code != 200 || !strings.Contains(b, "*/5 * * * *") {
		t.Fatal(code, b)
	}
	var next int64
	s.DB.QueryRow("SELECT next_at FROM tasks").Scan(&next)
	if in := next - time.Now().Unix(); in < 0 || in > 300 {
		t.Error("next time is in", in)
	}
	if code, b := boss.post(tasks+"/1", "do", "delete"); code != 303 {
		t.Fatal(code, b)
	}
}

func TestProxyConfig(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	if code, _ := visitor(t, s).get("/api/proxy"); code != 404 {
		t.Fatal("open to everyone", code)
	}
	res, b := visitor(t, s).do("GET", "/api/proxy", nil, "Authorization", "Bearer "+s.Deploys.Token)
	if res.StatusCode != 200 || !strings.Contains(b, "Host(`127.0.0.1`)") {
		t.Fatal(res.StatusCode, b)
	}
}

// rig is a real server, for the tests that need Docker: DEPOZO_LIVE=1 go test ./internal/server -run Live
type rig struct {
	t    *testing.T
	s    *Server
	boss *person
	u    *store.User
	repo store.Repo
	apps string // the port of Traefik
}

func newRig(t *testing.T, port int) *rig {
	t.Helper()
	if os.Getenv("DEPOZO_LIVE") == "" {
		t.Skip("DEPOZO_LIVE is not set")
	}
	t.Parallel()
	s, err := New(Config{Data: t.TempDir(), URL: fmt.Sprint("http://localhost:", port), Addr: fmt.Sprint(":", port), AppsURL: fmt.Sprint("http://apps.localhost:", port+1)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan error)
	go func() { ended <- s.Serve(ctx) }()
	t.Cleanup(func() { stop(); <-ended })
	for range 50 {
		if r, err := http.Get(s.URL + "/healthz"); err == nil {
			r.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	boss := user(t, s, "boss", true)
	u := &store.User{ID: boss.id, Name: "boss", IsOwner: true}
	repo, err := s.createRepo(ctx, u, "live", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.dropRepo(repo.ID); err != nil {
			t.Error(err)
		}
		if left, err := s.Deploys.Leftovers(ctx); err != nil || len(left) > 0 {
			t.Error("left behind", left, err)
		}
		s.Deploys.RemoveProxy(ctx)
	})
	boss.post("/live/settings/ci", "on", "1")
	return &rig{t, s, boss, u, repo, fmt.Sprint(port + 1)}
}

func (r *rig) wait(env, state string) store.Deploy {
	t, s := r.t, r.s
	t.Helper()
	for range 1200 {
		d, err := store.ScanDeploy(s.DB.QueryRow(store.DeployQuery+"JOIN envs e ON e.id = d.env_id WHERE e.name = ? ORDER BY d.id DESC LIMIT 1", env))
		if err == nil && d.Done() {
			if log, _ := os.ReadFile(s.Deploys.LogPath(d.ID)); d.State != state || strings.Contains(string(log), "very-secret") {
				t.Fatalf("%s: %s, want %s\n%s", env, d.State, state, log)
			}
			t.Logf("%s %s in %ds", env, d.State, d.EndedAt-d.StartedAt)
			return d
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("too slow")
	return store.Deploy{}
}

// see visits an application. From another container Traefik has a name, from the machine a port.
func (r *rig) see(host string) string {
	at := "http://" + r.s.Deploys.ProxyName()
	if res, err := http.Get(at); err == nil {
		res.Body.Close()
	} else {
		at = "http://127.0.0.1:" + r.apps
	}
	req, _ := http.NewRequest("GET", at, nil)
	req.Host, req.Close = host+".apps.localhost", true
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.Status + " " + string(b)
}
func (r *rig) ok(host, text string) {
	t := r.t
	t.Helper()
	got := ""
	for range 50 {
		if got = r.see(host); strings.HasPrefix(got, "200") && strings.Contains(got, text) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("%s: got %q, want %q", host, got, text)
}

func TestDeployLive(t *testing.T) {
	r := newRig(t, 18080)
	s, boss, u, repo, wait, ok, see, ctx := r.s, r.boss, r.u, r.repo, r.wait, r.ok, r.see, t.Context()

	// The page says which container answers, so that copies can be counted.
	const app = `FROM alpine:3.23
RUN apk add --no-cache busybox-extras && mkdir /www
EXPOSE 8000
STOPSIGNAL SIGKILL
CMD echo "started with $KEY"; echo "VERSION $(hostname) $KEY" > /www/index.html; exec busybox-extras httpd -f -p 8000 -h /www
`
	f := folder{t, t.TempDir()}
	f.git("init", "-qb", "main")
	f.commit("Dockerfile", strings.Replace(app, "VERSION", "one", 1))
	push := func() { f.git("push", "-q", boss.remote("live"), "HEAD") }
	push()

	if code, b := boss.post("/live/env", "name", "prod", "kind", "build", "source", "Dockerfile", "branch", "main", "replicas", "2", "vars", "KEY=very-secret", "postgres", "1"); code != 303 {
		t.Fatal(code, b)
	}
	first := wait("prod", "passed")
	ok("live", "one")
	seen := map[string]bool{}
	for range 10 {
		seen[see("live")] = true
	}
	if len(seen) != 2 {
		t.Fatal("the two copies do not share the visitors", seen)
	}
	if _, b := boss.get("/live/env/prod/logs?plain"); !strings.Contains(b, "started with ***") {
		t.Fatalf("logs: %q", b)
	}
	if _, b := boss.get("/live/env/prod/load"); !strings.Contains(b, `"memory":`) || strings.Contains(b, `"memory":0,`) {
		t.Fatal("load", b)
	}

	// A new version arrives without a single failed visit.
	lost := make(chan string, 1)
	watch, done := context.WithCancel(ctx)
	go func() {
		bad := ""
		for watch.Err() == nil {
			if got := see("live"); !strings.HasPrefix(got, "200") {
				bad = got
			}
			time.Sleep(20 * time.Millisecond)
		}
		lost <- bad
	}()
	f.commit("Dockerfile", strings.Replace(app, "VERSION", "two", 1))
	push()
	time.Sleep(300 * time.Millisecond)
	wait("prod", "passed")
	ok("live", "two")
	done()
	if bad := <-lost; bad != "" {
		t.Error("a visitor saw an error during the change:", bad)
	}

	// A broken version never replaces the good one.
	f.commit("Dockerfile", "FROM alpine:3.23\nEXPOSE 8000\nCMD echo broken; exit 3\n")
	push()
	time.Sleep(300 * time.Millisecond)
	wait("prod", "failed")
	ok("live", "two")

	// Back to the first version, without building.
	if code, b := boss.post("/live/env/prod/deploys/"+strconv.FormatInt(first.ID, 10)+"/restore", "x", "x"); code != 303 {
		t.Fatal(code, b)
	}
	if log, _ := os.ReadFile(s.Deploys.LogPath(wait("prod", "passed").ID)); strings.Contains(string(log), "▶ build") {
		t.Fatal("it was built again")
	}
	ok("live", "one")

	// Compose, with a job that runs first, then a preview that ends with its pull request.
	f.git("checkout", "-qb", "dev")
	os.WriteFile(f.dir+"/Dockerfile", []byte(strings.Replace(app, "VERSION", "three", 1)), 0o644)
	f.commit("compose.yml", "services:\n  web:\n    build: .\n    ports: ['80:8000']\n    depends_on: {setup: {condition: service_completed_successfully}}\n  setup:\n    image: alpine:3.23\n    command: sh -c 'echo ready > /shared/x'\n    volumes: ['shared:/shared']\nvolumes: {shared: }\n")
	push()
	if code, b := boss.post("/live/env", "name", "dev", "kind", "compose", "source", "compose.yml", "branch", "dev"); code != 303 {
		t.Fatal(code, b)
	}
	wait("dev", "passed")
	ok("dev-live", "three")
	f.git("checkout", "-qb", "idea")
	f.commit("x", "x")
	push()
	it, err := s.createPull(ctx, repo, u, "idea", "dev", "Idea", "")
	if err != nil {
		t.Fatal(err)
	}
	boss.post("/live/settings/previews", "on", "1")
	wait("pr-1", "passed")
	ok("pr-1-live", "three")
	if _, err := s.changeState(ctx, repo, u, auth.Admin, it.Number, false); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if e, _ := s.Preview(repo.ID, 1); e == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got := see("pr-1-live"); strings.HasPrefix(got, "200") {
		t.Fatal("the preview is still there", got)
	}

	// Stop, start, delete: nothing stays behind.
	if code, b := boss.post("/live/env/dev/power", "do", "stop"); code != 303 {
		t.Fatal(code, b)
	}
	if got := see("dev-live"); strings.HasPrefix(got, "200") {
		t.Fatal("still online after stop", got)
	}
	if code, b := boss.post("/live/env/dev/power", "do", "start"); code != 303 {
		t.Fatal(code, b)
	}
	ok("dev-live", "three")
	for _, e := range []string{"dev", "prod"} {
		if code, b := boss.post("/live/env/"+e+"/delete", "confirm", e); code != 303 {
			t.Fatal(code, b)
		}
	}
	if left, err := s.Deploys.Leftovers(ctx); err != nil || len(left) > 0 {
		t.Fatal("left behind", left, err)
	}
}

// TestDataLive checks what surrounds an application: copies, tasks, measures and alerts.
func TestDataLive(t *testing.T) {
	r := newRig(t, 18090)
	s, boss, ctx := r.s, r.boss, t.Context()
	wait, ok := r.wait, r.ok
	// Data: what was saved comes back.
	if code, b := boss.post("/live/env", "name", "data", "kind", "image", "source", "nginx:alpine", "vars", "KEY=very-secret", "folders", "/keep", "postgres", "1"); code != 303 {
		t.Fatal(code, b)
	}
	wait("data", "passed")
	sql := func(q string) string {
		t.Helper()
		out, err := s.Deploys.SQL(ctx, 1, q)
		if err != nil {
			t.Fatal(q, err, out)
		}
		return strings.TrimSpace(out)
	}
	sql("CREATE TABLE plants(name text); INSERT INTO plants VALUES ('mint')")
	data := func() store.Env {
		e, err := store.ScanEnv(s.DB.QueryRow(store.EnvQuery + "WHERE e.id = 1"))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// A task runs inside, and its log hides the secrets.
	task := func(command, state string) string {
		t.Helper()
		boss.post("/live/env/data/tasks", "name", "job", "command", command, "cron", "0 3 * * *")
		var id int64
		s.DB.QueryRow("SELECT MAX(id) FROM tasks").Scan(&id)
		if code, b := boss.post("/live/env/data/tasks/"+strconv.FormatInt(id, 10), "do", "run"); code != 303 {
			t.Fatal(code, b)
		}
		for range 100 {
			r, err := store.ScanTaskRun(s.DB.QueryRow(store.TaskRunQuery+"WHERE task_id = ?", id))
			if err != nil {
				t.Fatal(err)
			}
			if r.State != "running" {
				log, _ := os.ReadFile(s.Deploys.TaskLog(r.ID))
				if r.State != state {
					t.Fatalf("%s: %s\n%s", command, r.State, log)
				}
				return string(log)
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("the task never ends")
		return ""
	}
	if log := task("echo key=$KEY; mkdir -p /keep/deep; echo leaf > /keep/deep/a; chown -R 1234 /keep/deep", "passed"); !strings.Contains(log, "key=***") {
		t.Fatal("task log", log)
	}
	task("exit 3", "failed")

	// Copies go to a remote storage, and come back from it when this server lost its own.
	far := newFakeS3()
	defer far.Close()
	if code, b := boss.post("/-/backups/storage", "endpoint", far.URL, "region", "auto", "bucket", "box", "prefix", "here", "key", "k", "secret", "s", "hour", "4", "keep", "2"); code != 303 {
		t.Fatal(code, b)
	}
	if code, b := boss.post("/live/env/data/backups"); code != 303 {
		t.Fatal(code, b)
	}
	sql("DROP TABLE plants")
	task("rm -rf /keep/deep; echo new > /keep/b", "passed")
	saves, err := s.Deploys.Saves(ctx, data())
	if err != nil || len(saves) != 1 || !saves[0].Here || !saves[0].Away {
		t.Fatal("copies", saves, err)
	}
	if err := os.Remove(s.Deploys.SaveDir + "/1/" + saves[0].Name); err != nil {
		t.Fatal(err)
	}
	if code, b := boss.post("/live/env/data/backups/"+saves[0].Name+"/restore", "confirm", "data"); code != 303 {
		t.Fatal(code, b)
	}
	if got := sql("SELECT name FROM plants"); got != "mint" {
		t.Fatal("restored", got)
	}
	if log := task("ls /keep; cat /keep/deep/a; stat -c %u /keep/deep/a", "passed"); log != "deep\nleaf\n1234\n" {
		t.Fatalf("folders restored: %q", log)
	}
	ok("data-live", "nginx")
	if code, b := boss.post("/-/backups/now"); code != 303 {
		t.Fatal(code, b)
	}
	if len(far.names("here/_depozo/")) != 1 || len(far.names("here/data-live/")) != 1 {
		t.Fatal("remote copies", far.names(""))
	}

	// Two measures make a point; a container that stops makes one alert.
	var alerts []string
	s.Deploys.Notify = func(msg string, args ...any) { alerts = append(alerts, tr("en", msg, args...)) }
	now := time.Now().Add(time.Hour)
	minute := func() { now = now.Add(time.Minute); s.Deploys.Minute(ctx, now); time.Sleep(1100 * time.Millisecond) }
	minute()
	minute()
	if p, err := s.Deploys.Points(1, now.Unix()-600, 60); err != nil || len(p) == 0 || p[0].Memory == 0 {
		t.Fatal("measures", p, err)
	}
	parts, _ := s.Deploys.Status(ctx, 1)
	for _, p := range parts[1] {
		if !p.Database {
			s.Deploys.Docker.Halt(ctx, p.ID)
		}
	}
	minute()
	minute()
	minute()
	if !slices.Equal(alerts, []string{"live / data is down"}) {
		t.Fatalf("alerts %q", alerts)
	}
	for _, p := range parts[1] {
		if !p.Database {
			if code, b := boss.post("/live/env/data/containers/" + p.ID + "/restart"); code != 303 {
				t.Fatal(code, b)
			}
		}
	}
	minute()
	if len(alerts) != 2 || alerts[1] != "live / data is online again" {
		t.Fatalf("alerts %q", alerts)
	}
	ok("data-live", "nginx")
}
