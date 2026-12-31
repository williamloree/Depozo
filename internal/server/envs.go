package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/store"
)

func (s *Server) envRoutes() []route {
	return []route{
		{"GET /{repo}/env/new", admin, false, s.newEnvPage},
		{"POST /{repo}/env", admin, false, s.newEnv},
		{"GET /{repo}/env/{env}", read, false, s.withEnv(s.envPage)},
		{"GET /{repo}/env/{env}/load", read, false, s.withEnv(s.envLoad)},
		{"GET /{repo}/env/{env}/logs", write, false, s.withEnv(s.envLogs)},
		{"POST /{repo}/env/{env}/deploy", write, false, s.withEnv(s.deployNow)},
		{"POST /{repo}/env/{env}/power", write, false, s.withEnv(s.power)},
		{"GET /{repo}/env/{env}/deploys/{id}", read, false, s.withEnv(s.deployPage)},
		{"GET /{repo}/env/{env}/deploys/{id}/log", read, false, s.withEnv(s.deployLog)},
		{"POST /{repo}/env/{env}/deploys/{id}/cancel", write, false, s.withEnv(s.cancelDeploy)},
		{"POST /{repo}/env/{env}/deploys/{id}/restore", write, false, s.withEnv(s.rollback)},
		{"GET /{repo}/env/{env}/deploys", read, false, s.withEnv(s.deploysTab)},
		{"GET /{repo}/env/{env}/containers", read, false, s.withEnv(s.containersTab)},
		{"POST /{repo}/env/{env}/containers/{id}/restart", write, false, s.withEnv(s.restartOne)},
		{"GET /{repo}/env/{env}/metrics", read, false, s.withEnv(s.metricsTab)},
		{"GET /{repo}/env/{env}/vars", admin, false, s.withEnv(s.varsTab)},
		{"POST /{repo}/env/{env}/vars", admin, false, s.withEnv(s.saveVars)},
		{"GET /{repo}/env/{env}/domains", admin, false, s.withEnv(s.domainsTab)},
		{"POST /{repo}/env/{env}/domains", admin, false, s.withEnv(s.addDomain)},
		{"POST /{repo}/env/{env}/domains/{id}", admin, false, s.withEnv(s.changeDomain)},
		{"GET /{repo}/env/{env}/tasks", admin, false, s.withEnv(s.tasksTab)},
		{"POST /{repo}/env/{env}/tasks", admin, false, s.withEnv(s.saveTask)},
		{"POST /{repo}/env/{env}/tasks/{id}", admin, false, s.withEnv(s.changeTask)},
		{"GET /{repo}/env/{env}/runs/{id}", admin, false, s.withEnv(s.taskPage)},
		{"GET /{repo}/env/{env}/runs/{id}/log", admin, false, s.withEnv(s.taskLog)},
		{"GET /{repo}/env/{env}/backups", admin, false, s.withEnv(s.savesTab)},
		{"POST /{repo}/env/{env}/backups", admin, false, s.withEnv(s.saveNow)},
		{"POST /{repo}/env/{env}/backups/plan", admin, false, s.withEnv(s.savePlan)},
		{"GET /{repo}/env/{env}/backups/{file}", admin, false, s.withEnv(s.getSave)},
		{"POST /{repo}/env/{env}/backups/{file}/restore", admin, false, s.withEnv(s.restoreSave)},
		{"GET /{repo}/env/{env}/settings", admin, false, s.withEnv(s.envSettings)},
		{"POST /{repo}/env/{env}/settings", admin, false, s.withEnv(s.saveEnv)},
		{"POST /{repo}/env/{env}/delete", admin, false, s.withEnv(s.deleteEnv)},
		{"POST /{repo}/settings/previews", admin, false, s.savePreviews},
	}
}

