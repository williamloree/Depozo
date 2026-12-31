package server

import (
	"context"
	"fmt"
	"hash/fnv"
	"html/template"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/store"
)

// assetURL is the address of a file of the interface. It changes with the file, so that browsers can keep it.
func assetURL(name string) string {
	b, err := web.ReadFile("web/static/" + name)
	if err != nil {
		panic(err)
	}
	return "/static/" + name + "?v=" + auth.Hash(string(b))[:8]
}

var iconsURL, cssURL, jsURL = assetURL("icons.svg"), assetURL("app.css"), assetURL("app.js")

func icon(name string) template.HTML {
	return template.HTML(`<svg class="i" aria-hidden="true"><use href="` + iconsURL + `#` + template.HTMLEscapeString(name) + `"/></svg>`)
}

func stateIcon(s string) string {
	switch s {
	case "open":
		return "issue"
	case "merged":
		return "merge"
	case "passed", "online":
		return "check"
	case "closed", "failed", "down":
		return "x"
	case "stopped":
		return "stop"
	}
	return "clock"
}

func kindIcon(kind string) string {
	switch kind {
	case "compose", "stack":
		return "board"
	case "image":
		return "box"
	}
	return "globe"
}

func kindName(kind string) string {
	switch kind {
	case "compose", "stack":
		return "Compose"
	case "image":
		return "Image"
	}
	return "Application"
}

func short32(s string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return h.Sum32()
}

// avatar is a letter on one of eight colours: nothing to upload, nothing to download.
func avatar(name string) template.HTML {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
		r = '?'
	}
	return template.HTML(fmt.Sprintf(`<span class="av av%d" aria-hidden="true">%c</span>`, short32(strings.ToLower(name))%8, unicode.ToUpper(r)))
}

func fileID(path string) string { return fmt.Sprintf("f%08x", short32(path)) }

type crumb struct{ Name, Href string }

// crumbs links every folder above a path; the last one has no link.
func crumbs(repo, rev, p string) []crumb {
	base := "/" + repo + "/tree/" + escapePath(rev)
	out := []crumb{{repo, base}}
	parts := strings.Split(p, "/")
	for i, n := range parts {
		href := ""
		if i < len(parts)-1 {
			href = base + "/" + escapePath(strings.Join(parts[:i+1], "/"))
		}
		out = append(out, crumb{n, href})
	}
	return out
}

// took reads the two dates of a run or a deployment.
func took(from, to int64) string {
	if from == 0 || to < from {
		return ""
	}
	return (time.Duration(to-from) * time.Second).String()
}

type day struct {
	Time    int64
	Commits []gitx.Commit
}

func byDay(list []gitx.Commit) []day {
	var days []day
	for _, c := range list {
		if n := len(days); n == 0 || days[n-1].Time/86400 != c.Time/86400 {
			days = append(days, day{Time: c.Time})
		}
		d := &days[len(days)-1]
		d.Commits = append(d.Commits, c)
	}
	return days
}

type logStep struct {
	Name, Text string
	Failed     bool
}

// splitLog cuts a finished log at the lines the runner writes before each step.
func splitLog(log string, run store.Run) []logStep {
	if !run.Done() {
		return nil
	}
	var steps []logStep
	for l := range strings.Lines(log) {
		if name, ok := strings.CutPrefix(l, "▶ "); ok {
			steps = append(steps, logStep{Name: strings.TrimSpace(name)})
			continue
		}
		if len(steps) == 0 {
			if strings.TrimSpace(l) == "" {
				continue
			}
			steps = append(steps, logStep{Name: "Depozo"})
		}
		steps[len(steps)-1].Text += l
	}
	if n := len(steps); n > 0 {
		steps[n-1].Failed = run.State == "failed"
	}
	return steps
}

// Count is the number of open and finished issues and pull requests.
type Count struct{ Issues, IssuesDone, Pulls, PullsDone int }

// counts covers one repository, or all of them when repo is 0.
func (s *Server) counts(repo int64) (map[int64]Count, error) {
	type row struct {
		repo int64
		kind string
		open bool
		n    int
	}
	rows, err := store.List(s.DB, func(r store.Scanner) (row, error) {
		var x row
		return x, r.Scan(&x.repo, &x.kind, &x.open, &x.n)
	}, "SELECT repo_id, kind, state = 'open', COUNT(*) FROM items WHERE ? = 0 OR repo_id = ? GROUP BY 1, 2, 3", repo, repo)
	m := map[int64]Count{}
	for _, x := range rows {
		c := m[x.repo]
		switch {
		case x.kind == "issue" && x.open:
			c.Issues = x.n
		case x.kind == "issue":
			c.IssuesDone = x.n
		case x.open:
			c.Pulls = x.n
		default:
			c.PullsDone = x.n
		}
		m[x.repo] = c
	}
	return m, err
}

// Count is called by the tabs of every repository page.
func (s *Server) Count(repo int64) (Count, error) {
	m, err := s.counts(repo)
	return m[repo], err
}

func (s *Server) replies(repo int64) (map[int64]int, error) {
	type row struct {
		item int64
		n    int
	}
	rows, err := store.List(s.DB, func(r store.Scanner) (row, error) {
		var x row
		return x, r.Scan(&x.item, &x.n)
	}, "SELECT c.item_id, COUNT(*) FROM comments c JOIN items i ON i.id = c.item_id WHERE i.repo_id = ? GROUP BY 1", repo)
	m := map[int64]int{}
	for _, x := range rows {
		m[x.item] = x.n
	}
	return m, err
}

func (s *Server) latestRelease(repo int64) *store.Release {
	var r store.Release
	if s.DB.QueryRow("SELECT tag, title, created_at FROM releases WHERE repo_id = ? ORDER BY id DESC LIMIT 1", repo).Scan(&r.Tag, &r.Title, &r.CreatedAt) != nil {
		return nil
	}
	return &r
}

type treeInfo struct {
	Last    map[string]gitx.Commit
	Commits int64
}

// treeCache keeps what is slow to find. A commit never changes, so nothing in it expires.
type treeCache struct {
	mu sync.Mutex
	m  map[string]treeInfo
}

func (s *Server) treeInfo(ctx context.Context, git gitx.Repo, sha, dir string, entries []gitx.Entry) treeInfo {
	key := string(git) + "\x00" + sha + "\x00" + dir
	s.seen.mu.Lock()
	info, ok := s.seen.m[key]
	s.seen.mu.Unlock()
	if ok {
		return info
	}
	var err error
	if info.Last, err = git.LastCommits(ctx, sha, dir, entries); err == nil && dir == "" {
		info.Commits, err = git.CountCommits(ctx, sha)
	}
	if err != nil { // the page is still useful without it
		if ctx.Err() == nil {
			slog.Warn("last commits", "err", err)
		}
		return info
	}
	s.seen.mu.Lock()
	if len(s.seen.m) >= 200 || s.seen.m == nil {
		s.seen.m = map[string]treeInfo{}
	}
	s.seen.m[key] = info
	s.seen.mu.Unlock()
	return info
}

// preview shows a comment before it is sent, with the same safe Markdown.
func preview(c *Ctx) error {
	c.W.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err := io.WriteString(c.W, string(markdown(c.R.FormValue("body"), "", "")))
	return err
}
