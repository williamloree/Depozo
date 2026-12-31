package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/store"
)

func (s *Server) itemsPage(c *Ctx, kind string) error {
	open := c.R.URL.Query().Get("state") != "closed"
	items, err := s.DB.Items(c.Repo.ID, kind, open)
	if err != nil {
		return err
	}
	replies, err := s.replies(c.Repo.ID)
	if err != nil {
		return err
	}
	title := map[string]string{"issue": "Issues", "pull": "Pull requests"}[kind]
	return s.ok(c, "items.html", title, map[string]any{"Tab": kind, "Kind": kind, "Items": items, "Open": open, "Runs": s.runStates(c.Repo.ID), "Replies": replies})
}

func (s *Server) newItemPage(c *Ctx, kind string) error {
	data := map[string]any{"Tab": kind, "Kind": kind, "Source": c.Form("source")}
	title := "New issue"
	if kind == "pull" {
		title = "New pull request"
		branches, err := s.git(c.Repo.ID).Branches(c.Context())
		if err != nil {
			return err
		}
		data["Branches"] = branches
	}
	return s.ok(c, "item_new.html", title, data)
}

func checkText(title, body string) error {
	if title == "" || len(title) > 250 {
		return fail(400, "The title is missing or too long")
	}
	if len(body) > 100_000 {
		return fail(400, "The text is too long")
	}
	return nil
}

// createItem gives issues and pull requests their number from one sequence.
func (s *Server) createItem(repo store.Repo, author *store.User, kind, title, body string, more func(tx *sql.Tx, id int64) error) (store.Item, error) {
	if err := checkText(title, body); err != nil {
		return store.Item{}, err
	}
	var number int64
	err := s.DB.Tx(func(tx *sql.Tx) error {
		if err := tx.QueryRow("SELECT COALESCE(MAX(number), 0) + 1 FROM items WHERE repo_id = ?", repo.ID).Scan(&number); err != nil {
			return err
		}
		res, err := tx.Exec("INSERT INTO items(repo_id, number, kind, title, body, author_id, created_at) VALUES (?,?,?,?,?,?,?)", repo.ID, number, kind, title, body, author.ID, store.Now())
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		return more(tx, id)
	})
	if err != nil {
		return store.Item{}, err
	}
	return s.DB.Item(repo.ID, number, kind)
}

func (s *Server) createIssue(repo store.Repo, u *store.User, title, body string) (store.Item, error) {
	return s.createItem(repo, u, "issue", title, body, func(*sql.Tx, int64) error { return nil })
}

func (s *Server) newIssue(c *Ctx) error {
	it, err := s.createIssue(c.Repo, c.U, c.Form("title"), c.Form("body"))
	if err != nil {
		return err
	}
	return c.Go(fmt.Sprintf("/%s/issues/%d", c.Repo.Name, it.Number))
}

func (s *Server) createPull(ctx context.Context, repo store.Repo, u *store.User, source, target, title, body string) (store.Item, error) {
	none := store.Item{}
	if source == target {
		return none, fail(400, "Choose two different branches")
	}
	defer s.writing(repo.ID)()
	git := s.git(repo.ID)
	head, err := git.Branch(ctx, source)
	if err != nil {
		return none, fail(400, "The branch %s does not exist on the server: push it first", source)
	}
	to, err := git.Branch(ctx, target)
	if err != nil {
		return none, fail(400, "The branch %s does not exist on the server: push it first", target)
	}
	base, err := git.MergeBase(ctx, to, head)
	if err != nil {
		return none, fail(400, "These branches have no common history")
	}
	if base == head {
		return none, fail(400, "There is nothing to merge: %s has no new commit", source)
	}
	it, err := s.createItem(repo, u, "pull", title, body, func(tx *sql.Tx, id int64) error {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM pulls p JOIN items i ON i.id = p.item_id WHERE i.repo_id = ? AND i.state = 'open' AND p.source = ? AND p.target = ?", repo.ID, source, target).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fail(409, "A pull request is already open for these branches")
		}
		_, err := tx.Exec("INSERT INTO pulls(item_id, source, target, head, base) VALUES (?,?,?,?,?)", id, source, target, head, base)
		return err
	})
	if err != nil {
		return none, err
	}
	defer s.follow(ctx, repo)
	return it, git.KeepPull(ctx, fmt.Sprint(it.Number), head)
}

func (s *Server) newPull(c *Ctx) error {
	it, err := s.createPull(c.Context(), c.Repo, c.U, c.Form("source"), c.Form("target"), c.Form("title"), c.Form("body"))
	if err != nil {
		return err
	}
	return c.Go(itemPath(c.Repo, it))
}

