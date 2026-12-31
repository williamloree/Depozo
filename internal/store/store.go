// Package store holds the SQLite schema and the shared record types.
package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// migrations are applied in order; never edit one that has shipped, append instead.
var migrations = []string{`
CREATE TABLE users (
  id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, password TEXT NOT NULL,
  is_owner INTEGER NOT NULL DEFAULT 0, disabled_at INTEGER, created_at INTEGER NOT NULL);
CREATE UNIQUE INDEX one_owner ON users(is_owner) WHERE is_owner = 1;
CREATE TABLE sessions (hash TEXT PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id), expires_at INTEGER NOT NULL);
CREATE TABLE tokens (
  id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id), name TEXT NOT NULL,
  hash TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL, used_at INTEGER);
CREATE TABLE invites (hash TEXT PRIMARY KEY, expires_at INTEGER NOT NULL, used_at INTEGER);
CREATE TABLE repos (
  id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL UNIQUE COLLATE NOCASE, description TEXT NOT NULL DEFAULT '',
  branch TEXT NOT NULL DEFAULT 'main', protected INTEGER NOT NULL DEFAULT 0, require_approval INTEGER NOT NULL DEFAULT 0,
  ci_enabled INTEGER NOT NULL DEFAULT 0, releases_public INTEGER NOT NULL DEFAULT 0, pages_enabled INTEGER NOT NULL DEFAULT 0,
  pages_host TEXT NOT NULL UNIQUE, webhook BLOB, created_at INTEGER NOT NULL, pushed_at INTEGER);
CREATE TABLE access (
  repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE, user_id INTEGER NOT NULL REFERENCES users(id),
  level INTEGER NOT NULL, PRIMARY KEY (repo_id, user_id)) WITHOUT ROWID;
CREATE TABLE items (
  id INTEGER PRIMARY KEY, repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE, number INTEGER NOT NULL,
  kind TEXT NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL, author_id INTEGER NOT NULL REFERENCES users(id),
  state TEXT NOT NULL DEFAULT 'open', created_at INTEGER NOT NULL, UNIQUE (repo_id, number));
CREATE TABLE pulls (
  item_id INTEGER PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE, source TEXT NOT NULL, target TEXT NOT NULL,
  head TEXT NOT NULL, base TEXT NOT NULL DEFAULT '', merged TEXT NOT NULL DEFAULT '');
CREATE TABLE comments (
  id INTEGER PRIMARY KEY, item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  author_id INTEGER NOT NULL REFERENCES users(id), body TEXT NOT NULL, path TEXT NOT NULL DEFAULT '',
  side TEXT NOT NULL DEFAULT '', line INTEGER NOT NULL DEFAULT 0, line_text TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX comments_item ON comments(item_id);
CREATE TABLE approvals (
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE, user_id INTEGER NOT NULL REFERENCES users(id),
  sha TEXT NOT NULL, PRIMARY KEY (item_id, user_id, sha)) WITHOUT ROWID;
CREATE TABLE runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT, repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE, sha TEXT NOT NULL,
  branch TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'queued', created_at INTEGER NOT NULL, started_at INTEGER, ended_at INTEGER);
CREATE INDEX runs_repo ON runs(repo_id, sha);
CREATE TABLE secrets (
  repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE, name TEXT NOT NULL, value BLOB NOT NULL,
  PRIMARY KEY (repo_id, name)) WITHOUT ROWID;
CREATE TABLE releases (
  id INTEGER PRIMARY KEY AUTOINCREMENT, repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE, tag TEXT NOT NULL,
  title TEXT NOT NULL, notes TEXT NOT NULL, created_at INTEGER NOT NULL, UNIQUE (repo_id, tag));
CREATE TABLE assets (
  id INTEGER PRIMARY KEY, release_id INTEGER NOT NULL REFERENCES releases(id) ON DELETE CASCADE, name TEXT NOT NULL,
  size INTEGER NOT NULL, sha256 TEXT NOT NULL, UNIQUE (release_id, name));
`, `
ALTER TABLE repos ADD COLUMN previews INTEGER NOT NULL DEFAULT 0;
ALTER TABLE repos ADD COLUMN preview_vars BLOB;
CREATE TABLE envs (
  id INTEGER PRIMARY KEY AUTOINCREMENT, repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE, name TEXT NOT NULL,
  pull INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL, branch TEXT NOT NULL, source TEXT NOT NULL, service TEXT NOT NULL DEFAULT '',
  port INTEGER NOT NULL DEFAULT 0, host TEXT NOT NULL UNIQUE, domain TEXT NOT NULL DEFAULT '', replicas INTEGER NOT NULL DEFAULT 1,
  memory INTEGER NOT NULL DEFAULT 512, folders TEXT NOT NULL DEFAULT '', vars BLOB, stopped INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL, UNIQUE (repo_id, name));
CREATE UNIQUE INDEX envs_domain ON envs(domain) WHERE domain <> '';
CREATE TABLE deploys (
  id INTEGER PRIMARY KEY AUTOINCREMENT, env_id INTEGER NOT NULL REFERENCES envs(id) ON DELETE CASCADE, sha TEXT NOT NULL,
  title TEXT NOT NULL, author TEXT NOT NULL, origin INTEGER NOT NULL DEFAULT 0, images TEXT NOT NULL DEFAULT '{}',
  service TEXT NOT NULL DEFAULT '', port INTEGER NOT NULL DEFAULT 0, replicas INTEGER NOT NULL DEFAULT 1,
  state TEXT NOT NULL DEFAULT 'queued', live INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, started_at INTEGER, ended_at INTEGER);
CREATE INDEX deploys_env ON deploys(env_id);
CREATE UNIQUE INDEX one_live ON deploys(env_id) WHERE live = 1;
CREATE TABLE databases (
  env_id INTEGER NOT NULL REFERENCES envs(id) ON DELETE CASCADE, kind TEXT NOT NULL, password BLOB NOT NULL,
  PRIMARY KEY (env_id, kind)) WITHOUT ROWID;
`, `
ALTER TABLE repos ADD COLUMN code INTEGER NOT NULL DEFAULT 1;
ALTER TABLE repos ADD COLUMN vars BLOB;
ALTER TABLE envs ADD COLUMN compose TEXT NOT NULL DEFAULT '';
ALTER TABLE envs ADD COLUMN save_hour INTEGER NOT NULL DEFAULT 3;
ALTER TABLE envs ADD COLUMN save_keep INTEGER NOT NULL DEFAULT 7;
ALTER TABLE envs ADD COLUMN saved_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE envs ADD COLUMN save_error TEXT NOT NULL DEFAULT '';
UPDATE envs SET save_hour = -1 WHERE pull <> 0;
CREATE TABLE domains (
  id INTEGER PRIMARY KEY, env_id INTEGER NOT NULL REFERENCES envs(id) ON DELETE CASCADE, host TEXT NOT NULL UNIQUE,
  main INTEGER NOT NULL DEFAULT 0, redirect INTEGER NOT NULL DEFAULT 0);
CREATE UNIQUE INDEX one_main ON domains(env_id) WHERE main = 1;
INSERT INTO domains(env_id, host, main) SELECT id, domain, 1 FROM envs WHERE domain <> '';
DROP INDEX envs_domain;
ALTER TABLE envs DROP COLUMN domain;
CREATE TABLE tasks (
  id INTEGER PRIMARY KEY AUTOINCREMENT, env_id INTEGER NOT NULL REFERENCES envs(id) ON DELETE CASCADE, name TEXT NOT NULL,
  service TEXT NOT NULL, command TEXT NOT NULL, cron TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1, next_at INTEGER NOT NULL);
CREATE TABLE task_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT, task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  state TEXT NOT NULL DEFAULT 'running', started_at INTEGER NOT NULL, ended_at INTEGER);
CREATE INDEX task_runs_task ON task_runs(task_id);
CREATE TABLE samples (
  env_id INTEGER NOT NULL, at INTEGER NOT NULL, cpu REAL NOT NULL, memory INTEGER NOT NULL, disk INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (env_id, at)) WITHOUT ROWID;
CREATE TABLE settings (key TEXT PRIMARY KEY, value BLOB NOT NULL) WITHOUT ROWID;
`, `
ALTER TABLE samples ADD COLUMN rx INTEGER NOT NULL DEFAULT 0;
ALTER TABLE samples ADD COLUMN tx INTEGER NOT NULL DEFAULT 0;
`}

