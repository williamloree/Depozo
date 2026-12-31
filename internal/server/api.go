package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/ci"
	"github.com/williamloree/depozo/internal/store"
	"github.com/williamloree/depozo/internal/tools"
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
		{"POST /api/v1/apps", owner, false, fields(s.newApp)},
		{"GET /api/v1/server", owner, false, s.apiServer},
		{"POST /api/v1/mcp", member, false, s.mcp},
		{"GET /api/v1/mcp", member, false, s.mcp},
		{"GET " + r + "/services", read, false, s.apiServices},
		{"POST " + r + "/services/{env}/deploy", write, false, fields(s.withEnv(s.deployNow))},
		{"POST " + r + "/services/{env}/power", write, false, fields(s.withEnv(s.power))},
		{"GET " + r + "/services/{env}/logs", write, false, s.withEnv(s.envLogs)},
		{"GET " + r + "/services/{env}/schedules", admin, false, s.withEnv(s.apiSchedules)},
		{"POST " + r + "/services/{env}/schedules", admin, false, fields(s.withEnv(s.saveTask))},
		{"GET /api/v1/backup", owner, false, s.fullBackup},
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
	Squash, Open, Bare                                  bool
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
	return answer(c)(s.createProject(c.Context(), c.U, in.Name, in.Description, !in.Bare))
}

func (s *Server) apiImport(c *Ctx) error {
	in, err := c.input()
	if err != nil {
		return err
	}
	return answer(c)(s.importInto(c.Context(), c.U, in.Name, in.Address, in.Token))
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

// fields lets a handler made for a form read the same names from JSON.
func fields(do func(*Ctx) error) func(*Ctx) error {
	return func(c *Ctx) error {
		in := map[string]string{}
		if err := json.NewDecoder(c.R.Body).Decode(&in); err != nil {
			return fail(400, "The request is not valid JSON")
		}
		c.R.Form = url.Values{}
		for k, v := range in {
			c.R.Form.Set(k, v)
		}
		return do(c)
	}
}

type serviceInfo struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	URL    string `json:"url"`
	Branch string `json:"branch,omitempty"`
	Image  string `json:"image,omitempty"`
	Commit string `json:"commit,omitempty"`
	At     int64  `json:"last_deployment,omitempty"`
}

func (s *Server) apiServices(c *Ctx) error {
	envs, err := s.Envs(c.Repo.ID)
	if err != nil {
		return err
	}
	s.watch(c.Context(), envs)
	out := make([]serviceInfo, len(envs))
	for i, v := range envs {
		out[i] = serviceInfo{Name: v.Name, State: v.State, URL: v.URL, Branch: v.Branch}
		if v.Kind == "image" {
			out[i].Image = v.Source
		}
		if v.Live != nil {
			out[i].Commit = v.Live.SHA
		}
		if v.Last != nil {
			out[i].At = v.Last.CreatedAt
		}
	}
	return c.JSON(out)
}

func (s *Server) apiSchedules(c *Ctx, e store.Env) error {
	list, err := store.List(s.DB, store.ScanTask, store.TaskQuery+"WHERE t.env_id = ? ORDER BY t.id", e.ID)
	if err != nil {
		return err
	}
	out := make([]map[string]any, len(list))
	for i, t := range list {
		out[i] = map[string]any{"name": t.Name, "command": t.Command, "cron": t.Cron, "container": t.Service, "enabled": t.Enabled, "next": t.NextAt}
	}
	return c.JSON(out)
}

func (s *Server) apiServer(c *Ctx) error {
	m, _ := ci.ReadMachine(s.Data)
	out := map[string]any{"version": s.Version, "memory_used": m.MemoryUsed, "memory_total": m.MemoryTotal, "disk_used": m.DiskUsed, "disk_total": m.DiskTotal, "uptime_seconds": m.Uptime, "load": m.Load}
	if points, err := s.Deploys.Points(0, store.Now()-600, 60); err == nil && len(points) > 0 {
		out["cpu_percent"] = points[len(points)-1].CPU
	}
	return c.JSON(out)
}

// reply keeps the answer of a request that never leaves this program.
type reply struct {
	bytes.Buffer
	code int
	head http.Header
}

func (r *reply) Header() http.Header { return r.head }
func (r *reply) WriteHeader(n int)   { r.code = n }

// mcp gives the tools of the command line to assistants that connect by address. Each tool goes through the API
// with the key of the request, so it can do what its owner can, and nothing more.
func (s *Server) mcp(c *Ctx) error {
	key := c.R.Header.Get("Authorization")
	do := func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
		r, err := http.NewRequestWithContext(ctx, method, s.URL+"/api/v1"+path, body)
		if err != nil {
			return nil, err
		}
		r.Header.Set("Authorization", key)
		if r.Body == nil {
			r.Body = http.NoBody
		}
		w := &reply{code: 200, head: http.Header{}}
		s.ServeHTTP(w, r)
		res := &http.Response{StatusCode: w.code, Status: strconv.Itoa(w.code), Header: w.head, Body: io.NopCloser(&w.Buffer)}
		if w.code != 200 {
			return nil, tools.Error(res)
		}
		return res, nil
	}
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return tools.New(s.Version, do) },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: true}).ServeHTTP(c.W, c.R)
	return nil
}