func itemPath(r store.Repo, it store.Item) string {
	return fmt.Sprintf("/%s/%ss/%d", r.Name, it.Kind, it.Number)
}

// updatePulls follows a moved branch: new head commits, and pull requests merged from someone's computer.
func (s *Server) updatePulls(ctx context.Context, repo store.Repo, branch string, after map[string]string) error {
	pulls, err := s.DB.OpenPulls(repo.ID, branch)
	if err != nil {
		return err
	}
	git := s.git(repo.ID)
	for _, p := range pulls {
		head, target := p.Head, after[p.Target]
		if p.Source == branch {
			head = after[branch]
			if err := git.KeepPull(ctx, fmt.Sprint(p.Number), head); err != nil {
				return err
			}
			if _, err := s.DB.Exec("UPDATE pulls SET head = ? WHERE item_id = ?", head, p.ID); err != nil {
				return err
			}
		}
		if target == "" {
			continue
		}
		if git.IsAncestor(ctx, head, target) {
			if err := s.markMerged(p, p.Base, target); err != nil {
				return err
			}
			continue
		}
		if base, err := git.MergeBase(ctx, target, head); err == nil {
			if _, err := s.DB.Exec("UPDATE pulls SET base = ? WHERE item_id = ?", base, p.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) markMerged(p store.Item, base, sha string) error {
	return s.DB.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE items SET state = 'merged' WHERE id = ?", p.ID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE pulls SET merged = ?, base = ? WHERE item_id = ?", sha, base, p.ID)
		return err
	})
}

type mergeState struct {
	Blocks    []string   `json:"blocks"` // English sentences, empty when the merge may go on
	Conflicts []string   `json:"conflicts"`
	Approvals []string   `json:"approvals"`
	Run       *store.Run `json:"run"`
	target    string
}

// mergeable decides alone whether a pull request may be merged now.
func (s *Server) mergeable(ctx context.Context, repo store.Repo, p store.Item) (mergeState, error) {
	m := mergeState{Blocks: []string{}, Conflicts: []string{}}
	var err error
	m.Approvals, err = store.List(s.DB, func(r store.Scanner) (n string, err error) { return n, r.Scan(&n) },
		"SELECT u.name FROM approvals a JOIN users u ON u.id = a.user_id WHERE a.item_id = ? AND a.sha = ? AND u.disabled_at IS NULL", p.ID, p.Head)
	if err != nil {
		return m, err
	}
	m.Run = s.runOf(repo.ID, p.Head)
	if p.State != "open" {
		m.Blocks = append(m.Blocks, "This pull request is not open")
		return m, nil
	}
	git := s.git(repo.ID)
	if m.target, err = git.Branch(ctx, p.Target); err != nil {
		m.Blocks = append(m.Blocks, "The target branch no longer exists")
		return m, nil
	}
	_, files, err := git.TryMerge(ctx, m.target, p.Head)
	if err != nil {
		return m, err
	}
	if len(files) > 0 {
		m.Conflicts = files
		m.Blocks = append(m.Blocks, "The branches conflict: merge the target branch on your computer, then push")
	}
	if repo.Protected && p.Target == repo.Branch {
		if repo.CI && (m.Run == nil || m.Run.State != "passed") {
			m.Blocks = append(m.Blocks, "CI must pass on the last commit")
		}
		if repo.RequireApproval && len(m.Approvals) == 0 {
			m.Blocks = append(m.Blocks, "Someone else must approve the last commit")
		}
	}
	return m, nil
}

type lineView struct {
	gitx.DiffLine
	Side     string
	Num      int
	Comments []store.Comment
	Form     bool
}

type fileView struct {
	gitx.DiffFile
	Rows []lineView
}

// place attaches each comment to its line, and marks as outdated those whose line changed.
func place(files []gitx.DiffFile, comments []store.Comment, form [3]string) ([]fileView, []store.Comment) {
	views := make([]fileView, len(files))
	var talk []store.Comment
	at := map[string]*lineView{}
	for i, f := range files {
		views[i] = fileView{DiffFile: f, Rows: make([]lineView, len(f.Lines))}
		for j, l := range f.Lines {
			v := lineView{DiffLine: l, Side: "new", Num: l.New}
			if l.Kind == "-" {
				v.Side, v.Num = "old", l.Old
			}
			v.Form = l.Kind != "@" && form == [3]string{f.Path, v.Side, strconv.Itoa(v.Num)}
			views[i].Rows[j] = v
			if l.Kind != "@" {
				at[f.Path+"\x00"+v.Side+strconv.Itoa(v.Num)] = &views[i].Rows[j]
			}
		}
	}
	for _, c := range comments {
		if c.Path != "" {
			if v := at[c.Path+"\x00"+c.Side+strconv.Itoa(c.Line)]; v != nil && v.Text == c.LineText {
				v.Comments = append(v.Comments, c)
			} else {
				c.Outdated = true
			}
		}
		talk = append(talk, c)
	}
	return views, talk
}

