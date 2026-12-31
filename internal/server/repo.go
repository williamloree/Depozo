package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/netguard"
	"github.com/williamloree/depozo/internal/store"
)

func (s *Server) repoRoutes() []route {
	return []route{
		{"GET /{repo}", read, false, s.overview},
		{"GET /{repo}/tree/{path...}", read, false, func(c *Ctx) error { return s.tree(c, c.R.PathValue("path")) }},
		{"GET /{repo}/blob/{path...}", read, false, s.blob},
		{"GET /{repo}/raw/{path...}", read, false, s.raw},
		{"GET /{repo}/commits/{path...}", read, false, s.commits},
		{"GET /{repo}/commit/{sha}", read, false, s.commit},
		{"GET /{repo}/branches", read, false, s.refs},

		{"GET /{repo}/issues", read, false, func(c *Ctx) error { return s.itemsPage(c, "issue") }},
		{"GET /{repo}/issues/new", read, false, func(c *Ctx) error { return s.newItemPage(c, "issue") }},
		{"POST /{repo}/issues", read, false, s.newIssue},
		{"GET /{repo}/issues/{n}", read, false, func(c *Ctx) error { return s.itemPage(c, "issue") }},
		{"GET /{repo}/pulls", read, false, func(c *Ctx) error { return s.itemsPage(c, "pull") }},
		{"GET /{repo}/pulls/new", write, false, func(c *Ctx) error { return s.newItemPage(c, "pull") }},
		{"POST /{repo}/pulls", write, false, s.newPull},
		{"GET /{repo}/pulls/{n}", read, false, func(c *Ctx) error { return s.itemPage(c, "pull") }},
		{"POST /{repo}/items/{n}/comment", read, false, s.addComment},
		{"POST /{repo}/items/{n}/state", read, false, s.setState},
		{"POST /{repo}/items/{n}/edit", read, false, s.editItem},
		{"POST /{repo}/pulls/{n}/approve", write, false, s.approve},
		{"POST /{repo}/pulls/{n}/merge", write, false, s.merge},

		{"GET /{repo}/ci", read, false, s.runsPage},
		{"GET /{repo}/ci/{id}", read, false, s.runPage},
		{"GET /{repo}/ci/{id}/log", read, false, s.runLog},
		{"POST /{repo}/ci/{id}/rerun", write, false, s.rerun},
		{"POST /{repo}/ci/{id}/cancel", write, false, s.cancelRun},

		{"GET /{repo}/releases", releasesOpen, false, s.releasesPage},
		{"GET /{repo}/releases/new", write, false, s.newReleasePage},
		{"POST /{repo}/releases", write, true, s.newRelease},
		{"POST /{repo}/releases/{tag}/delete", write, false, s.deleteRelease},
		{"GET /{repo}/releases/download/{tag}/{file}", releasesOpen, false, s.download},
		{"GET /{repo}/releases/latest/download/{file}", releasesOpen, false, s.download},

		{"GET /{repo}/settings", admin, false, s.settingsPage},
		{"POST /{repo}/settings", admin, false, s.saveSettings},
		{"POST /{repo}/edit", admin, false, s.renameProject},
		{"POST /{repo}/settings/access", admin, false, s.saveAccess},
		{"POST /{repo}/settings/secrets", admin, false, s.saveSecret},
		{"POST /{repo}/settings/webhook", admin, false, s.saveWebhook},
		{"POST /{repo}/settings/pages", admin, false, s.savePages},
		{"POST /{repo}/settings/ci", owner, false, s.saveCI},
		{"POST /{repo}/settings/code", admin, false, s.addCode},
		{"POST /{repo}/settings/vars", admin, false, s.saveShared},
		{"POST /{repo}/settings/delete", admin, false, s.deleteRepo},
	}
}

func (s *Server) repos(u *store.User) ([]store.Repo, error) {
	return store.List(s.DB, store.ScanRepo, "SELECT "+store.RepoCols+" FROM repos r WHERE ? OR EXISTS (SELECT 1 FROM access a WHERE a.repo_id = r.id AND a.user_id = ? AND a.level > 0) ORDER BY COALESCE(r.pushed_at, r.created_at) DESC", u.IsOwner, u.ID)
}

// card is a project as shown on the page of all projects.
type card struct {
	store.Repo
	Services int
	Admin    bool
}

