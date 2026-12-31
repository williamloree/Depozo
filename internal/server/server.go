// Package server is the web site, the JSON API, Git over HTTPS and the published sites.
package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/netguard"
	"github.com/williamloree/depozo/internal/store"
)

type Config struct {
	Data        string
	URL         string // public address, without a trailing slash
	PagesDomain string // empty turns sites off
	AppsURL     string // like https://apps.example.com; empty turns environments off
	Releases    string // where new versions are announced
	TLS         bool
	Addr        string
	Version     string
}

type Server struct {
	Config
	DB      *store.DB
	CI      *ci.Runner
	Deploys *ci.Deployer
	Apps    *url.URL   // nil when environments are off
	track   sync.Mutex // one look at the branches at a time
	box     *auth.Box
	base    *url.URL
	setup   string      // one-time key
	owned   atomic.Bool // the owner exists, the key is dead
	gate    sync.RWMutex
	locks   sync.Map   // repo id -> *sync.Mutex
	swap    sync.Mutex // site folders
	tries   limiter
	seen    treeCache
	news    atomic.Pointer[Release]
	busy    atomic.Bool // an update is being prepared
	sending sync.Mutex  // one backup of Depozo at a time
	routes  []route
	root    http.Handler
}

func New(conf Config) (*Server, error) {
	conf.URL = strings.TrimRight(conf.URL, "/")
	base, err := url.Parse(conf.URL)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") || base.Path != "" {
		return nil, errors.New("DEPOZO_URL must look like https://code.example.com")
	}
	if conf.TLS && base.Scheme != "https" {
		return nil, errors.New("DEPOZO_TLS=auto needs an https:// DEPOZO_URL")
	}
	conf.PagesDomain = strings.ToLower(strings.Trim(conf.PagesDomain, "."))
	if conf.PagesDomain != "" && (conf.PagesDomain == base.Hostname() || strings.HasSuffix(base.Hostname(), "."+conf.PagesDomain)) {
		return nil, errors.New("DEPOZO_PAGES_DOMAIN must not contain the address of Depozo itself, use pages." + base.Hostname())
	}
	var apps *url.URL
	if conf.AppsURL != "" {
		apps, err = url.Parse(strings.TrimRight(conf.AppsURL, "/"))
		if err != nil || !(domainRe.MatchString(apps.Hostname()) || under(apps.Hostname(), "localhost")) || (apps.Scheme != "https" && apps.Scheme != "http") || apps.Path != "" || (apps.Scheme == "https" && apps.Port() != "") {
			return nil, errors.New("DEPOZO_APPS must look like https://apps.example.com, or http://apps.localhost:8000 on your own computer")
		}
		if under(base.Hostname(), apps.Hostname()) || apps.Hostname() == conf.PagesDomain {
			return nil, errors.New("DEPOZO_APPS needs its own domain, like https://apps." + base.Hostname())
		}
		if conf.TLS {
			return nil, errors.New("with DEPOZO_APPS, Traefik handles HTTPS for Depozo too: remove DEPOZO_TLS and publish no port 80 or 443")
		}
	}
	if conf.Data, err = filepath.Abs(conf.Data); err != nil {
		return nil, err
	}
	for _, d := range []string{"repos", "releases", "pages", "logs", "dumps"} {
		if err := os.MkdirAll(filepath.Join(conf.Data, d), 0o755); err != nil {
			return nil, err
		}
	}
	stale, _ := filepath.Glob(filepath.Join(conf.Data, "pages", "new-*"))
	halves, _ := filepath.Glob(filepath.Join(conf.Data, "backup-*.tmp"))
	for _, d := range append(stale, halves...) { // a crash leaves these behind
		os.RemoveAll(d)
	}
	if err := gitx.InstallHooks(filepath.Join(conf.Data, "hooks")); err != nil {
		return nil, err
	}
	s := &Server{Config: conf, base: base, Apps: apps}
	if s.DB, err = store.Open(filepath.Join(conf.Data, "depozo.db")); err != nil {
		return nil, err
	}
	if s.box, err = auth.OpenBox(filepath.Join(conf.Data, "secret.key")); err != nil {
		s.DB.Close()
		return nil, err
	}
	var users int
	if err := s.DB.QueryRow("SELECT COUNT(*) FROM users").Scan(&users); err != nil {
		return nil, err
	}
	s.setup = auth.NewKey("")
	s.owned.Store(users > 0)
	key, err := os.ReadFile(filepath.Join(conf.Data, "secret.key"))
	if err != nil {
		return nil, err
	}
	s.CI = &ci.Runner{
		DB: s.DB, Docker: ci.NewDocker(), Box: s.box, LogDir: filepath.Join(conf.Data, "logs"), URL: conf.URL,
		Label: auth.Hash("label" + string(key))[:12], Git: s.git, Publish: s.publish, Hook: netguard.Client(),
	}
	_, port, _ := net.SplitHostPort(conf.Addr)
	s.Deploys = &ci.Deployer{
		DB: s.DB, Docker: s.CI.Docker, Box: s.box, LogDir: s.CI.LogDir, SaveDir: filepath.Join(conf.Data, "dumps"), Label: s.CI.Label, Git: s.git,
		Apps: apps, Host: base.Hostname(), Port: port, Token: auth.Hash("proxy" + string(key)), Sites: s.siteHosts, Notify: s.notify,
	}
	s.CI.Passed = func(run store.Run) {
		if repo, err := s.DB.RepoByID(run.RepoID); err == nil {
			s.follow(context.Background(), repo)
		}
	}
	s.build()
	s.loadNews()
	return s, nil
}

