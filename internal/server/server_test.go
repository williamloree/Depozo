package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/backup"
	"github.com/williamloree/depozo/internal/store"
)

func start(t *testing.T, data string) *Server {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Data: data, URL: "http://" + l.Addr().String(), PagesDomain: "pages.test", AppsURL: "http://apps.localhost"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	s.CI.Start(ctx)
	h := &http.Server{Handler: s}
	go h.Serve(l)
	t.Cleanup(func() { h.Close(); stop(); time.Sleep(50 * time.Millisecond); s.DB.Close() })
	return s
}

type person struct {
	t    *testing.T
	s    *Server
	name string
	id   int64
	key  string
	web  *http.Client
}

func visitor(t *testing.T, s *Server) *person {
	return &person{t: t, s: s, web: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// user creates an account, a browser session and an access key.
func user(t *testing.T, s *Server, name string, owner bool) *person {
	t.Helper()
	p := visitor(t, s)
	p.name = name
	res, err := s.DB.Exec("INSERT INTO users(name, password, is_owner, created_at) VALUES (?,?,?,0)", name, auth.HashPassword("password-"+name), owner)
	if err != nil {
		t.Fatal(err)
	}
	p.id, _ = res.LastInsertId()
	if p.key, err = s.createKey(p.id, "pc"); err != nil {
		t.Fatal(err)
	}
	p.web.Jar, _ = cookiejar.New(nil)
	if code, _ := p.post("/login", "name", name, "password", "password-"+name); code != 303 {
		t.Fatal("login", code)
	}
	return p
}

func (p *person) do(method, path string, body io.Reader, head ...string) (*http.Response, string) {
	p.t.Helper()
	req, err := http.NewRequest(method, p.s.URL+path, body)
	if err != nil {
		p.t.Fatal(err)
	}
	for i := 0; i < len(head); i += 2 {
		if head[i] == "Host" {
			req.Host = head[i+1]
		}
		req.Header.Set(head[i], head[i+1])
	}
	if strings.HasPrefix(path, "/api/") && p.key != "" {
		req.Header.Set("Authorization", "Bearer "+p.key)
	}
	res, err := p.web.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func (p *person) get(path string) (int, string) {
	p.t.Helper()
	res, b := p.do("GET", path, nil)
	return res.StatusCode, b
}

func (p *person) post(path string, kv ...string) (int, string) {
	p.t.Helper()
	f := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		f.Set(kv[i], kv[i+1])
	}
	res, b := p.do("POST", path, strings.NewReader(f.Encode()), "Content-Type", "application/x-www-form-urlencoded")
	return res.StatusCode, b
}

func (p *person) grant(repo store.Repo, l auth.Level) {
	if _, err := p.s.DB.Exec("INSERT INTO access VALUES (?,?,?)", repo.ID, p.id, l); err != nil {
		p.t.Fatal(err)
	}
}

type folder struct {
	t   *testing.T
	dir string
}

func (f folder) try(args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@t", "-c", "core.autocrlf=false", "-c", "commit.gpgsign=false", "-c", "credential.helper="}, args...)...)
	c.Dir = f.dir
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	out, err := c.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (f folder) git(args ...string) string {
	f.t.Helper()
	out, err := f.try(args...)
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func (f folder) commit(name, text string) string {
	f.t.Helper()
	os.WriteFile(filepath.Join(f.dir, name), []byte(text), 0o644)
	f.git("add", "-A")
	f.git("commit", "-qm", "edit "+name)
	return f.git("rev-parse", "HEAD")
}

func (p *person) remote(repo string) string {
	return strings.Replace(p.s.URL, "://", "://"+p.name+":"+p.key+"@", 1) + "/" + repo + ".git"
}

// project is a repository with a main branch, a side branch, a tag, an issue (1) and a pull request (2).
func project(t *testing.T, s *Server, owner *person, name string) (store.Repo, folder) {
	t.Helper()
	ctx := context.Background()
	u := &store.User{ID: owner.id, Name: owner.name, IsOwner: true}
	repo, err := s.createRepo(ctx, u, name, "")
	if err != nil {
		t.Fatal(err)
	}
	f := folder{t, t.TempDir()}
	f.git("init", "-qb", "main")
	f.commit("README.md", "# hello\n<script>alert(1)</script>\n![x](img.png)\n")
	f.git("tag", "v1")
	f.git("checkout", "-qb", "side")
	f.commit("a.txt", "one\ntwo\n")
	f.git("push", "-q", owner.remote(name), "main", "side", "v1")
	if _, err := s.createIssue(repo, u, "Bug", "<img src=x onerror=alert(1)> **bold**"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createPull(ctx, repo, u, "side", "main", "Side", ""); err != nil {
		t.Fatal(err)
	}
	return repo, f
}

// TestAccess walks through every route of the server with every kind of person.
func TestAccess(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	repo, _ := project(t, s, boss, "secret")
	people := map[string]*person{"visitor": visitor(t, s), "stranger": user(t, s, "stranger", false), "reader": user(t, s, "reader", false),
		"writer": user(t, s, "writer", false), "admin": user(t, s, "admin", false), "owner": boss}
	rank := map[string]auth.Level{}
	for n, l := range map[string]auth.Level{"reader": auth.Read, "writer": auth.Write, "admin": auth.Admin} {
		people[n].grant(repo, l)
		rank[n] = l
	}
	if _, err := s.DB.Exec("INSERT INTO envs(repo_id, name, kind, branch, source, host, created_at) VALUES (?, 'prod', 'build', 'main', 'Dockerfile', 'secret', 0)", repo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec("INSERT INTO deploys(env_id, sha, title, author, state, live, created_at) VALUES (1, 'abc', 'hello', 'boss', 'passed', 1, 0)"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"INSERT INTO tasks(env_id, name, service, command, cron, next_at) VALUES (1, 'hello', '', 'true', '* * * * *', 0)", "INSERT INTO task_runs(task_id, state, started_at) VALUES (1, 'passed', 0)",
		"INSERT INTO domains(env_id, host, main) VALUES (1, 'hello.example.com', 1)"} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	param := regexp.MustCompile(`\{([a-z]+)(\.\.\.)?\}`)
	values := map[string]string{"repo": "secret", "path": "main", "sha": "main", "n": "2", "id": "1", "tag": "v1", "file": "x", "key": "k", "env": "prod"}
	checked := 0
	for _, rt := range s.routes {
		method, path, _ := strings.Cut(rt.pattern, " ")
		inRepo := strings.Contains(path, "{repo}")
		path = param.ReplaceAllStringFunc(strings.TrimSuffix(path, "{$}"), func(m string) string { return values[param.FindStringSubmatch(m)[1]] })
		for who, p := range people {
			want := 0 // allowed
			switch {
			case rt.need == public || who == "owner":
			case who == "visitor":
				want = 303
				if rt.api() || method != "GET" {
					want = 401
				}
			case inRepo && rank[who] == auth.None:
				want = 404
			case rt.need == owner || rt.need == write && rank[who] < auth.Write || rt.need == admin && rank[who] < auth.Admin:
				want = 403
			}
			if want == 0 && method != "GET" {
				continue // allowed changes have their own tests
			}
			res, body := p.do(method, path, nil)
			checked++
			switch {
			case want == 303 && (res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), "/login")), want > 0 && res.StatusCode != want:
				t.Errorf("%s as %s: got %d, want %d", rt.pattern, who, res.StatusCode, want)
			case want == 0 && (res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode >= 500 && res.StatusCode != 502 || // 502: this computer has no Docker
				strings.HasPrefix(res.Header.Get("Location"), "/login")):
				t.Errorf("%s as %s: refused with %d", rt.pattern, who, res.StatusCode)
			case want > 0 && who != "reader" && who != "writer" && who != "admin" && strings.Contains(body, "hello"):
				t.Errorf("%s as %s: content leaked", rt.pattern, who)
			}
		}
	}
	if checked < 200 {
		t.Fatal("only", checked, "checks ran")
	}
	// A private repository and a missing one must look the same.
	_, a := people["stranger"].get("/secret")
	_, b := people["stranger"].get("/missing")
	if a != b {
		t.Error("the answer reveals that a private repository exists")
	}
	if code, _ := people["visitor"].post("/login", "name", "boss", "password", "nope"); code != 401 {
		t.Error("wrong password:", code)
	}
}

func TestSetupAndInvite(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	v := visitor(t, s)
	v.web.Jar, _ = cookiejar.New(nil)
	if code, _ := v.get("/setup?key=wrong"); code != 404 {
		t.Fatal("setup without the link:", code)
	}
	if code, _ := v.post("/setup", "name", "eve", "password", "0123456789"); code != 404 {
		t.Fatal("setup without the link:", code)
	}
	link, _ := url.Parse(s.SetupURL())
	if code, _ := v.get(link.RequestURI()); code != 200 {
		t.Fatal(code)
	}
	if code, b := v.post("/setup", "key", link.Query().Get("key"), "name", "boss", "password", "0123456789"); code != 303 {
		t.Fatal(code, b)
	}
	if code, _ := v.post("/setup", "key", link.Query().Get("key"), "name", "eve", "password", "0123456789"); code != 404 {
		t.Fatal("setup worked twice:", code)
	}
	_, page := v.post("/members/invite")
	path := regexp.MustCompile(`/invite/[\w-]+`).FindString(strings.ReplaceAll(page, "/members/invite", ""))
	bob := visitor(t, s)
	bob.web.Jar, _ = cookiejar.New(nil)
	if code, b := bob.post(path, "name", "bob", "password", "0123456789"); code != 303 {
		t.Fatal(code, b)
	}
	if code, _ := bob.get("/"); code != 200 {
		t.Fatal("bob is not signed in", code)
	}
	if code, _ := visitor(t, s).post(path, "name", "eve", "password", "0123456789"); code != 404 {
		t.Fatal("invitation worked twice:", code)
	}
	key, _ := s.createKey(2, "pc")
	if code, _ := v.post("/members/2/remove"); code != 303 {
		t.Fatal(code)
	}
	if code, _ := bob.get("/"); code != 303 || s.keyUser(key) != nil {
		t.Fatal("a removed member still has access", code)
	}
	// Another site must not be able to act for a signed-in person.
	res, _ := v.do("POST", "/members/invite", nil, "Sec-Fetch-Site", "same-site")
	if res.StatusCode != 403 {
		t.Fatal("cross-site request accepted:", res.StatusCode)
	}
	for range 12 {
		visitor(t, s).post("/login", "name", "boss", "password", "bad")
	}
	if code, _ := visitor(t, s).post("/login", "name", "boss", "password", "0123456789"); code != 429 {
		t.Fatal("guesses are not limited:", code)
	}
}

func TestGitOverHTTP(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss, reader, stranger := user(t, s, "boss", true), user(t, s, "reader", false), user(t, s, "stranger", false)
	repo, f := project(t, s, boss, "app")
	reader.grant(repo, auth.Read)

	out := t.TempDir()
	folder{t, out}.git("clone", "-q", reader.remote("app"), "copy")
	if b, _ := os.ReadFile(filepath.Join(out, "copy", "README.md")); !strings.HasPrefix(string(b), "# hello") {
		t.Fatalf("%q", b)
	}
	f.git("checkout", "-q", "main")
	// Larger than git's 1 MB buffer: sent in chunks.
	big := make([]byte, 3<<20)
	for i := range big {
		big[i] = byte(i * i >> 3)
	}
	os.WriteFile(filepath.Join(f.dir, "big"), big, 0o644)
	f.commit("small", "1")
	for _, p := range []*person{reader, stranger} {
		if o, err := f.try("push", p.remote("app"), "main"); err == nil {
			t.Fatal(p.name, "pushed:", o)
		}
	}
	if o, err := f.try("clone", stranger.remote("app"), "x"); err == nil || !strings.Contains(o, "not found") {
		t.Fatal("stranger:", o)
	}
	if _, err := f.try("ls-remote", s.URL+"/app.git"); err == nil {
		t.Fatal("anonymous read")
	}
	f.git("push", "-q", boss.remote("app"), "main")
	if o, err := f.try("push", boss.remote("app"), "main:refs/pull/2/head"); err == nil {
		t.Fatal("refs/pull is writable", o)
	}

	if _, err := s.DB.Exec("UPDATE repos SET protected = 1"); err != nil {
		t.Fatal(err)
	}
	f.commit("small", "2")
	if o, err := f.try("push", boss.remote("app"), "main"); err == nil || !strings.Contains(o, "is protected") {
		t.Fatal("protection:", o)
	}
	if o, err := f.try("push", boss.remote("app"), ":main"); err == nil {
		t.Fatal("protected branch deleted", o)
	}
	f.git("push", "-q", boss.remote("app"), "main:other")
	if _, err := s.DB.Exec("DELETE FROM tokens WHERE user_id = ?", boss.id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.try("ls-remote", boss.remote("app")); err == nil {
		t.Fatal("a revoked key still works")
	}
}

func TestReview(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss, bob := user(t, s, "boss", true), user(t, s, "bob", false)
	repo, f := project(t, s, boss, "app")
	bob.grant(repo, auth.Write)
	if _, err := s.DB.Exec("UPDATE repos SET protected = 1, require_approval = 1"); err != nil {
		t.Fatal(err)
	}
	pull := func() store.Item {
		it, err := s.DB.Item(repo.ID, 2, "pull")
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	head := pull().Head
	if code, b := boss.get("/app/issues/1"); code != 200 || strings.Contains(b, "<img src=x") || !strings.Contains(b, "<strong>bold</strong>") {
		t.Fatal("issue text is not safe", code)
	}
	if code, _ := bob.post("/app/items/2/comment", "path", "a.txt", "side", "new", "line", "2", "body", "why two?"); code != 303 {
		t.Fatal(code)
	}
	if _, b := boss.get("/app/pulls/2?tab=files"); strings.Count(b, "why two?") != 1 {
		t.Fatal("the comment must sit on its line")
	}
	if _, b := bob.post("/account/preview", "body", "**bold** <script>"); !strings.Contains(b, "<strong>bold</strong>") || strings.Contains(b, "<script>") {
		t.Fatal("preview:", b)
	}
	if code, b := boss.get("/app"); code != 200 || !strings.Contains(b, "edit README.md") || !strings.Contains(b, `<b class="n">1</b>`) {
		t.Fatal("the code page must show last commits and open counts", code)
	}
	if code, _ := bob.post("/app/items/2/comment", "path", "a.txt", "side", "new", "line", "99", "body", "x"); code != 409 {
		t.Fatal("comment outside the changes:", code)
	}
	if code, _ := boss.post("/app/pulls/2/approve", "sha", head); code != 403 {
		t.Fatal("self approval:", code)
	}
	if code, _ := boss.post("/app/pulls/2/merge", "sha", head); code != 409 {
		t.Fatal("merged without approval:", code)
	}
	if code, _ := bob.post("/app/pulls/2/approve", "sha", head); code != 303 {
		t.Fatal(code)
	}
	if _, b := boss.get("/app/pulls/2"); !strings.Contains(b, "approved by") || strings.Contains(b, "outdated") {
		t.Fatal("the page must show the approval and the comment in place")
	}
	// New commits cancel the approval and age the comment.
	f.commit("a.txt", "one\nTWO\n")
	f.git("push", "-q", boss.remote("app"), "side")
	if code, _ := boss.post("/app/pulls/2/merge", "sha", head); code != 409 {
		t.Fatal("merged a commit nobody saw:", code)
	}
	head = pull().Head
	if code, _ := boss.post("/app/pulls/2/merge", "sha", head); code != 409 {
		t.Fatal("an old approval still counts:", code)
	}
	if _, b := boss.get("/app/pulls/2"); !strings.Contains(b, "outdated") || !strings.Contains(b, "why two?") {
		t.Fatal("the comment must stay, marked as outdated")
	}
	if _, b := boss.get("/app/pulls/2?tab=files"); strings.Contains(b, "why two?") || !strings.Contains(b, "TWO") {
		t.Fatal("an outdated comment must not sit on another line")
	}
	bob.post("/app/pulls/2/approve", "sha", head)
	if code, b := boss.post("/app/pulls/2/merge", "sha", head, "squash", "1"); code != 303 {
		t.Fatal(code, b)
	}
	if it := pull(); it.State != "merged" || it.Merged == "" {
		t.Fatal(it)
	}
	f.git("push", "-q", boss.remote("app"), ":side")
	if code, b := boss.get("/app/pulls/2?tab=files"); code != 200 || !strings.Contains(b, "TWO") {
		t.Fatal("the changes are lost after the branch is deleted", code)
	}
	// Merged from a computer, seen on the next push.
	s.DB.Exec("UPDATE repos SET protected = 0")
	f.git("fetch", "-q", boss.remote("app"), "main")
	f.git("checkout", "-qB", "main", "FETCH_HEAD")
	f.git("checkout", "-qb", "local")
	f.commit("b.txt", "b")
	f.git("push", "-q", boss.remote("app"), "local")
	if code, b := bob.post("/app/pulls", "source", "local", "target", "main", "title", "Local"); code != 303 {
		t.Fatal(code, b)
	}
	f.git("push", "-q", boss.remote("app"), "local:main")
	if it, _ := s.DB.Item(repo.ID, 3, ""); it.State != "merged" {
		t.Fatal("a merge done by push must be noticed:", it.State)
	}
	if code, _ := boss.get("/app/pulls/3"); code != 200 {
		t.Fatal(code)
	}
}

func TestReleasesAndSites(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss, v := user(t, s, "boss", true), visitor(t, s)
	repo, f := project(t, s, boss, "My.App")
	if code, _ := boss.post("/My.App/releases", "tag", "v1"); code != 400 {
		t.Fatal("a plain form is not a release", code)
	}
	if res, b := boss.do("POST", "/api/v1/repos/My.App/releases", strings.NewReader(`{"tag":"v1"}`)); res.StatusCode != 200 {
		t.Fatal(b)
	}
	if res, b := boss.do("PUT", "/api/v1/repos/My.App/releases/v1/app.exe", strings.NewReader("binary")); res.StatusCode != 200 {
		t.Fatal(b)
	}
	for _, bad := range []string{"..%2f..%2fx", ".hidden", "a%20b"} {
		if res, _ := boss.do("PUT", "/api/v1/repos/My.App/releases/v1/"+bad, strings.NewReader("x")); res.StatusCode != 400 {
			t.Error("bad file name accepted:", bad, res.StatusCode)
		}
	}
	const file = "/My.App/releases/latest/download/app.exe"
	if code, _ := v.get(file); code != 303 {
		t.Fatal("private release is public:", code)
	}
	s.DB.Exec("UPDATE repos SET releases_public = 1")
	if res, b := v.do("GET", file, nil); res.StatusCode != 200 || b != "binary" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal(res.StatusCode, b)
	}
	if code, b := v.get("/My.App/releases"); code != 200 || strings.Contains(b, "/My.App/issues") || !strings.Contains(b, auth.Hash("binary")) {
		t.Fatal("public release page:", code)
	}
	for _, p := range []string{"/My.App", "/My.App/tree/main", "/My.App/raw/main/README.md", "/My.App/issues", "/My.App/commits/main"} {
		if code, _ := v.get(p); code != 303 {
			t.Error("public releases opened", p, code)
		}
	}

	boss.post("/new", "name", "empty")
	for _, p := range []string{"/empty", "/empty/settings", "/empty/commits/main", "/empty/branches", "/empty/pulls/new"} {
		if code, _ := boss.get(p); code != 200 && code != 404 {
			t.Error("empty repository:", p, code)
		}
	}
	if code, b := boss.post("/empty/settings", "name", "still-empty", "branch", "main"); code != 303 {
		t.Error("an empty repository cannot be renamed:", code, b)
	}

	host := "my-app.pages.test"
	f.git("checkout", "-q", "--orphan", "pages")
	f.commit("index.html", "<h1>site</h1>")
	f.commit("about.html", "about")
	os.MkdirAll(filepath.Join(f.dir, "docs"), 0o755)
	f.commit("docs/index.html", "docs")
	f.git("push", "-q", boss.remote("My.App"), "pages")
	if res, _ := v.do("GET", "/", nil, "Host", host); res.StatusCode != 404 {
		t.Fatal("site is on before being allowed")
	}
	if code, b := boss.post("/My.App/settings/pages", "on", "1", "host", "my-app"); code != 303 {
		t.Fatal(code, b)
	}
	for path, want := range map[string]string{"/": "<h1>site</h1>", "/about": "about", "/docs/": "docs"} {
		if res, b := v.do("GET", path, nil, "Host", host); res.StatusCode != 200 || b != want {
			t.Error(path, res.StatusCode, b)
		}
	}
	for _, p := range []string{"/login", "/My.App", "/..%2f..%2fdepozo.db", "/../../secret.key", "/%2e%2e/secret.key"} {
		if res, _ := boss.do("GET", p, nil, "Host", host); res.StatusCode == 200 {
			t.Error("the site host serves", p)
		}
	}
	f.git("checkout", "-q", "pages")
	f.commit("index.html", "v2")
	f.git("push", "-q", boss.remote("My.App"), "pages")
	if _, b := v.do("GET", "/", nil, "Host", host); b != "v2" {
		t.Error("the site did not follow the push:", b)
	}
	boss.post("/My.App/settings/pages", "host", "my-app")
	if res, _ := v.do("GET", "/", nil, "Host", host); res.StatusCode != 404 {
		t.Error("the site is still on")
	}
	if code, _ := boss.post("/My.App/settings/delete", "confirm", "my.app"); code != 400 {
		t.Error("deleted without the exact name:", code)
	}
	if code, _ := boss.post("/My.App/settings/delete", "confirm", "My.App"); code != 303 {
		t.Error(code)
	}
	if _, err := os.Stat(string(s.git(repo.ID))); !os.IsNotExist(err) {
		t.Error("files are still there")
	}
}

func TestBackup(t *testing.T) {
	t.Parallel()
	s := start(t, t.TempDir())
	boss := user(t, s, "boss", true)
	repo, _ := project(t, s, boss, "app")
	s.DB.Exec("INSERT INTO secrets VALUES (?, 'KEY', ?)", repo.ID, s.box.Seal("value"))
	res, file := boss.do("GET", "/api/v1/backup", nil)
	if res.StatusCode != 200 {
		t.Fatal(file)
	}
	dir := t.TempDir()
	if err := backup.Restore(strings.NewReader(file[:len(file)/2]), filepath.Join(dir, "cut")); err == nil {
		t.Fatal("half a backup was accepted")
	}
	if err := backup.Restore(strings.NewReader(file), dir+"/new"); err != nil {
		t.Fatal(err)
	}
	if err := backup.Restore(strings.NewReader(file), dir+"/new"); err == nil {
		t.Fatal("restored over existing data")
	}
	s2 := start(t, dir+"/new")
	if s2.SetupURL() != "" {
		t.Fatal("the restored server asks for a new owner")
	}
	refs := func(s *Server) string {
		out, err := s.git(repo.ID).Command(context.Background(), "for-each-ref").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if a, b := refs(s), refs(s2); a != b || strings.Count(a, "\n") != 4 {
		t.Fatalf("refs differ:\n%s\n%s", a, b)
	}
	var sealed []byte
	s2.DB.QueryRow("SELECT value FROM secrets").Scan(&sealed)
	if v, err := s2.box.Open(sealed); v != "value" {
		t.Fatal("secret lost", err)
	}
	boss.s = s2
	if code, b := boss.get("/api/v1/repos/app/items/2"); code != 200 || !strings.Contains(b, "Side") {
		t.Fatal("the old key or the pull request is lost", code)
	}
}

func TestFrenchIsComplete(t *testing.T) {
	t.Parallel()
	patterns := map[string]*regexp.Regexp{".html": regexp.MustCompile(`\bt "([^"]+)"`), ".go": regexp.MustCompile(`(?:fail\(\d+, |Msg: |Blocks, |title = |s\.ok\(c, "\w+\.html", |\.tab\(c, e, "\w+", |tr\(\S+, |[nN]otify\(|pick\(|warn = )"([^"]+)"`)}
	files, _ := filepath.Glob("web/*.html")
	more, _ := filepath.Glob("*.go")
	engine, _ := filepath.Glob("../ci/*.go")
	more = append(more, engine...)
	n := 0
	for _, f := range append(files, more...) {
		b, _ := os.ReadFile(f)
		for _, m := range patterns[filepath.Ext(f)].FindAllStringSubmatch(string(b), -1) {
			n++
			if _, ok := french[m[1]]; !ok {
				t.Errorf("%s: no French for %q", f, m[1])
			}
			if strings.Count(m[1], "%") != strings.Count(french[m[1]], "%") {
				t.Errorf("%s: placeholders differ for %q", f, m[1])
			}
		}
	}
	if n < 150 {
		t.Fatal("only", n, "sentences found")
	}
	s := start(t, t.TempDir())
	if _, b := visitor(t, s).do("GET", "/login", nil, "Accept-Language", "fr-FR,fr;q=0.9"); !strings.Contains(b, "Se connecter") {
		t.Fatal(fmt.Sprint("login page is not in French: ", b))
	}
}

func TestSplitLog(t *testing.T) {
	log := "▶ tests (alpine)\nok\n▶ build\nboom\n\n✗ build: exit code 1\n"
	got := splitLog(log, store.Run{State: "failed"})
	if len(got) != 2 || got[0].Name != "tests (alpine)" || got[0].Failed || !got[1].Failed || !strings.Contains(got[1].Text, "boom") {
		t.Fatalf("%+v", got)
	}
	if splitLog(log, store.Run{State: "running"}) != nil {
		t.Fatal("a running log is shown as it comes")
	}
}