func (s *Server) home(c *Ctx) error {
	repos, err := s.repos(c.U)
	if err != nil {
		return err
	}
	n := map[int64]int{}
	list, err := s.services(c)
	if err != nil {
		return err
	}
	for _, v := range list {
		if v.Pull == 0 {
			n[v.RepoID]++
		}
	}
	cards := make([]card, len(repos))
	for i, r := range repos {
		cards[i] = card{r, n[r.ID], auth.LevelOf(s.DB, r, c.U) >= auth.Admin}
	}
	return s.ok(c, "home.html", "Projects", map[string]any{"Tab": "projects", "Projects": cards})
}

// renameProject changes the two things people see, from anywhere.
func (s *Server) renameProject(c *Ctx) error {
	name, about := c.Form("name"), c.Form("description")
	if err := checkRepoName(name); err != nil {
		return err
	}
	if len(about) > 300 {
		return fail(400, "The description is too long")
	}
	defer s.writing(c.Repo.ID)()
	if _, err := s.DB.Exec("UPDATE repos SET name = ?, description = ? WHERE id = ?", name, about, c.Repo.ID); store.IsUnique(err) {
		return fail(409, "This repository name is already taken")
	} else if err != nil {
		return err
	}
	if u, err := url.Parse(c.R.Referer()); err == nil && u.Path == "/" {
		return c.Go("/")
	}
	return c.Go("/" + name)
}

var repoRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}$`)
var reserved = []string{"api", "login", "logout", "setup", "invite", "account", "members", "new", "import", "static", "healthz", "robots.txt", "favicon.ico"}

func checkRepoName(name string) error {
	low := strings.ToLower(name)
	if !repoRe.MatchString(name) || strings.HasSuffix(low, ".git") || strings.HasSuffix(name, ".") || slices.Contains(reserved, low) {
		return fail(400, "This repository name is not allowed: use letters, digits, - _ and .")
	}
	return nil
}

func (s *Server) createRepo(ctx context.Context, u *store.User, name, description string) (store.Repo, error) {
	return s.createProject(ctx, u, name, description, true)
}

// createProject makes a project, with an empty repository when code is true.
func (s *Server) createProject(ctx context.Context, u *store.User, name, description string, code bool) (store.Repo, error) {
	var repo store.Repo
	if err := checkRepoName(name); err != nil {
		return repo, err
	}
	if len(description) > 300 {
		return repo, fail(400, "The description is too long")
	}
	var id int64
	err := s.DB.Tx(func(tx *sql.Tx) error {
		host := hostFor(name)
		if host == "" {
			host = "site"
		}
		for n, taken := 2, 1; ; n++ {
			if err := tx.QueryRow("SELECT COUNT(*) FROM repos WHERE pages_host = ?", host).Scan(&taken); err != nil {
				return err
			}
			if taken == 0 {
				break
			}
			host = fmt.Sprintf("%s-%d", hostFor(name), n)
		}
		res, err := tx.Exec("INSERT INTO repos(name, description, pages_host, code, created_at) VALUES (?,?,?,?,?)", name, description, host, code, store.Now())
		if store.IsUnique(err) {
			return fail(409, "This repository name is already taken")
		} else if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		_, err = tx.Exec("INSERT INTO access(repo_id, user_id, level) VALUES (?,?,?)", id, u.ID, auth.Admin)
		return err
	})
	if err != nil {
		return repo, err
	}
	if code {
		if err := s.initRepo(ctx, id); err != nil {
			s.dropRepo(id)
			return repo, err
		}
	}
	return s.DB.RepoByID(id)
}

func (s *Server) initRepo(ctx context.Context, id int64) error {
	dir := string(s.git(id))
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		_, err = gitx.Init(ctx, dir, "main")
	}
	if err != nil {
		return fmt.Errorf("cannot create the repository folder %s: %w", dir, err)
	}
	return nil
}

// addCode gives a repository to a project that had none.
func (s *Server) addCode(c *Ctx) error {
	if c.Repo.Code {
		return c.Go("/" + c.Repo.Name)
	}
	defer s.writing(c.Repo.ID)()
	if err := s.initRepo(c.Context(), c.Repo.ID); err != nil {
		return err
	}
	if _, err := s.DB.Exec("UPDATE repos SET code = 1 WHERE id = ?", c.Repo.ID); err != nil {
		return err
	}
	return c.Go("/" + c.Repo.Name + "/tree/" + escapePath(c.Repo.Branch))
}

// dropRepo forgets a repository, then deletes its files.
func (s *Server) dropRepo(id int64) error {
	envs, err := s.DB.Envs(id)
	if err != nil {
		return err
	}
	for _, e := range envs {
		if err := s.Deploys.Delete(context.Background(), e, 20*time.Second); err != nil {
			return dockerErr(err)
		}
	}
	logs, err := store.List(s.DB, func(r store.Scanner) (n int64, err error) { return n, r.Scan(&n) }, "SELECT id FROM runs WHERE repo_id = ?", id)
	if err != nil {
		return err
	}
	if _, err := s.DB.Exec("DELETE FROM repos WHERE id = ?", id); err != nil {
		return err
	}
	for _, n := range logs {
		s.CI.Cancel(n)
		os.Remove(s.CI.LogPath(n))
	}
	return errors.Join(os.RemoveAll(string(s.git(id))), os.RemoveAll(filepath.Join(s.Data, "releases", fmt.Sprint(id))), os.RemoveAll(s.siteDir(id)))
}

// newPage asks one question first: where the project comes from.
func (s *Server) newPage(c *Ctx) error {
	kind := c.R.URL.Query().Get("kind")
	data := map[string]any{"Kind": kind, "Doc": "first-project", "Ready": readyList, "Picked": (*Ready)(nil), "Branches": nil, "Databases": []string(nil), "Vars": ""}
	e := store.Env{Name: "prod", Kind: "image", Replicas: 1, Memory: 512}
	for _, r := range readyList {
		if kind == "tool" && r.Key == c.R.URL.Query().Get("ready") {
			e.Source, e.Port, e.Folders = r.Image, r.Port, r.Folders
			data["Picked"], data["Databases"], data["Vars"] = &r, r.Databases, strings.ReplaceAll(r.Vars, "{secret}", auth.Hash(auth.NewKey("")))
		}
	}
	data["Env"] = e
	return s.ok(c, "new.html", "New project", data)
}

// newApp makes a project without a repository and puts its first environment online.
func (s *Server) newApp(c *Ctx) error {
	if s.Apps == nil {
		return fail(400, "Environments are off: set DEPOZO_APPS on the server")
	}
	repo, err := s.createProject(c.Context(), c.U, c.Form("project"), c.Form("description"), false)
	if err != nil {
		return err
	}
	// The owner is asking for this program to run: no need to ask again.
	if _, err = s.DB.Exec("UPDATE repos SET ci_enabled = 1 WHERE id = ?", repo.ID); err == nil {
		repo.CI = true
		c.Repo = repo
		_, err = s.addEnv(c)
	}
	if err != nil {
		c.Repo = store.Repo{}
		return errors.Join(err, s.dropRepo(repo.ID))
	}
	return c.Go("/" + repo.Name)
}

func (s *Server) newRepo(c *Ctx) error {
	repo, err := s.createRepo(c.Context(), c.U, c.Form("name"), c.Form("description"))
	if err != nil {
		return err
	}
	return c.Go("/" + repo.Name)
}

// importInto creates a repository from another server. It is undone when the copy fails.
func (s *Server) importInto(ctx context.Context, u *store.User, name, address, token string) (store.Repo, error) {
	address = strings.TrimRight(address, "/")
	if name == "" {
		name = strings.TrimSuffix(path.Base(address), ".git")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Minute)
	defer cancel()
	repo, err := s.createRepo(ctx, u, name, "")
	if err != nil {
		return repo, err
	}
	defer s.writing(repo.ID)()
	branch, err := s.git(repo.ID).Import(ctx, address, token)
	if err != nil {
		s.dropRepo(repo.ID)
		if errors.Is(err, netguard.ErrPrivate) {
			return repo, fail(400, "This address leads to a private network")
		}
		return repo, fail(400, "Import failed: use the https:// address ending in .git, and a token if the repository is private")
	}
	_, err = s.DB.Exec("UPDATE repos SET branch = ?, pushed_at = ? WHERE id = ?", branch, store.Now(), repo.ID)
	repo.Branch = branch
	return repo, err
}

func (s *Server) importRepo(c *Ctx) error {
	repo, err := s.importInto(c.Context(), c.U, c.Form("name"), c.Form("address"), c.Form("token"))
	if err != nil {
		return err
	}
	return c.Go("/" + repo.Name)
}

func (s *Server) tree(c *Ctx, where string) error {
	ctx, git := c.Context(), s.git(c.Repo.ID)
	rev, sha, dir, err := git.Split(ctx, where)
	if err != nil {
		if where == c.Repo.Branch {
			return s.ok(c, "empty.html", c.Repo.Name, map[string]any{"Tab": "code"})
		}
		return err
	}
	entries, err := git.Tree(ctx, sha, dir)
	if err != nil {
		return err
	}
	last, err := git.Log(ctx, sha, 0, 1)
	if err != nil {
		return err
	}
	data := map[string]any{"Tab": "code", "Rev": rev, "SHA": sha, "Dir": dir, "Entries": entries, "Last": last[0], "Run": s.runOf(c.Repo.ID, sha), "Info": s.treeInfo(ctx, git, sha, dir, entries)}
	if dir == "" {
		data["Release"] = s.latestRelease(c.Repo.ID)
	}
	base := "/" + c.Repo.Name
	at := escapePath(path.Join(rev, dir)) + "/"
	for _, e := range entries {
		low := strings.ToLower(e.Name)
		if e.Type != "blob" || (low != "readme.md" && low != "readme" && low != "readme.txt") {
			continue
		}
		src, _, err := git.Blob(ctx, sha, path.Join(dir, e.Name), 512<<10)
		if err != nil || !utf8.ValidString(src) {
			break
		}
		data["ReadmeName"] = e.Name
		if low == "readme.md" {
			data["Readme"] = markdown(src, base+"/blob/"+at, base+"/raw/"+at)
		} else {
			data["Readme"] = template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>")
		}
		break
	}
	if data["Branches"], err = git.Branches(ctx); err != nil {
		return err
	}
	return s.ok(c, "tree.html", c.Repo.Name, data)
}

const maxShown = 512 << 10

func (s *Server) blob(c *Ctx) error {
	git := s.git(c.Repo.ID)
	rev, sha, file, err := git.Split(c.Context(), c.R.PathValue("path"))
	if err != nil {
		return err
	}
	src, n, err := git.Blob(c.Context(), sha, file, maxShown)
	if err != nil {
		return err
	}
	data := map[string]any{"Tab": "code", "Rev": rev, "SHA": sha, "File": file, "Size": n}
	switch {
	case imageType(file) != "":
		data["Image"] = true
	case strings.Contains(src[:min(len(src), 8000)], "\x00"):
		data["Binary"] = true
	case n > maxShown:
		data["TooBig"] = true
	default:
		data["Lines"] = strings.Count(src, "\n")
		data["Text"] = strings.ToValidUTF8(src, "\uFFFD")
		data["Code"] = highlight(file, strings.ToValidUTF8(src, "\uFFFD"))
	}
	return s.ok(c, "blob.html", file, data)
}

func imageType(file string) string {
	switch strings.ToLower(path.Ext(file)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".svg":
		return "image/svg+xml"
	}
	return ""
}

// raw never lets repository content run as part of Depozo: text, sandboxed images, or a download.
func (s *Server) raw(c *Ctx) error {
	git := s.git(c.Repo.ID)
	_, sha, file, err := git.Split(c.Context(), c.R.PathValue("path"))
	if err != nil {
		return err
	}
	src, n, err := git.Blob(c.Context(), sha, file, 100<<20)
	if err != nil {
		return err
	}
	if n > int64(len(src)) {
		return fail(413, "This file is too big for the browser: clone the repository")
	}
	h := c.W.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	switch t := imageType(file); {
	case t != "":
		h.Set("Content-Type", t)
	case strings.Contains(src[:min(len(src), 8000)], "\x00"):
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", attachment(path.Base(file)))
	default:
		h.Set("Content-Type", "text/plain; charset=utf-8")
	}
	h.Set("Content-Length", strconv.FormatInt(n, 10))
	_, err = c.W.Write([]byte(src))
	return err
}

func attachment(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

const perPage = 50

func (s *Server) commits(c *Ctx) error {
	git := s.git(c.Repo.ID)
	rev, sha, _, err := git.Split(c.Context(), c.R.PathValue("path"))
	if err != nil {
		return err
	}
	page, _ := strconv.Atoi(c.R.URL.Query().Get("page"))
	page = max(0, min(page, 1_000_000))
	list, err := git.Log(c.Context(), sha, page*perPage, perPage+1)
	if err != nil {
		return err
	}
	more := len(list) > perPage
	if more {
		list = list[:perPage]
	}
	return s.ok(c, "commits.html", "Commits", map[string]any{"Tab": "code", "Rev": rev, "Days": byDay(list), "Page": page, "More": more, "Runs": s.runStates(c.Repo.ID)})
}

func (s *Server) commit(c *Ctx) error {
	git := s.git(c.Repo.ID)
	sha, err := git.Resolve(c.Context(), c.R.PathValue("sha"))
	if err != nil {
		return err
	}
	list, err := git.Log(c.Context(), sha, 0, 1)
	if err != nil {
		return err
	}
	parent := ""
	if p := list[0].Parents; len(p) > 0 {
		parent = p[0]
	}
	files, cut, err := git.Diff(c.Context(), parent, sha)
	if err != nil {
		return err
	}
	return s.ok(c, "commit.html", list[0].Subject, map[string]any{"Tab": "code", "Commit": list[0], "Files": files, "Cut": cut, "Run": s.runOf(c.Repo.ID, sha)})
}

func (s *Server) refs(c *Ctx) error {
	git := s.git(c.Repo.ID)
	branches, err := git.Branches(c.Context())
	if err != nil {
		return err
	}
	tags, err := git.Tags(c.Context())
	if err != nil {
		return err
	}
	return s.ok(c, "refs.html", "Branches and tags", map[string]any{"Tab": "code", "Branches": branches, "Tags": tags})
}

type accessInfo struct {
	Name  string
	Level auth.Level
}

// branches is empty for a project without a repository.
func (s *Server) branches(c *Ctx) ([]gitx.Ref, error) {
	if !c.Repo.Code {
		return nil, nil
	}
	return s.git(c.Repo.ID).Branches(c.Context())
}

func (s *Server) settingsPage(c *Ctx) error {
	access, err := store.List(s.DB, func(r store.Scanner) (accessInfo, error) {
		var a accessInfo
		return a, r.Scan(&a.Name, &a.Level)
	}, "SELECT u.name, a.level FROM access a JOIN users u ON u.id = a.user_id WHERE a.repo_id = ? AND u.disabled_at IS NULL ORDER BY u.name", c.Repo.ID)
	if err != nil {
		return err
	}
	users, err := s.members()
	if err != nil {
		return err
	}
	secrets, err := store.List(s.DB, func(r store.Scanner) (n string, err error) { return n, r.Scan(&n) }, "SELECT name FROM secrets WHERE repo_id = ? ORDER BY name", c.Repo.ID)
	if err != nil {
		return err
	}
	branches, err := s.branches(c)
	if err != nil {
		return err
	}
	var sealed []byte
	if err := s.DB.QueryRow("SELECT preview_vars FROM repos WHERE id = ?", c.Repo.ID).Scan(&sealed); err != nil {
		return err
	}
	vars, err := s.Deploys.Open(sealed)
	if err != nil {
		return err
	}
	return s.ok(c, "settings.html", "Settings", map[string]any{"Tab": "settings", "Doc": "first-project", "PreviewVars": vars, "Access": access, "Users": users, "Secrets": secrets, "Branches": branches})
}

func (s *Server) back(c *Ctx, anchor string) error {
	return c.Go("/" + c.Repo.Name + "/settings#" + anchor)
}

func (s *Server) saveSettings(c *Ctx) error {
	name, branch := c.Form("name"), c.Form("branch")
	if err := checkRepoName(name); err != nil {
		return err
	}
	if len(c.Form("description")) > 300 {
		return fail(400, "The description is too long")
	}
	defer s.writing(c.Repo.ID)()
	if !c.Repo.Code {
		branch = c.Repo.Branch
	}
	if branch != c.Repo.Branch {
		if _, err := s.git(c.Repo.ID).Branch(c.Context(), branch); err != nil {
			return fail(400, "This branch does not exist")
		}
		if err := s.git(c.Repo.ID).SetHead(c.Context(), branch); err != nil {
			return err
		}
	}
	_, err := s.DB.Exec("UPDATE repos SET name = ?, description = ?, branch = ?, protected = ?, require_approval = ?, releases_public = ? WHERE id = ?",
		name, c.Form("description"), branch, c.Form("protected") != "", c.Form("require_approval") != "", c.Form("releases_public") != "", c.Repo.ID)
	if store.IsUnique(err) {
		return fail(409, "This repository name is already taken")
	} else if err != nil {
		return err
	}
	c.Repo.Name = name
	return s.back(c, "")
}

func (s *Server) saveAccess(c *Ctx) error {
	level, _ := strconv.Atoi(c.Form("level"))
	if level < int(auth.None) || level > int(auth.Admin) {
		return fail(400, "Unknown access level")
	}
	var id int64
	if err := s.DB.QueryRow("SELECT id FROM users WHERE name = ? AND disabled_at IS NULL", c.Form("user")).Scan(&id); err != nil {
		return err
	}
	var err error
	if level == int(auth.None) {
		_, err = s.DB.Exec("DELETE FROM access WHERE repo_id = ? AND user_id = ?", c.Repo.ID, id)
	} else {
		_, err = s.DB.Exec("INSERT INTO access(repo_id, user_id, level) VALUES (?,?,?) ON CONFLICT DO UPDATE SET level = excluded.level", c.Repo.ID, id, level)
	}
	if err != nil {
		return err
	}
	return s.back(c, "access")
}

func (s *Server) saveSecret(c *Ctx) error {
	name, value := c.Form("name"), c.R.FormValue("value")
	if c.Form("delete") != "" {
		if _, err := s.DB.Exec("DELETE FROM secrets WHERE repo_id = ? AND name = ?", c.Repo.ID, name); err != nil {
			return err
		}
		return s.back(c, "ci")
	}
	if !ci.ValidSecret(name) {
		return fail(400, "Secret names use capitals, digits and _, and cannot start with DEPOZO_")
	}
	if value == "" || strings.Contains(value, "\x00") {
		return fail(400, "The secret is empty")
	}
	value = strings.ReplaceAll(value, "\r\n", "\n")
	if _, err := s.DB.Exec("INSERT INTO secrets(repo_id, name, value) VALUES (?,?,?) ON CONFLICT DO UPDATE SET value = excluded.value", c.Repo.ID, name, s.box.Seal(value)); err != nil {
		return err
	}
	return s.back(c, "ci")
}

func (s *Server) saveWebhook(c *Ctx) error {
	var sealed []byte
	if a := c.Form("address"); a != "" {
		if u, err := url.Parse(a); err != nil || u.Scheme != "https" || u.Host == "" {
			return fail(400, "The deployment address must start with https://")
		}
		sealed = s.box.Seal(a)
	}
	if _, err := s.DB.Exec("UPDATE repos SET webhook = ? WHERE id = ?", sealed, c.Repo.ID); err != nil {
		return err
	}
	return s.back(c, "ci")
}

func (s *Server) saveCI(c *Ctx) error {
	if c.Repo.CI = c.Form("on") != ""; !c.Repo.CI {
		if err := s.stopEnvs(context.WithoutCancel(c.Context()), c.Repo); err != nil {
			return err
		}
	}
	if _, err := s.DB.Exec("UPDATE repos SET ci_enabled = ? WHERE id = ?", c.Repo.CI, c.Repo.ID); err != nil {
		return err
	}
	s.follow(c.Context(), c.Repo)
	if c.Form("then") == "env" {
		return c.Go("/" + c.Repo.Name + "/env/new")
	}
	return s.back(c, "ci")
}

func (s *Server) savePages(c *Ctx) error {
	host := strings.ToLower(c.Form("host"))
	if !hostRe.MatchString(host) {
		return fail(400, "The site name uses small letters, digits and -")
	}
	on := c.Form("on") != ""
	if on && s.PagesDomain == "" {
		return fail(400, "Sites are off: set DEPOZO_PAGES_DOMAIN on the server")
	}
	_, err := s.DB.Exec("UPDATE repos SET pages_enabled = ?, pages_host = ? WHERE id = ?", on, host, c.Repo.ID)
	if store.IsUnique(err) {
		return fail(409, "This site name is already taken")
	} else if err != nil {
		return err
	}
	if on && !c.Repo.Pages {
		if err := s.publishBranch(c.Context(), c.Repo); err != nil && !errors.Is(err, gitx.ErrNotFound) {
			return err
		}
	}
	return s.back(c, "pages")
}

func (s *Server) deleteRepo(c *Ctx) error {
	if c.Form("confirm") != c.Repo.Name {
		return fail(400, "Type the exact repository name to delete it")
	}
	defer s.writing(c.Repo.ID)()
	if err := s.dropRepo(c.Repo.ID); err != nil {
		return err
	}
	return c.Go("/")
}

var _ http.Handler = (*Server)(nil)