// SetupURL is printed at start until the owner account exists.
func (s *Server) SetupURL() string {
	if s.owned.Load() {
		return ""
	}
	return s.URL + "/setup?key=" + s.setup
}

func (s *Server) git(id int64) gitx.Repo {
	return gitx.Repo(filepath.Join(s.Data, "repos", fmt.Sprint(id)+".git"))
}

// writing holds one repository, and keeps backups away meanwhile.
func (s *Server) writing(id int64) (done func()) {
	s.gate.RLock()
	m, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return func() { mu.Unlock(); s.gate.RUnlock() }
}

// need is the right a route asks for.
type need int

const (
	public need = iota
	member
	owner
	read
	write
	admin
	releasesOpen // readers, or anyone when the repository publishes its releases
)

type route struct {
	pattern string
	need    need
	big     bool // the handler limits the body itself
	do      func(*Ctx) error
}

func (rt route) api() bool { return strings.Contains(rt.pattern, " /api/") }

// Ctx is one request with its verified user, repository and rights.
type Ctx struct {
	W    http.ResponseWriter
	R    *http.Request
	U    *store.User
	Repo store.Repo
	Lv   auth.Level
	Lang string
	API  bool
}

func (c *Ctx) Context() context.Context { return c.R.Context() }
func (c *Ctx) Form(k string) string     { return strings.TrimSpace(c.R.FormValue(k)) }
func (c *Ctx) CanWrite() bool           { return c.Lv >= auth.Write }
func (c *Ctx) CanAdmin() bool           { return c.Lv >= auth.Admin }

func (c *Ctx) Int(k string) int64 {
	n, _ := strconv.ParseInt(c.R.PathValue(k), 10, 64)
	return n
}

// Theme is dark unless this browser asked for the light one.
func (c *Ctx) Theme() string {
	if k, err := c.R.Cookie("theme"); err == nil && k.Value == "light" {
		return "light"
	}
	return "dark"
}

func (c *Ctx) Go(path string) error {
	if c.API {
		return c.JSON(map[string]bool{"ok": true})
	}
	http.Redirect(c.W, c.R, path, http.StatusSeeOther)
	return nil
}

func (c *Ctx) JSON(v any) error {
	c.W.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(c.W).Encode(v)
}

// Err is shown to the user, translated on the web.
type Err struct {
	Code int
	Msg  string
	Args []any
}

func (e *Err) Error() string { return fmt.Sprintf(e.Msg, e.Args...) }

func fail(code int, msg string, args ...any) error { return &Err{code, msg, args} }

var errNotFound = fail(404, "Not found")

func (s *Server) wrap(rt route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := &Ctx{W: w, R: r, Lang: lang(r), API: rt.api()}
		if !rt.big {
			r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		}
		if c.API {
			if key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
				c.U = s.keyUser(key)
			}
		} else {
			c.U = s.sessionUser(r)
		}
		if err := s.allow(c, rt.need); err != nil {
			if c.U == nil && !c.API && r.Method == "GET" {
				c.Go("/login?next=" + url.QueryEscape(r.URL.RequestURI()))
				return
			}
			s.fail(c, err)
			return
		}
		if err := rt.do(c); err != nil {
			s.fail(c, err)
		}
	}
}

// codeOnly matches the pages that a project without a repository does not have.
var codeOnly = regexp.MustCompile(`/\{repo\}/(tree|blob|raw|commits?|branches|pulls|ci|runs|releases|file|settings/(pages|previews|webhook|secrets))\b`)

