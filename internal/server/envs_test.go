package server

import (
	"context"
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
	if _, b := boss.get("/app/env/prod/settings"); plain != 0 || !strings.Contains(b, "very-secret") || !strings.Contains(b, "HOME_URL=http://app.apps.localhost") {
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
	if _, b := boss.get("/app/env/pr-2/settings"); strings.Contains(b, "very-secret") || !strings.Contains(b, "KEY=other") {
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
		{"vars", "nope"}, {"domain", "x.apps.localhost"}, {"domain", "a`) || Host(`b.fr"}, {"domain", "127.0.0.1"}, {"folders", "data"}, {"folders", "/"}} {
		full := append([]string{"name", "test", "kind", "build", "source", "Dockerfile", "branch", "main"}, bad...)
		if code, _ := boss.post("/app/env", full...); code != 400 && code != 409 {
			t.Errorf("%q was accepted: %d", bad, code)
		}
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

// TestDeployLive needs a real Docker: DEPOZO_LIVE=1 go test ./internal/server -run Live
func TestDeployLive(t *testing.T) {
	if os.Getenv("DEPOZO_LIVE") == "" {
		t.Skip("DEPOZO_LIVE is not set")
	}
	s, err := New(Config{Data: t.TempDir(), URL: "http://localhost:18080", Addr: ":18080", AppsURL: "http://apps.localhost:18081"})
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
	defer s.Deploys.RemoveProxy(context.Background())
	defer func() {
		if err := s.dropRepo(repo.ID); err != nil {
			t.Error(err)
		}
	}()
	boss.post("/live/settings/ci", "on", "1")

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

	wait := func(env, state string) store.Deploy {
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
	// From another container Traefik has a name, from the machine a port.
	at := "http://" + s.Deploys.ProxyName()
	if _, err := http.Get(at); err != nil {
		at = "http://127.0.0.1:18081"
	}
	see := func(host string) string {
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
	ok := func(host, text string) {
		t.Helper()
		got := ""
		for range 50 {
			if got = see(host); strings.HasPrefix(got, "200") && strings.Contains(got, text) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("%s: got %q, want %q", host, got, text)
	}

	if code, b := boss.post("/live/env", "name", "prod", "kind", "build", "source", "Dockerfile", "branch", "main", "replicas", "2", "vars", "KEY=very-secret", "postgres", "1"); code != 303 {
		t.Fatal(code, b)
	}
	first := wait("prod", "passed")
	if _, err := http.Get("http://" + s.Deploys.ProxyName()); err == nil {
		at = "http://" + s.Deploys.ProxyName()
	}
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

	// Database: what was saved comes back.
	sql := func(q string) string {
		t.Helper()
		out, err := s.Deploys.SQL(ctx, 1, q)
		if err != nil {
			t.Fatal(q, err, out)
		}
		return strings.TrimSpace(out)
	}
	sql("CREATE TABLE plants(name text); INSERT INTO plants VALUES ('mint')")
	if code, b := boss.post("/live/env/prod/dumps"); code != 303 {
		t.Fatal(code, b)
	}
	sql("DROP TABLE plants")
	dumps, _ := s.Deploys.Dumps(1)
	if len(dumps) != 1 {
		t.Fatal("dumps", dumps)
	}
	if code, b := boss.post("/live/env/prod/dumps/"+dumps[0].Name+"/restore", "confirm", "prod"); code != 303 {
		t.Fatal(code, b)
	}
	if got := sql("SELECT name FROM plants"); got != "mint" {
		t.Fatal("restored", got)
	}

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