func (s *Server) itemPage(c *Ctx, kind string) error {
	it, err := s.DB.Item(c.Repo.ID, c.Int("n"), kind)
	if err != nil {
		return err
	}
	comments, err := s.DB.Comments(it.ID)
	if err != nil {
		return err
	}
	data := map[string]any{"Tab": kind, "Item": it, "Talk": comments, "CanEdit": c.CanWrite() || it.AuthorID == c.U.ID, "Editing": c.R.URL.Query().Has("edit")}
	if kind == "pull" {
		git, ctx := s.git(c.Repo.ID), c.Context()
		m, err := s.mergeable(ctx, c.Repo, it)
		if err != nil {
			return err
		}
		files, cut, err := git.Diff(ctx, it.Base, it.Head)
		if err != nil {
			return err
		}
		if data["Commits"], err = git.Log(ctx, it.Base+".."+it.Head, 0, 100); err != nil {
			return err
		}
		q := c.R.URL.Query()
		data["Files"], data["Talk"] = place(files, comments, [3]string{q.Get("path"), q.Get("side"), q.Get("line")})
		data["Cut"], data["Merge"] = cut, m
		view := q.Get("tab")
		if q.Get("path") != "" {
			view = "files"
		}
		data["View"] = view
	}
	return s.ok(c, "item.html", it.Title, data)
}

func (s *Server) comment(ctx context.Context, repo store.Repo, u *store.User, n int64, body, path, side string, line int) (store.Item, error) {
	it, err := s.DB.Item(repo.ID, n, "")
	if err != nil {
		return it, err
	}
	if body == "" || len(body) > 100_000 {
		return it, fail(400, "The comment is empty or too long")
	}
	text := ""
	if path != "" {
		if it.Kind != "pull" {
			return it, fail(400, "Only pull requests have lines to comment on")
		}
		files, _, err := s.git(repo.ID).Diff(ctx, it.Base, it.Head)
		if err != nil {
			return it, err
		}
		found := false
		views, _ := place(files, nil, [3]string{path, side, strconv.Itoa(line)})
		for _, f := range views {
			for _, r := range f.Rows {
				if r.Form {
					text, found = r.Text, true
				}
			}
		}
		if !found {
			return it, fail(409, "This line is no longer part of the changes")
		}
	}
	_, err = s.DB.Exec("INSERT INTO comments(item_id, author_id, body, path, side, line, line_text, created_at) VALUES (?,?,?,?,?,?,?,?)", it.ID, u.ID, body, path, side, line, text, store.Now())
	return it, err
}

func (s *Server) addComment(c *Ctx) error {
	line, _ := strconv.Atoi(c.Form("line"))
	path := c.R.FormValue("path")
	it, err := s.comment(c.Context(), c.Repo, c.U, c.Int("n"), c.Form("body"), path, c.Form("side"), line)
	if err != nil {
		return err
	}
	anchor := "#end"
	if path != "" {
		anchor = "?tab=files#" + fileID(path)
	}
	return c.Go(itemPath(c.Repo, it) + anchor)
}

func (s *Server) changeState(ctx context.Context, repo store.Repo, u *store.User, lv auth.Level, n int64, open bool) (store.Item, error) {
	defer s.follow(ctx, repo)
	it, err := s.DB.Item(repo.ID, n, "")
	if err != nil {
		return it, err
	}
	if lv < auth.Write && it.AuthorID != u.ID {
		return it, fail(403, "You do not have the right to do this")
	}
	if it.State == "merged" {
		return it, fail(400, "This pull request is already merged")
	}
	if !open {
		_, err = s.DB.Exec("UPDATE items SET state = 'closed' WHERE id = ? AND state = 'open'", it.ID)
		return it, err
	}
	if it.Kind == "issue" {
		_, err = s.DB.Exec("UPDATE items SET state = 'open' WHERE id = ? AND state = 'closed'", it.ID)
		return it, err
	}
	if it.State == "open" {
		return it, nil
	}
	defer s.writing(repo.ID)()
	after, err := s.git(repo.ID).BranchMap(ctx)
	if err != nil {
		return it, err
	}
	if after[it.Source] == "" || after[it.Target] == "" {
		return it, fail(400, "The branch of this pull request no longer exists")
	}
	err = s.DB.Tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT COUNT(*) FROM pulls p JOIN items i ON i.id = p.item_id WHERE i.repo_id = ? AND i.state = 'open' AND p.source = ? AND p.target = ?", repo.ID, it.Source, it.Target).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fail(409, "A pull request is already open for these branches")
		}
		_, err := tx.Exec("UPDATE items SET state = 'open' WHERE id = ?", it.ID)
		return err
	})
	if err != nil {
		return it, err
	}
	return it, s.updatePulls(ctx, repo, it.Source, after)
}

