package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/backup"
)

func (s *Server) apiRoutes() []route {
	const r = "/api/v1/repos/{repo}"
	return []route{
		{"POST /api/v1/login", public, false, s.apiLogin},
		{"POST /api/v1/logout", member, false, s.apiLogout},
		{"GET /api/v1/me", member, false, func(c *Ctx) error { return c.JSON(c.U) }},
		{"GET /api/v1/repos", member, false, func(c *Ctx) error { return answer(c)(s.repos(c.U)) }},
		{"POST /api/v1/repos", member, false, s.apiNewRepo},
		{"POST /api/v1/import", member, false, s.apiImport},
		{"GET /api/v1/backup", owner, false, s.apiBackup},
		{"GET " + r, read, false, func(c *Ctx) error { return c.JSON(c.Repo) }},
		{"GET " + r + "/file", read, false, s.apiFile},
		{"GET " + r + "/issues", read, false, func(c *Ctx) error { return answer(c)(s.DB.Items(c.Repo.ID, "issue", c.Form("state") != "closed")) }},
		{"POST " + r + "/issues", read, false, s.apiNewIssue},
		{"GET " + r + "/pulls", read, false, func(c *Ctx) error { return answer(c)(s.DB.Items(c.Repo.ID, "pull", c.Form("state") != "closed")) }},
		{"POST " + r + "/pulls", write, false, s.apiNewPull},
		{"GET " + r + "/items/{n}", read, false, s.apiItem},
		{"POST " + r + "/items/{n}/comments", read, false, s.apiComment},
		{"POST " + r + "/items/{n}/state", read, false, s.apiState},
		{"POST " + r + "/pulls/{n}/approve", write, false, s.apiApprove},
		{"POST " + r + "/pulls/{n}/merge", write, false, s.apiMerge},
		{"GET " + r + "/runs", read, false, func(c *Ctx) error { return answer(c)(s.runs(c.Repo.ID, c.Form("branch"), 30)) }},
		{"GET " + r + "/runs/{id}/log", read, false, s.runLog},
		{"GET " + r + "/releases", read, false, func(c *Ctx) error { return answer(c)(s.DB.Releases(c.Repo.ID)) }},
		{"POST " + r + "/releases", write, false, s.apiNewRelease},
		{"PUT " + r + "/releases/{tag}/{file}", write, true, s.apiAsset},
	}
}

func answer(c *Ctx) func(any, error) error {
	return func(v any, err error) error {
		if err != nil {
			return err
		}
		return c.JSON(v)
	}
}

// input is every field an API request may carry.
type input struct {
	Name, Password, Device, Description, Address, Token string
	Title, Body, Source, Target, SHA, Path, Side        string
	Tag, Notes                                          string
	Line                                                int
	Squash, Open                                        bool
}

func (c *Ctx) input() (in input, err error) {
	if err := json.NewDecoder(c.R.Body).Decode(&in); err != nil {
		return in, fail(400, "The request is not valid JSON")
	}
	return in, nil
}

func (s *Server) apiLogin(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	id, err := s.checkLogin(c.R, in.Name, in.Password)
	if err != nil {
		return err
	}
	key, err := s.createKey(id, in.Device)
	if err != nil {
		return err
	}
	return c.JSON(map[string]string{"key": key})
}

func (s *Server) apiLogout(c *Ctx) error {
	_, err := s.DB.Exec("DELETE FROM tokens WHERE hash = ?", auth.Hash(c.R.Header.Get("Authorization")[len("Bearer "):]))
	if err != nil {
		return err
	}
	return c.JSON(map[string]bool{"ok": true})
}

func (s *Server) apiNewRepo(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.createRepo(c.Context(), c.U, in.Name, in.Description))
}

func (s *Server) apiImport(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.importInto(c.Context(), c.U, in.Name, in.Address, in.Token))
}