// allow is the single gate in front of every web and API route.
func (s *Server) allow(c *Ctx, n need) error {
	found := true
	if name := c.R.PathValue("repo"); name != "" {
		var err error
		if c.Repo, err = s.DB.Repo(name); err == nil {
			c.Lv = auth.LevelOf(s.DB, c.Repo, c.U)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		found = c.Lv >= auth.Read
	}
	if n == public || (n == releasesOpen && c.Repo.ID != 0 && c.Repo.ReleasesPublic) {
		return nil
	}
	if !found {
		c.Repo = store.Repo{} // the error page must not reveal that it exists
	}
	if c.U == nil {
		return fail(401, "Sign in first")
	}
	if !found {
		return errNotFound
	}
	ok := true
	switch n {
	case owner:
		ok = c.U.IsOwner
	case write:
		ok = c.Lv >= auth.Write
	case admin:
		ok = c.Lv >= auth.Admin
	}
	if !ok {
		return fail(403, "You do not have the right to do this")
	}
	if c.Repo.ID != 0 && !c.Repo.Code && codeOnly.MatchString(c.R.Pattern) {
		return errNotFound
	}
	return nil
}

func (s *Server) fail(c *Ctx, err error) {
	var e *Err
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &e):
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, gitx.ErrNotFound), errors.Is(err, os.ErrNotExist):
		e = errNotFound.(*Err)
	case errors.Is(err, gitx.ErrMoved):
		e = &Err{Code: 409, Msg: "The branch has changed, reload and try again"}
	case errors.As(err, &tooBig):
		e = &Err{Code: 413, Msg: "This is too big"}
	case c.Context().Err() != nil:
		return
	default:
		slog.Error("request", "path", c.R.URL.Path, "err", err)
		e = &Err{Code: 500, Msg: "Something went wrong, see the server log"}
	}
	if c.API {
		c.W.Header().Set("Content-Type", "application/json")
		c.W.WriteHeader(e.Code)
		json.NewEncoder(c.W).Encode(map[string]string{"error": e.Error()})
		return
	}
	s.render(c, e.Code, "error.html", "Error", map[string]any{"Message": tr(c.Lang, e.Msg, e.Args...), "Code": e.Code})
}

func (s *Server) render(c *Ctx, code int, tmpl, title string, data map[string]any) error {
	if data == nil {
		data = map[string]any{}
	}
	data["C"], data["S"], data["Title"] = c, s, title
	if _, ok := data["Doc"]; !ok {
		data["Doc"] = ""
	}
	if _, ok := data["Tab"]; !ok {
		data["Tab"] = ""
	}
	var b bytes.Buffer
	if err := templates[c.Lang].ExecuteTemplate(&b, tmpl, data); err != nil {
		slog.Error("template", "name", tmpl, "err", err)
		http.Error(c.W, "template error", 500)
		return nil
	}
	c.W.Header().Set("Content-Type", "text/html; charset=utf-8")
	c.W.Header().Set("Cache-Control", "no-store")
	c.W.Header().Set("Vary", "Accept-Language")
	c.W.WriteHeader(code)
	b.WriteTo(c.W)
	return nil
}

func (s *Server) ok(c *Ctx, tmpl, title string, data map[string]any) error {
	return s.render(c, 200, tmpl, title, data)
}

const csp = "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' https: data:; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

func (s *Server) build() {
	s.routes = slices.Concat(s.webRoutes(), s.repoRoutes(), s.envRoutes(), s.serverRoutes(), s.homeRoutes(), s.apiRoutes())
	system, repos := http.NewServeMux(), http.NewServeMux()
	for _, rt := range s.routes {
		if strings.Contains(rt.pattern, " /{repo}") {
			repos.HandleFunc(rt.pattern, s.wrap(rt))
		} else {
			system.HandleFunc(rt.pattern, s.wrap(rt))
		}
	}
	system.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	system.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("User-agent: *\nDisallow: /\n"))
	})
	system.HandleFunc("GET /api/proxy", s.proxyConfig)
	system.Handle("GET /static/{file}", static())
	repos.HandleFunc("GET /{repo}/info/refs", s.gitRefs)
	repos.HandleFunc("POST /{repo}/git-upload-pack", s.gitFetch)
	repos.HandleFunc("POST /{repo}/git-receive-pack", s.gitPush)
	repos.HandleFunc("/", s.wrap(route{pattern: " /", need: member, do: func(*Ctx) error { return errNotFound }}))

	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if s.base.Scheme == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if _, pattern := system.Handler(r); pattern != "" {
			system.ServeHTTP(w, r)
		} else {
			repos.ServeHTTP(w, r)
		}
	})
	// Published sites live on sibling hosts, so SameSite cookies alone would not stop them.
	guarded := http.NewCrossOriginProtection().Handler(app)
	s.root = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if label, ok := s.siteLabel(r.Host); ok {
			s.serveSite(w, r, label)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.root.ServeHTTP(w, r) }

// clientIP trusts only the last proxy, which appends the address it really saw.
func (s *Server) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if f := r.Header.Values("X-Forwarded-For"); !s.TLS && len(f) > 0 {
		parts := strings.Split(f[len(f)-1], ",")
		host = strings.TrimSpace(parts[len(parts)-1])
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	if ip = ip.Unmap(); ip.Is6() {
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.String()
}

// limiter counts failed sign-ins per key over a quarter of an hour.
type limiter struct {
	mu    sync.Mutex
	since time.Time
	n     map[string]int
}

func (l *limiter) add(key string, by int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.since) > 15*time.Minute {
		l.since, l.n = time.Now(), map[string]int{}
	}
	if by > 0 {
		l.n[key] += by
	}
	return l.n[key]
}