type DB struct{ *sql.DB }

func Open(path string) (*DB, error) {
	dsn := "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath() +
		"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_txlock=immediate"
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(4)
	db := &DB{d}
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		d.Close()
		return nil, err
	}
	if v > len(migrations) {
		d.Close()
		return nil, fmt.Errorf("database was written by a newer Depozo (schema %d)", v)
	}
	for ; v < len(migrations); v++ {
		err := db.Tx(func(tx *sql.Tx) error {
			_, err := tx.Exec(migrations[v] + fmt.Sprintf("; PRAGMA user_version = %d", v+1))
			return err
		})
		if err != nil {
			d.Close()
			return nil, fmt.Errorf("migration %d: %w", v+1, err)
		}
	}
	return db, nil
}

func (db *DB) Tx(f func(*sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type Scanner interface{ Scan(...any) error }

// List reads every row before returning, so callers can query again while looping.
func List[T any](db *DB, scan func(Scanner) (T, error), q string, args ...any) ([]T, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func Now() int64 { return time.Now().Unix() }

type User struct {
	ID      int64  `json:"-"`
	Name    string `json:"name"`
	IsOwner bool   `json:"is_owner"`
}

const UserCols = "u.id, u.name, u.is_owner"

func ScanUser(s Scanner) (User, error) {
	var u User
	return u, s.Scan(&u.ID, &u.Name, &u.IsOwner)
}

type Repo struct {
	ID              int64  `json:"-"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Branch          string `json:"default_branch"`
	Protected       bool   `json:"protected"`
	RequireApproval bool   `json:"require_approval"`
	CI              bool   `json:"ci_enabled"`
	ReleasesPublic  bool   `json:"releases_public"`
	Pages           bool   `json:"pages_enabled"`
	PagesHost       string `json:"pages_host"`
	Webhook         []byte `json:"-"`
	PushedAt        int64  `json:"pushed_at"`
	Previews        bool   `json:"previews"`
	CreatedAt       int64  `json:"created_at"`
	Code            bool   `json:"has_repository"` // false: a project that only runs other people's programs
}

const RepoCols = "r.id, r.name, r.description, r.branch, r.protected, r.require_approval, r.ci_enabled, r.releases_public, r.pages_enabled, r.pages_host, r.webhook, COALESCE(r.pushed_at, 0), r.previews, r.code, r.created_at"

func ScanRepo(s Scanner) (Repo, error) {
	var r Repo
	return r, s.Scan(&r.ID, &r.Name, &r.Description, &r.Branch, &r.Protected, &r.RequireApproval, &r.CI, &r.ReleasesPublic, &r.Pages, &r.PagesHost, &r.Webhook, &r.PushedAt, &r.Previews, &r.Code, &r.CreatedAt)
}

func (db *DB) Repo(name string) (Repo, error) {
	return ScanRepo(db.QueryRow("SELECT "+RepoCols+" FROM repos r WHERE name = ?", name))
}

func (db *DB) RepoByID(id int64) (Repo, error) {
	return ScanRepo(db.QueryRow("SELECT "+RepoCols+" FROM repos r WHERE id = ?", id))
}

// Item is an issue, or a pull request when Kind is "pull".
type Item struct {
	ID        int64  `json:"-"`
	Number    int64  `json:"number"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	AuthorID  int64  `json:"-"`
	Author    string `json:"author"`
	State     string `json:"state"`
	CreatedAt int64  `json:"created_at"`
	Source    string `json:"source,omitempty"`
	Target    string `json:"target,omitempty"`
	Head      string `json:"head,omitempty"`
	Base      string `json:"base,omitempty"`
	Merged    string `json:"merged,omitempty"`
}

const itemQuery = `SELECT i.id, i.number, i.kind, i.title, i.body, i.author_id, u.name, i.state, i.created_at,
 COALESCE(p.source,''), COALESCE(p.target,''), COALESCE(p.head,''), COALESCE(p.base,''), COALESCE(p.merged,'')
 FROM items i JOIN users u ON u.id = i.author_id LEFT JOIN pulls p ON p.item_id = i.id WHERE i.repo_id = ? `

func scanItem(s Scanner) (Item, error) {
	var i Item
	return i, s.Scan(&i.ID, &i.Number, &i.Kind, &i.Title, &i.Body, &i.AuthorID, &i.Author, &i.State, &i.CreatedAt, &i.Source, &i.Target, &i.Head, &i.Base, &i.Merged)
}

func (db *DB) Item(repo int64, number int64, kind string) (Item, error) {
	return scanItem(db.QueryRow(itemQuery+"AND i.number = ? AND (? = '' OR i.kind = ?)", repo, number, kind, kind))
}

// Items lists open items, or finished ones. shortcut: 200 newest, add paging when a repo outgrows it.
func (db *DB) Items(repo int64, kind string, open bool) ([]Item, error) {
	return List(db, scanItem, itemQuery+"AND i.kind = ? AND (i.state = 'open') = ? ORDER BY i.number DESC LIMIT 200", repo, kind, open)
}

func (db *DB) OpenPulls(repo int64, branch string) ([]Item, error) {
	return List(db, scanItem, itemQuery+"AND i.kind = 'pull' AND i.state = 'open' AND (? = '' OR p.source = ? OR p.target = ?)", repo, branch, branch, branch)
}

type Comment struct {
	ID        int64  `json:"id"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	Path      string `json:"path,omitempty"`
	Side      string `json:"side,omitempty"`
	Line      int    `json:"line,omitempty"`
	LineText  string `json:"line_text,omitempty"`
	CreatedAt int64  `json:"created_at"`
	Outdated  bool   `json:"outdated,omitempty"`
}

func (db *DB) Comments(item int64) ([]Comment, error) {
	return List(db, func(s Scanner) (Comment, error) {
		var c Comment
		return c, s.Scan(&c.ID, &c.Author, &c.Body, &c.Path, &c.Side, &c.Line, &c.LineText, &c.CreatedAt)
	}, "SELECT c.id, u.name, c.body, c.path, c.side, c.line, c.line_text, c.created_at FROM comments c JOIN users u ON u.id = c.author_id WHERE c.item_id = ? ORDER BY c.id", item)
}

type Run struct {
	ID        int64  `json:"id"`
	RepoID    int64  `json:"-"`
	SHA       string `json:"sha"`
	Branch    string `json:"branch"`
	State     string `json:"state"`
	CreatedAt int64  `json:"created_at"`
	StartedAt int64  `json:"started_at,omitempty"`
	EndedAt   int64  `json:"ended_at,omitempty"`
}

func (r Run) Done() bool { return r.State == "passed" || r.State == "failed" }

const RunQuery = "SELECT id, repo_id, sha, branch, state, created_at, COALESCE(started_at,0), COALESCE(ended_at,0) FROM runs "

func ScanRun(s Scanner) (Run, error) {
	var r Run
	return r, s.Scan(&r.ID, &r.RepoID, &r.SHA, &r.Branch, &r.State, &r.CreatedAt, &r.StartedAt, &r.EndedAt)
}

type Asset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Release struct {
	ID        int64   `json:"-"`
	Tag       string  `json:"tag"`
	Title     string  `json:"title"`
	Notes     string  `json:"notes"`
	CreatedAt int64   `json:"created_at"`
	Assets    []Asset `json:"assets"`
}

func (db *DB) Releases(repo int64) ([]Release, error) {
	rels, err := List(db, func(s Scanner) (Release, error) {
		var r Release
		return r, s.Scan(&r.ID, &r.Tag, &r.Title, &r.Notes, &r.CreatedAt)
	}, "SELECT id, tag, title, notes, created_at FROM releases WHERE repo_id = ? ORDER BY id DESC", repo)
	if err != nil {
		return nil, err
	}
	for i := range rels {
		rels[i].Assets, err = List(db, func(s Scanner) (Asset, error) {
			var a Asset
			return a, s.Scan(&a.Name, &a.Size, &a.SHA256)
		}, "SELECT name, size, sha256 FROM assets WHERE release_id = ? ORDER BY name", rels[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return rels, nil
}

// IsUnique reports whether err is a uniqueness violation.
func IsUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// Env is a running copy of a project: production, development, or the preview of a pull request.
type Env struct {
	ID, RepoID int64
	Name       string
	Pull       int64  // a preview belongs to this pull request
	Kind       string // build or compose from the repository, image or stack without it
	Branch     string // empty without the repository
	Source     string // Dockerfile, compose file or image name
	Service    string // compose service that receives visitors
	Port       int    // 0 asks the image
	Host       string // first part of the address
	Domain     string // the main one of the domains table, or empty
	Replicas   int
	Memory     int    // MB per container
	Folders    string // kept between versions, one per line
	Vars       []byte
	Stopped    bool
	Compose    string // the file itself, for a stack
	SaveHour   int    // -1 is never
	SaveKeep   int
	SavedAt    int64 // last try
	SaveError  string
	CreatedAt  int64
}

// FromCode reports whether a push can change this environment.
func (e Env) FromCode() bool { return e.Kind == "build" || e.Kind == "compose" }

const EnvQuery = "SELECT e.id, e.repo_id, e.name, e.pull, e.kind, e.branch, e.source, e.service, e.port, e.host, COALESCE((SELECT host FROM domains WHERE env_id = e.id AND main = 1), ''), e.replicas, e.memory, e.folders, e.vars, e.stopped, e.compose, e.save_hour, e.save_keep, e.saved_at, e.save_error, e.created_at FROM envs e "

func ScanEnv(s Scanner) (Env, error) {
	var e Env
	return e, s.Scan(&e.ID, &e.RepoID, &e.Name, &e.Pull, &e.Kind, &e.Branch, &e.Source, &e.Service, &e.Port, &e.Host, &e.Domain, &e.Replicas, &e.Memory, &e.Folders, &e.Vars, &e.Stopped, &e.Compose, &e.SaveHour, &e.SaveKeep, &e.SavedAt, &e.SaveError, &e.CreatedAt)
}

// Envs lists production first, previews last.
func (db *DB) Envs(repo int64) ([]Env, error) {
	return List(db, ScanEnv, EnvQuery+"WHERE e.repo_id = ? ORDER BY e.pull, e.id", repo)
}

// Deploy is one attempt to put a version online.
type Deploy struct {
	ID, EnvID int64
	SHA       string // empty for an image
	Title     string
	Author    string
	Origin    int64  // reuses the images of this deployment
	Images    string // JSON, service to image
	Service   string
	Port      int
	Replicas  int
	State     string // queued, running, passed, failed or skipped
	Live      bool
	CreatedAt int64
	StartedAt int64
	EndedAt   int64
}

func (d Deploy) Done() bool { return d.State != "queued" && d.State != "running" }

const DeployQuery = "SELECT d.id, d.env_id, d.sha, d.title, d.author, d.origin, d.images, d.service, d.port, d.replicas, d.state, d.live, d.created_at, COALESCE(d.started_at,0), COALESCE(d.ended_at,0) FROM deploys d "

func ScanDeploy(s Scanner) (Deploy, error) {
	var d Deploy
	return d, s.Scan(&d.ID, &d.EnvID, &d.SHA, &d.Title, &d.Author, &d.Origin, &d.Images, &d.Service, &d.Port, &d.Replicas, &d.State, &d.Live, &d.CreatedAt, &d.StartedAt, &d.EndedAt)
}

// Domain is an address chosen by the owner of an environment.
type Domain struct {
	ID       int64
	EnvID    int64
	Host     string
	Main     bool
	Redirect bool // sends visitors to the main address
}

func (db *DB) Domains(where string, args ...any) ([]Domain, error) {
	return List(db, func(s Scanner) (Domain, error) {
		var d Domain
		return d, s.Scan(&d.ID, &d.EnvID, &d.Host, &d.Main, &d.Redirect)
	}, "SELECT id, env_id, host, main, redirect FROM domains "+where, args...)
}

// Task is a command that runs in a container at chosen times.
type Task struct {
	ID, EnvID int64
	Name      string
	Service   string // empty is the one visitors reach
	Command   string
	Cron      string
	Enabled   bool
	NextAt    int64
}

const TaskQuery = "SELECT t.id, t.env_id, t.name, t.service, t.command, t.cron, t.enabled, t.next_at FROM tasks t "

func ScanTask(s Scanner) (Task, error) {
	var t Task
	return t, s.Scan(&t.ID, &t.EnvID, &t.Name, &t.Service, &t.Command, &t.Cron, &t.Enabled, &t.NextAt)
}

type TaskRun struct {
	ID, TaskID         int64
	State              string // running, passed or failed
	StartedAt, EndedAt int64
}

const TaskRunQuery = "SELECT id, task_id, state, started_at, COALESCE(ended_at, 0) FROM task_runs "

func ScanTaskRun(s Scanner) (TaskRun, error) {
	var r TaskRun
	return r, s.Scan(&r.ID, &r.TaskID, &r.State, &r.StartedAt, &r.EndedAt)
}