// apiBackup prepares the whole file before sending it, so that a slow download never blocks pushes.
func (s *Server) apiBackup(c *Ctx) error {
	for i := 0; !s.gate.TryLock(); i++ {
		if i > 300 {
			return fail(503, "A push or an upload is still running, try again later")
		}
		time.Sleep(100 * time.Millisecond)
	}
	f, err := os.CreateTemp(s.Data, "backup-*.tmp")
	if err == nil {
		err = backup.Write(f, s.DB, s.Data)
	}
	s.gate.Unlock()
	if f != nil {
		defer os.Remove(f.Name())
		defer f.Close()
	}
	if err != nil {
		return err
	}
	n, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", "application/gzip")
	c.W.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	io.Copy(c.W, f)
	return nil
}

func (s *Server) apiFile(c *Ctx) error {
	git, ref := s.git(c.Repo.ID), c.Form("ref")
	if ref == "" {
		ref = c.Repo.Branch
	}
	sha, err := git.Resolve(c.Context(), ref)
	if err != nil {
		return err
	}
	path := c.R.FormValue("path")
	if text, n, err := git.Blob(c.Context(), sha, path, maxShown); err == nil {
		if n > maxShown || !utf8.ValidString(text) {
			return fail(413, "This file is binary or too big")
		}
		return c.JSON(map[string]any{"path": path, "text": text})
	}
	entries, err := git.Tree(c.Context(), sha, path)
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		if e.Dir() {
			e.Name += "/"
		}
		names = append(names, e.Name)
	}
	return c.JSON(map[string]any{"path": path, "entries": names})
}

func (s *Server) apiNewIssue(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.createIssue(c.Repo, c.U, in.Title, in.Body))
}

func (s *Server) apiNewPull(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	if in.Target == "" {
		in.Target = c.Repo.Branch
	}
	return answer(c)(s.createPull(c.Context(), c.Repo, c.U, in.Source, in.Target, in.Title, in.Body))
}

func (s *Server) apiItem(c *Ctx) error {
	it, err := s.DB.Item(c.Repo.ID, c.Int("n"), c.Form("kind"))
	if err != nil {
		return err
	}
	comments, err := s.DB.Comments(it.ID)
	if err != nil {
		return err
	}
	out := map[string]any{"item": it, "comments": comments}
	if it.Kind == "pull" {
		if out["merge"], err = s.mergeable(c.Context(), c.Repo, it); err != nil {
			return err
		}
		if c.Form("diff") != "" {
			files, cut, err := s.git(c.Repo.ID).Diff(c.Context(), it.Base, it.Head)
			if err != nil {
				return err
			}
			out["files"], out["truncated"] = files, cut
		}
	}
	return c.JSON(out)
}

func (s *Server) apiComment(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.comment(c.Context(), c.Repo, c.U, c.Int("n"), in.Body, in.Path, in.Side, in.Line))
}

func (s *Server) apiState(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.changeState(c.Context(), c.Repo, c.U, c.Lv, c.Int("n"), in.Open))
}

func (s *Server) apiApprove(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.approvePull(c.Repo, c.U, c.Int("n"), in.SHA))
}

func (s *Server) apiMerge(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.mergePull(c.Context(), c.Repo, c.U, c.Int("n"), in.SHA, in.Squash))
}

func (s *Server) apiNewRelease(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	if _, err := s.createRelease(c.Context(), c.Repo, in.Tag, in.Title, in.Notes); err != nil {
		return err
	}
	return c.JSON(map[string]string{"tag": in.Tag})
}

func (s *Server) apiAsset(c *Ctx) error {
	id, err := s.releaseID(c.Repo.ID, c.R.PathValue("tag"))
	if err != nil {
		return err
	}
	if err := s.addAsset(c.Repo, id, c.R.PathValue("file"), http.MaxBytesReader(c.W, c.R.Body, maxAsset)); err != nil {
		return err
	}
	return c.JSON(map[string]bool{"ok": true})
}