func (s *Server) setState(c *Ctx) error {
	it, err := s.changeState(c.Context(), c.Repo, c.U, c.Lv, c.Int("n"), c.Form("open") != "")
	if err != nil {
		return err
	}
	return c.Go(itemPath(c.Repo, it))
}

func (s *Server) editItem(c *Ctx) error {
	it, err := s.DB.Item(c.Repo.ID, c.Int("n"), "")
	if err != nil {
		return err
	}
	if !c.CanWrite() && it.AuthorID != c.U.ID {
		return fail(403, "You do not have the right to do this")
	}
	if err := checkText(c.Form("title"), c.Form("body")); err != nil {
		return err
	}
	if _, err := s.DB.Exec("UPDATE items SET title = ?, body = ? WHERE id = ?", c.Form("title"), c.Form("body"), it.ID); err != nil {
		return err
	}
	return c.Go(itemPath(c.Repo, it))
}

// approvePull counts for the commit the reader has seen, never for a newer one.
func (s *Server) approvePull(repo store.Repo, u *store.User, n int64, sha string) (store.Item, error) {
	it, err := s.DB.Item(repo.ID, n, "pull")
	if err != nil {
		return it, err
	}
	if it.State != "open" {
		return it, fail(400, "This pull request is not open")
	}
	if it.AuthorID == u.ID {
		return it, fail(403, "You cannot approve your own pull request")
	}
	if it.Head != sha {
		return it, gitx.ErrMoved
	}
	_, err = s.DB.Exec("INSERT OR IGNORE INTO approvals(item_id, user_id, sha) VALUES (?,?,?)", it.ID, u.ID, sha)
	return it, err
}

func (s *Server) approve(c *Ctx) error {
	it, err := s.approvePull(c.Repo, c.U, c.Int("n"), c.Form("sha"))
	if err != nil {
		return err
	}
	return c.Go(itemPath(c.Repo, it))
}

func (s *Server) mergePull(ctx context.Context, repo store.Repo, u *store.User, n int64, sha string, squash bool) (store.Item, error) {
	ctx = context.WithoutCancel(ctx) // a closed browser must not stop a merge halfway
	defer s.writing(repo.ID)()
	repo, err := s.DB.RepoByID(repo.ID)
	if err != nil {
		return store.Item{}, err
	}
	it, err := s.DB.Item(repo.ID, n, "pull")
	if err != nil {
		return it, err
	}
	if it.Head != sha {
		return it, gitx.ErrMoved
	}
	m, err := s.mergeable(ctx, repo, it)
	if err != nil {
		return it, err
	}
	if len(m.Blocks) > 0 {
		return it, fail(409, m.Blocks[0])
	}
	git := s.git(repo.ID)
	before, err := git.BranchMap(ctx)
	if err != nil {
		return it, err
	}
	msg := fmt.Sprintf("Merge %s (#%d)\n\n%s\n", it.Source, it.Number, it.Title)
	if squash {
		msg = strings.TrimSpace(fmt.Sprintf("%s (#%d)\n\n%s", it.Title, it.Number, it.Body)) + "\n"
	}
	merged, err := git.Merge(ctx, gitx.Merge{Branch: it.Target, Target: m.target, Head: it.Head, Message: msg, Squash: squash, Author: it.Author, Committer: u.Name, Mail: s.base.Hostname()})
	if errors.Is(err, gitx.ErrConflict) {
		return it, fail(409, "The branches conflict: merge the target branch on your computer, then push")
	} else if err != nil {
		return it, err
	}
	if err := s.markMerged(it, it.Base, merged); err != nil {
		return it, err
	}
	s.pushed(ctx, repo, before)
	it.State, it.Merged = "merged", merged
	return it, nil
}

func (s *Server) merge(c *Ctx) error {
	it, err := s.mergePull(c.Context(), c.Repo, c.U, c.Int("n"), c.Form("sha"), c.Form("squash") != "")
	if err != nil {
		return err
	}
	return c.Go(itemPath(c.Repo, it))
}