func (s *Server) withEnv(do func(*Ctx, store.Env) error) func(*Ctx) error {
	return func(c *Ctx) error {
		e, err := store.ScanEnv(s.DB.QueryRow(store.EnvQuery+"WHERE e.repo_id = ? AND e.name = ?", c.Repo.ID, c.R.PathValue("env")))
		if err != nil {
			return err
		}
		return do(c, e)
	}
}

func envPath(r store.Repo, e store.Env) string { return "/" + r.Name + "/env/" + e.Name }

// proxyConfig is read by Traefik only.
func (s *Server) proxyConfig(w http.ResponseWriter, r *http.Request) {
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if s.Apps == nil || subtle.ConstantTimeCompare([]byte(key), []byte(s.Deploys.Token)) != 1 {
		http.NotFound(w, r)
		return
	}
	conf, err := s.Deploys.ProxyConfig()
	if err != nil {
		slog.Error("proxy", "err", err)
		http.Error(w, "error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(conf)
}

// EnvView is an environment with what happens in it.
type EnvView struct {
	store.Env
	State string // online, down, stopped, deploying, failed or waiting
	URL   string
	Live  *store.Deploy
	Last  *store.Deploy
	Parts []ci.Part
}

// Envs is called by the menu of every repository page, so it never asks Docker.
func (s *Server) Envs(repo int64) ([]EnvView, error) {
	envs, err := s.DB.Envs(repo)
	if err != nil || len(envs) == 0 {
		return nil, err
	}
	ds, err := store.List(s.DB, store.ScanDeploy, store.DeployQuery+"JOIN envs e ON e.id = d.env_id WHERE e.repo_id = ? AND (d.live = 1 OR d.id = (SELECT MAX(id) FROM deploys WHERE env_id = e.id))", repo)
	if err != nil {
		return nil, err
	}
	out := make([]EnvView, len(envs))
	for i, e := range envs {
		v := EnvView{Env: e, URL: s.Deploys.Address(e), State: "waiting"}
		for _, d := range ds {
			if d.EnvID != e.ID {
				continue
			}
			if d.Live {
				v.Live = &d
			}
			if v.Last == nil || d.ID > v.Last.ID {
				v.Last = &d
			}
		}
		switch {
		case v.Last != nil && !v.Last.Done():
			v.State = "deploying"
		case e.Stopped:
			v.State = "stopped"
		case v.Live != nil:
			v.State = "online"
		case v.Last != nil:
			v.State = "failed"
		}
		out[i] = v
	}
	return out, nil
}

// Preview is the environment of a pull request, or nil.
func (s *Server) Preview(repo, pull int64) (*EnvView, error) {
	envs, err := s.Envs(repo)
	for _, e := range envs {
		if e.Pull == pull {
			return &e, err
		}
	}
	return nil, err
}

// watch adds what Docker sees now.
func (s *Server) watch(ctx context.Context, lists ...[]EnvView) string {
	if s.Apps == nil || !slices.ContainsFunc(slices.Concat(lists...), func(v EnvView) bool { return v.Live != nil }) {
		return ""
	}
	parts, err := s.Deploys.Status(ctx, 0)
	if err != nil {
		return "Docker does not answer: the states below may be old."
	}
	for _, envs := range lists {
		for i := range envs {
			v := &envs[i]
			v.Parts = parts[v.ID]
			if v.State == "online" && !ci.Up(v.Parts) {
				v.State = "down"
			}
		}
	}
	return ""
}

func (s *Server) overview(c *Ctx) error {
	ctx, git := c.Context(), s.git(c.Repo.ID)
	envs, err := s.Envs(c.Repo.ID)
	if err != nil {
		return err
	}
	data := map[string]any{"Tab": "overview", "Doc": "environments", "Envs": envs, "Warn": s.watch(ctx, envs), "Release": s.latestRelease(c.Repo.ID)}
	if !c.Repo.Code {
		return s.ok(c, "overview.html", c.Repo.Name, data)
	}
	if tip, err := git.Branch(ctx, c.Repo.Branch); err == nil {
		log, err := git.Log(ctx, tip, 0, 6)
		if err != nil {
			return err
		}
		data["Commits"], data["Runs"] = log, s.runStates(c.Repo.ID)
	} else if len(envs) == 0 {
		return s.ok(c, "empty.html", c.Repo.Name, data)
	}
	return s.ok(c, "overview.html", c.Repo.Name, data)
}

// follow deploys the commits that no environment has tried yet, once their CI is green, and keeps previews in step.
func (s *Server) follow(ctx context.Context, repo store.Repo) {
	repo, err := s.DB.RepoByID(repo.ID) // its settings may have changed since the caller read them
	if err != nil || s.Apps == nil || !repo.CI || !repo.Code {
		return
	}
	ctx = context.WithoutCancel(ctx)
	s.track.Lock()
	defer s.track.Unlock()
	if err := s.followErr(ctx, repo); err != nil {
		slog.Error("environments", "repo", repo.Name, "err", err)
	}
}

func (s *Server) followErr(ctx context.Context, repo store.Repo) error {
	if err := s.previews(ctx, repo); err != nil {
		return err
	}
	envs, err := s.DB.Envs(repo.ID)
	if err != nil {
		return err
	}
	tips, err := s.git(repo.ID).BranchMap(ctx)
	if err != nil {
		return err
	}
	for _, e := range envs {
		sha := tips[e.Branch]
		if e.Stopped || !e.FromCode() || sha == "" {
			continue
		}
		if r := s.runOf(repo.ID, sha); r != nil && r.State != "passed" {
			continue
		}
		var tried int
		if err := s.DB.QueryRow("SELECT COUNT(*) FROM deploys WHERE env_id = ? AND sha = ?", e.ID, sha).Scan(&tried); err != nil {
			return err
		}
		if tried > 0 {
			continue
		}
		if _, err := s.queueDeploy(ctx, e, sha, ""); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) queueDeploy(ctx context.Context, e store.Env, sha, author string) (int64, error) {
	d := store.Deploy{EnvID: e.ID, SHA: sha, Author: author, Title: e.Source}
	if sha != "" {
		log, err := s.git(e.RepoID).Log(ctx, sha, 0, 1)
		if err != nil {
			return 0, err
		}
		d.Title = log[0].Subject
		if author == "" {
			d.Author = log[0].Author
		}
	}
	return s.Deploys.Queue(d)
}

// previews gives each open pull request its environment, and removes the others.
func (s *Server) previews(ctx context.Context, repo store.Repo) error {
	envs, err := s.DB.Envs(repo.ID)
	if err != nil {
		return err
	}
	open := map[int64]store.Item{}
	if repo.Previews {
		pulls, err := s.DB.OpenPulls(repo.ID, "")
		if err != nil {
			return err
		}
		for _, p := range pulls {
			open[p.Number] = p
		}
	}
	have := map[int64]bool{}
	for _, e := range envs {
		if e.Pull == 0 {
			continue
		}
		if _, ok := open[e.Pull]; ok {
			have[e.Pull] = true
			continue
		}
		go func() { // slow, and the merge is already done
			if err := s.Deploys.Delete(ctx, e, time.Hour); err != nil {
				slog.Error("preview", "env", e.Name, "err", err)
			}
		}()
	}
	for n, p := range open {
		i := slices.IndexFunc(envs, func(e store.Env) bool { return e.Pull == 0 && e.FromCode() && e.Branch == p.Target })
		if have[n] || i < 0 {
			continue
		}
		e := envs[i]
		dbs, err := s.Deploys.Databases(e.ID)
		if err != nil {
			return err
		}
		// Its own databases and variables: a preview must never touch the data of the real one.
		e.Name, e.Pull, e.Branch, e.SaveHour, e.Replicas, e.Vars = fmt.Sprintf("pr-%d", n), n, p.Source, -1, 1, nil
		if err := s.DB.QueryRow("SELECT preview_vars FROM repos WHERE id = ?", repo.ID).Scan(&e.Vars); err != nil {
			return err
		}
		if _, err := s.insertEnv(repo, e, dbs); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) insertEnv(repo store.Repo, e store.Env, dbs []string) (store.Env, error) {
	e.RepoID = repo.ID
	base := e.Name + "-" + repo.Name
	if e.Name == "prod" {
		base = repo.Name
	}
	if base = hostFor(base); base == "" {
		base = hostFor(e.Name)
	}
	for n := 1; ; n++ {
		e.Host = base
		if n > 1 {
			e.Host = fmt.Sprintf("%s-%d", base, n)
		}
		var taken int
		if err := s.DB.QueryRow("SELECT COUNT(*) FROM envs WHERE host = ?", e.Host).Scan(&taken); err != nil {
			return e, err
		}
		if taken == 0 {
			break
		}
	}
	res, err := s.DB.Exec("INSERT INTO envs(repo_id, name, pull, kind, branch, source, service, port, host, compose, save_hour, replicas, memory, folders, vars, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		repo.ID, e.Name, e.Pull, e.Kind, e.Branch, e.Source, e.Service, e.Port, e.Host, e.Compose, e.SaveHour, e.Replicas, e.Memory, e.Folders, e.Vars, store.Now())
	if store.IsUnique(err) {
		return e, fail(409, "This environment name is already taken")
	} else if err != nil {
		return e, err
	}
	e.ID, _ = res.LastInsertId()
	for _, k := range dbs {
		if err := s.Deploys.AddDatabase(e.ID, k); err != nil {
			return e, err
		}
	}
	return e, nil
}

// Ready is a well-known program that starts from its image.
type Ready struct {
	Key, Name, About, Image string
	Port                    int
	Databases               []string
	Folders, Vars           string // {secret} is filled in once, {url} at each deployment
}

// Each entry was started once before it was added here.
var readyList = []Ready{
	{"umami", "Umami", "Visitor statistics", "ghcr.io/umami-software/umami:postgresql-latest", 3000, []string{"postgres"}, "", "APP_SECRET={secret}"},
	{"kaneo", "Kaneo", "Project boards", "ghcr.io/usekaneo/kaneo:latest", 5173, []string{"postgres"}, "", "KANEO_CLIENT_URL={url}\nAUTH_SECRET={secret}"},
	{"uptime-kuma", "Uptime Kuma", "Watches your sites", "louislam/uptime-kuma:2", 3001, nil, "/app/data", ""},
	{"n8n", "n8n", "Automations", "docker.n8n.io/n8nio/n8n:latest", 5678, nil, "/home/node/.n8n", "N8N_EDITOR_BASE_URL={url}\nWEBHOOK_URL={url}\nN8N_ENCRYPTION_KEY={secret}"},
}

func (s *Server) canRun(c *Ctx) error {
	if s.Apps == nil {
		return fail(400, "Environments are off: set DEPOZO_APPS on the server")
	}
	if !c.Repo.CI {
		return fail(400, "Programs are off for this repository: the server owner can turn them on in its settings")
	}
	return nil
}

func (s *Server) newEnvPage(c *Ctx) error {
	envs, err := s.DB.Envs(c.Repo.ID)
	if err != nil {
		return err
	}
	git := s.git(c.Repo.ID)
	branches, err := s.branches(c)
	if err != nil {
		return err
	}
	e := store.Env{Name: "prod", Kind: "build", Branch: c.Repo.Branch, Source: "Dockerfile", Replicas: 1, Memory: 512}
	if slices.ContainsFunc(envs, func(e store.Env) bool { return e.Name == "prod" }) {
		e.Name = "dev"
		if i := slices.IndexFunc(branches, func(r gitx.Ref) bool { return r.Name == "dev" || r.Name == "develop" }); i >= 0 {
			e.Branch = branches[i].Name
		}
		if slices.ContainsFunc(envs, func(e store.Env) bool { return e.Name == "dev" }) {
			e.Name = ""
		}
	}
	if !c.Repo.Code {
		e.Kind, e.Branch, e.Source = "image", "", ""
	} else if _, _, err := git.Blob(c.Context(), e.Branch, "Dockerfile", 1); err != nil { // a compose file is most likely what it wants
		for _, f := range []string{"compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml"} {
			if _, _, err := git.Blob(c.Context(), e.Branch, f, 1); err == nil {
				e.Kind, e.Source = "compose", f
				break
			}
		}
	}
	data := map[string]any{"Tab": "new-env", "Doc": "environments", "Env": e, "Vars": "", "Branches": branches, "Databases": []string(nil)}
	return s.ok(c, "env_new.html", "New environment", data)
}

var envRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,28}[a-z0-9])?$`)
var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])$`)
var imageRe = regexp.MustCompile(`^[a-z0-9][a-zA-Z0-9._/:@-]{0,254}$`)

// readEnv checks what the form says, over the environment as it was.
func (s *Server) readEnv(c *Ctx, e store.Env) (store.Env, error) {
	e.Kind, e.Branch, e.Source, e.Service = c.Form("kind"), c.Form("branch"), c.Form("source"), c.Form("service")
	num := func(k string, low, high, def int) (int, error) {
		if c.Form(k) == "" {
			return def, nil
		}
		n, err := strconv.Atoi(c.Form(k))
		if err != nil || n < low || n > high {
			return 0, fail(400, "Give a number between %d and %d", low, high)
		}
		return n, nil
	}
	var err error
	if e.Port, err = num("port", 1, 65535, 0); err != nil {
		return e, err
	}
	if e.Replicas, err = num("replicas", 1, 10, 1); err != nil {
		return e, err
	}
	if e.Memory, err = num("memory", 32, 65536, 512); err != nil {
		return e, err
	}
	switch e.Kind {
	case "stack":
		e.Branch, e.Source = "", "compose.yml"
		e.Compose = strings.ReplaceAll(c.R.FormValue("compose"), "\r\n", "\n")
		if strings.TrimSpace(e.Compose) == "" || len(e.Compose) > 200_000 {
			return e, fail(400, "Paste the content of the compose file")
		}
	case "image":
		e.Branch = ""
		if !imageRe.MatchString(e.Source) {
			return e, fail(400, "The image name is not valid")
		}
	case "build", "compose":
		if !c.Repo.Code {
			return e, fail(400, "This project has no repository: choose an image or paste a compose file")
		}
		if e.Source == "" || path.IsAbs(e.Source) || path.Clean(e.Source) != e.Source || strings.HasPrefix(e.Source, "..") || strings.HasPrefix(e.Source, "-") || strings.ContainsAny(e.Source, "\\\n\x00") {
			return e, fail(400, "The file must be inside the repository, like deploy/Dockerfile")
		}
		if _, err := s.git(c.Repo.ID).Branch(c.Context(), e.Branch); err != nil {
			return e, fail(400, "This branch does not exist")
		}
	default:
		return e, fail(400, "Choose where the application comes from")
	}
	folders := strings.Fields(c.R.FormValue("folders"))
	for _, f := range folders {
		if !path.IsAbs(f) || path.Clean(f) == "/" || strings.ContainsAny(f, ":\x00") {
			return e, fail(400, "Folders to keep start with /, one per line")
		}
	}
	e.Folders = strings.Join(folders, "\n")
	if len(folders) > 0 && e.Replicas > 1 && (e.Kind == "build" || e.Kind == "image") {
		return e, fail(400, "With folders to keep, use a single copy: two would write the same files")
	}
	return e, nil
}

func under(host, domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }

func (s *Server) readVars(c *Ctx) ([]byte, error) {
	src := strings.ReplaceAll(c.R.FormValue("vars"), "\r\n", "\n")
	if strings.Contains(src, "\x00") {
		return nil, fail(400, "The variables are not valid: write NAME=value, one per line")
	}
	if _, err := ci.ParseVars(src); err != nil {
		return nil, fail(400, "The variables are not valid: write NAME=value, one per line")
	}
	if strings.TrimSpace(src) == "" {
		return nil, nil
	}
	return s.box.Seal(src), nil
}

func (s *Server) newEnv(c *Ctx) error {
	e, err := s.addEnv(c)
	if err != nil {
		return err
	}
	s.follow(c.Context(), c.Repo) // open pull requests may want a preview of it
	return c.Go(envPath(c.Repo, e))
}

// addEnv creates the environment that the form describes, and deploys it.
func (s *Server) addEnv(c *Ctx) (store.Env, error) {
	e := store.Env{Name: c.Form("name"), SaveHour: 3}
	if err := s.canRun(c); err != nil {
		return e, err
	}
	e, err := s.readEnv(c, e)
	if err != nil {
		return e, err
	}
	if !envRe.MatchString(e.Name) || e.Name == "new" || strings.HasPrefix(e.Name, "pr-") {
		return e, fail(400, "This environment name is not allowed: use small letters, digits and -")
	}
	if e.Vars, err = s.readVars(c); err != nil {
		return e, err
	}
	var dbs []string
	for _, k := range ci.DatabaseKinds {
		if c.Form(k) != "" {
			dbs = append(dbs, k)
		}
	}
	if e, err = s.insertEnv(c.Repo, e, dbs); err != nil {
		return e, err
	}
	return e, s.start(c, e)
}

// start deploys the newest version, whatever CI says: someone asked for it.
func (s *Server) start(c *Ctx, e store.Env) error {
	sha := ""
	if e.FromCode() {
		var err error
		if sha, err = s.git(c.Repo.ID).Branch(c.Context(), e.Branch); err != nil {
			return fail(400, "This branch does not exist")
		}
	}
	_, err := s.queueDeploy(c.Context(), e, sha, c.U.Name)
	return err
}

func (s *Server) deployNow(c *Ctx, e store.Env) error {
	if err := s.canRun(c); err != nil {
		return err
	}
	if err := s.start(c, e); err != nil {
		return err
	}
	return c.Go(envPath(c.Repo, e))
}

// dockerErr explains why something failed: these errors never hold a secret.
func dockerErr(err error) error {
	if errors.Is(err, ci.ErrBusy) {
		return fail(409, "A deployment is in progress: try again when it is over")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(502, "It did not work: %s", err.Error())
	}
	return err
}

func (s *Server) view(c *Ctx, e store.Env) (EnvView, string, error) {
	envs, err := s.Envs(c.Repo.ID)
	if err != nil {
		return EnvView{}, "", err
	}
	i := slices.IndexFunc(envs, func(v EnvView) bool { return v.ID == e.ID })
	if i < 0 {
		return EnvView{}, "", errNotFound
	}
	one := envs[i : i+1]
	warn := s.watch(c.Context(), one)
	return one[0], warn, nil
}

// tab shows one of the pages of an environment.
func (s *Server) tab(c *Ctx, e store.Env, at, title string, data map[string]any) error {
	v, warn, err := s.view(c, e)
	if err != nil {
		return err
	}
	data["Tab"], data["At"], data["E"], data["Warn"] = "env:"+e.Name, at, v, warn
	if data["Doc"] == nil {
		data["Doc"] = "environments"
	}
	return s.ok(c, "env_"+at+".html", title, data)
}

func (s *Server) deployList(e store.Env, n int) ([]store.Deploy, error) {
	return store.List(s.DB, store.ScanDeploy, store.DeployQuery+"WHERE d.env_id = ? ORDER BY d.id DESC LIMIT ?", e.ID, n)
}

func (s *Server) envPage(c *Ctx, e store.Env) error {
	deploys, err := s.deployList(e, 3)
	if err != nil {
		return err
	}
	dbs, err := s.Deploys.Databases(e.ID)
	if err != nil {
		return err
	}
	return s.tab(c, e, "general", e.Name, map[string]any{"Deploys": deploys, "Back": map[int64]bool{}, "Databases": dbs})
}

func (s *Server) deploysTab(c *Ctx, e store.Env) error {
	deploys, err := s.deployList(e, 50)
	if err != nil {
		return err
	}
	versions, err := s.Deploys.Versions(e.ID)
	if err != nil {
		return err
	}
	back := map[int64]bool{}
	for _, d := range versions {
		back[d.ID] = !d.Live
	}
	return s.tab(c, e, "deploys", "Deployments", map[string]any{"Deploys": deploys, "Back": back})
}

func (s *Server) containersTab(c *Ctx, e store.Env) error {
	return s.tab(c, e, "containers", "Containers", map[string]any{})
}

func (s *Server) restartOne(c *Ctx, e store.Env) error {
	if err := s.canRun(c); err != nil {
		return err
	}
	if err := s.Deploys.RestartOne(context.WithoutCancel(c.Context()), e, c.R.PathValue("id")); err != nil {
		return dockerErr(err)
	}
	return c.Go(envPath(c.Repo, e) + "/containers")
}

func (s *Server) envLoad(c *Ctx, e store.Env) error {
	if s.Apps == nil {
		return errNotFound
	}
	l, err := s.Deploys.Load(c.Context(), e.ID)
	if err != nil {
		return dockerErr(err)
	}
	return c.JSON(l)
}

func (s *Server) envLogs(c *Ctx, e store.Env) error {
	v, _, err := s.view(c, e)
	if err != nil {
		return err
	}
	var names []string
	for _, p := range v.Parts {
		if !slices.Contains(names, p.Service) {
			names = append(names, p.Service)
		}
	}
	pick := c.R.URL.Query().Get("service")
	if !slices.Contains(names, pick) {
		pick = ""
		if v.Live != nil && slices.Contains(names, v.Live.Service) {
			pick = v.Live.Service
		} else if len(names) > 0 {
			pick = names[0]
		}
	}
	text := ""
	if pick != "" {
		if text, err = s.Deploys.Logs(c.Context(), e, pick); err != nil {
			return dockerErr(err)
		}
	}
	if c.API {
		return c.JSON(map[string]any{"containers": names, "container": pick, "log": text})
	}
	if c.R.URL.Query().Has("plain") {
		c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
		c.W.Header().Set("Cache-Control", "no-store")
		_, err := io.WriteString(c.W, text)
		return err
	}
	return s.tab(c, e, "logs", "Logs", map[string]any{"Services": names, "Pick": pick, "Log": text})
}

func (s *Server) power(c *Ctx, e store.Env) error {
	if err := s.canRun(c); err != nil {
		return err
	}
	ctx := context.WithoutCancel(c.Context())
	var err error
	switch c.Form("do") {
	case "start":
		err = s.Deploys.Power(ctx, e, true)
	case "stop":
		err = s.Deploys.Power(ctx, e, false)
	case "restart":
		err = s.Deploys.Restart(ctx, e)
	default:
		return errNotFound
	}
	if err != nil {
		return dockerErr(err)
	}
	return c.Go(envPath(c.Repo, e))
}

func (s *Server) deployOf(c *Ctx, e store.Env) (store.Deploy, error) {
	return store.ScanDeploy(s.DB.QueryRow(store.DeployQuery+"WHERE d.env_id = ? AND d.id = ?", e.ID, c.Int("id")))
}

func (s *Server) deployPage(c *Ctx, e store.Env) error {
	d, err := s.deployOf(c, e)
	if err != nil {
		return err
	}
	log, err := os.ReadFile(s.Deploys.LogPath(d.ID))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	run := store.Run{State: d.State, StartedAt: d.StartedAt, EndedAt: d.EndedAt}
	return s.ok(c, "deploy.html", "Deployment", map[string]any{"Tab": "env:" + e.Name, "Env": e, "D": d, "Run": run, "Log": string(log), "From": len(log), "Steps": splitLog(string(log), run)})
}

func (s *Server) deployLog(c *Ctx, e store.Env) error {
	d, err := s.deployOf(c, e)
	if err != nil {
		return err
	}
	return sendLog(c, s.Deploys.LogPath(d.ID), d.State)
}

func (s *Server) cancelDeploy(c *Ctx, e store.Env) error {
	d, err := s.deployOf(c, e)
	if err != nil {
		return err
	}
	s.Deploys.Cancel(d.ID)
	return c.Go(envPath(c.Repo, e))
}

func (s *Server) rollback(c *Ctx, e store.Env) error {
	if err := s.canRun(c); err != nil {
		return err
	}
	versions, err := s.Deploys.Versions(e.ID)
	if err != nil {
		return err
	}
	for _, d := range versions {
		if d.ID == c.Int("id") {
			if _, err := s.Deploys.Queue(store.Deploy{EnvID: e.ID, SHA: d.SHA, Title: d.Title, Author: c.U.Name, Origin: d.ID}); err != nil {
				return err
			}
			return c.Go(envPath(c.Repo, e))
		}
	}
	return fail(400, "This version is not on the server any more: deploy its branch again")
}

func (s *Server) envSettings(c *Ctx, e store.Env) error {
	branches, err := s.branches(c)
	if err != nil {
		return err
	}
	dbs, err := s.Deploys.Databases(e.ID)
	if err != nil {
		return err
	}
	return s.tab(c, e, "settings", "Settings", map[string]any{"Branches": branches, "Databases": dbs})
}

func (s *Server) saveEnv(c *Ctx, e store.Env) error {
	if err := s.canRun(c); err != nil {
		return err
	}
	branch := e.Branch
	e, err := s.readEnv(c, e)
	if err != nil {
		return err
	}
	if e.Pull != 0 {
		e.Branch = branch // a preview stays with its pull request
	}
	_, err = s.DB.Exec("UPDATE envs SET kind = ?, branch = ?, source = ?, service = ?, port = ?, compose = ?, replicas = ?, memory = ?, folders = ? WHERE id = ?",
		e.Kind, e.Branch, e.Source, e.Service, e.Port, e.Compose, e.Replicas, e.Memory, e.Folders, e.ID)
	if err != nil {
		return err
	}
	for _, k := range ci.DatabaseKinds {
		if c.Form(k) != "" {
			if err := s.Deploys.AddDatabase(e.ID, k); err != nil {
				return err
			}
		}
	}
	if err := s.start(c, e); err != nil {
		return err
	}
	return c.Go(envPath(c.Repo, e))
}

func (s *Server) deleteEnv(c *Ctx, e store.Env) error {
	if c.Form("confirm") != e.Name {
		return fail(400, "Type the exact name of the environment to delete it")
	}
	if err := s.Deploys.Delete(c.Context(), e, 20*time.Second); err != nil {
		return dockerErr(err)
	}
	return c.Go("/" + c.Repo.Name)
}

func (s *Server) savePreviews(c *Ctx) error {
	vars, err := s.readVars(c)
	if err != nil {
		return err
	}
	c.Repo.Previews = c.Form("on") != ""
	if _, err := s.DB.Exec("UPDATE repos SET previews = ?, preview_vars = ? WHERE id = ?", c.Repo.Previews, vars, c.Repo.ID); err != nil {
		return err
	}
	s.follow(c.Context(), c.Repo)
	return s.back(c, "previews")
}

// stopEnvs runs when the owner turns programs off.
func (s *Server) stopEnvs(ctx context.Context, repo store.Repo) error {
	envs, err := s.DB.Envs(repo.ID)
	for _, e := range envs {
		if s.Apps != nil && !e.Stopped {
			err = errors.Join(err, dockerErr(s.Deploys.Power(ctx, e, false)))
		}
	}
	return err
}
