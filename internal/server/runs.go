package server

import (
	"io"
	"net/http"
	"os"
	"strconv"

	"github.com/williamloree/depozo/internal/store"
)

// runOf returns the last run of a commit, or nil.
func (s *Server) runOf(repo int64, sha string) *store.Run {
	r, err := store.ScanRun(s.DB.QueryRow(store.RunQuery+"WHERE repo_id = ? AND sha = ? ORDER BY id DESC LIMIT 1", repo, sha))
	if err != nil {
		return nil
	}
	return &r
}

// runStates maps recent commits to their run, for lists.
func (s *Server) runStates(repo int64) map[string]store.Run {
	m := map[string]store.Run{}
	runs, _ := s.runs(repo, "", 500)
	for _, r := range runs {
		if _, ok := m[r.SHA]; !ok {
			m[r.SHA] = r
		}
	}
	return m
}

func (s *Server) runs(repo int64, branch string, n int) ([]store.Run, error) {
	return store.List(s.DB, store.ScanRun, store.RunQuery+"WHERE repo_id = ? AND (? = '' OR branch = ?) ORDER BY id DESC LIMIT ?", repo, branch, branch, n)
}

func (s *Server) run(c *Ctx) (store.Run, error) {
	return store.ScanRun(s.DB.QueryRow(store.RunQuery+"WHERE repo_id = ? AND id = ?", c.Repo.ID, c.Int("id")))
}

func (s *Server) runsPage(c *Ctx) error {
	runs, err := s.runs(c.Repo.ID, "", 100)
	if err != nil {
		return err
	}
	return s.ok(c, "runs.html", "CI", map[string]any{"Tab": "ci", "Runs": runs})
}

func (s *Server) runPage(c *Ctx) error {
	run, err := s.run(c)
	if err != nil {
		return err
	}
	log, err := os.ReadFile(s.CI.LogPath(run.ID))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return s.ok(c, "run.html", "CI", map[string]any{"Tab": "ci", "Run": run, "Log": string(log), "From": len(log), "Steps": splitLog(string(log), run)})
}

// runLog sends what was written after ?from=, with the state in a header.
func (s *Server) runLog(c *Ctx) error {
	run, err := s.run(c)
	if err != nil {
		return err
	}
	return sendLog(c, s.CI.LogPath(run.ID), run.State)
}

func sendLog(c *Ctx, file, state string) error {
	h := c.W.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Run-State", state)
	f, err := os.Open(file)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	defer f.Close()
	from, _ := strconv.ParseInt(c.R.URL.Query().Get("from"), 10, 64)
	if _, err := f.Seek(max(0, from), io.SeekStart); err != nil {
		return err
	}
	c.W.WriteHeader(http.StatusOK)
	io.Copy(c.W, f)
	return nil
}

func (s *Server) rerun(c *Ctx) error {
	run, err := s.run(c)
	if err != nil {
		return err
	}
	if !c.Repo.CI {
		return fail(400, "CI is off for this repository")
	}
	// Only the tip may run again: an old commit must not be deployed over a newer one.
	if tip, err := s.git(c.Repo.ID).Branch(c.Context(), run.Branch); err != nil || tip != run.SHA {
		return fail(409, "The branch has newer commits, or is gone")
	}
	if _, err := s.CI.Queue(c.Context(), c.Repo, run.Branch, run.SHA); err != nil {
		return err
	}
	return c.Go("/" + c.Repo.Name + "/ci")
}

func (s *Server) cancelRun(c *Ctx) error {
	run, err := s.run(c)
	if err != nil {
		return err
	}
	s.CI.Cancel(run.ID)
	return c.Go("/" + c.Repo.Name + "/ci/" + strconv.FormatInt(run.ID, 10))
}
