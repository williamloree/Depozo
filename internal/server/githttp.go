package server

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

const maxPush = 4 << 30

// gitAccess answers the request itself when access is refused.
func (s *Server) gitAccess(w http.ResponseWriter, r *http.Request, want auth.Level) (store.Repo, *store.User, bool) {
	_, key, _ := r.BasicAuth()
	u := s.keyUser(key)
	if u == nil {
		w.Header().Set("WWW-Authenticate", `Basic realm="Depozo"`)
		http.Error(w, "Depozo: sign in with an access key as password", 401)
		return store.Repo{}, nil, false
	}
	repo, err := s.DB.Repo(strings.TrimSuffix(r.PathValue("repo"), ".git"))
	lv := auth.None
	if err == nil {
		lv = auth.LevelOf(s.DB, repo, u)
	}
	if lv == auth.None || !repo.Code {
		http.Error(w, "Depozo: repository not found", 404)
		return repo, u, false
	}
	if lv < want {
		http.Error(w, "Depozo: you can only read this repository", 403)
		return repo, u, false
	}
	return repo, u, true
}

func (s *Server) gitRefs(w http.ResponseWriter, r *http.Request) {
	service, want := "upload-pack", auth.Read
	switch r.URL.Query().Get("service") {
	case "git-upload-pack":
	case "git-receive-pack":
		service, want = "receive-pack", auth.Write
	default:
		http.Error(w, "Depozo: a recent git client is needed", 403)
		return
	}
	repo, _, ok := s.gitAccess(w, r, want)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/x-git-"+service+"-advertisement")
	w.Header().Set("Cache-Control", "no-store")
	line := "# service=git-" + service + "\n"
	fmt.Fprintf(w, "%04x%s0000", len(line)+4, line)
	c := s.git(repo.ID).Command(r.Context(), service, "--stateless-rpc", "--http-backend-info-refs", ".")
	c.Dir = string(s.git(repo.ID))
	c.Env = append(c.Env, "GIT_PROTOCOL="+protocol(r))
	c.Stdout = w
	if err := c.Run(); err != nil && r.Context().Err() == nil {
		slog.Error("git refs", "repo", repo.Name, "err", err)
	}
}

func protocol(r *http.Request) string {
	if p := r.Header.Get("Git-Protocol"); p == "version=2" || p == "version=1" {
		return p
	}
	return ""
}

func (s *Server) gitFetch(w http.ResponseWriter, r *http.Request) {
	if repo, _, ok := s.gitAccess(w, r, auth.Read); ok {
		s.rpc(r.Context(), w, r, repo, "upload-pack", 64<<20)
	}
}

func (s *Server) gitPush(w http.ResponseWriter, r *http.Request) {
	repo, _, ok := s.gitAccess(w, r, auth.Write)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Hour)
	defer cancel()
	defer s.writing(repo.ID)()
	git := s.git(repo.ID)
	before, err := git.BranchMap(ctx)
	if err != nil {
		http.Error(w, "Depozo: repository is not readable", 500)
		return
	}
	// Protection may have changed while this push was waiting for its turn.
	if repo, err = s.DB.RepoByID(repo.ID); err != nil {
		http.Error(w, "Depozo: repository not found", 404)
		return
	}
	protected := ""
	if repo.Protected {
		protected = "refs/heads/" + repo.Branch
	}
	s.rpc(ctx, w, r, repo, "receive-pack", maxPush, "DEPOZO_PROTECTED="+protected)
	// The client may be gone, but what it pushed is there.
	s.pushed(context.WithoutCancel(ctx), repo, before)
}

func (s *Server) rpc(ctx context.Context, w http.ResponseWriter, r *http.Request, repo store.Repo, service string, max int64, env ...string) {
	if r.Header.Get("Content-Type") != "application/x-git-"+service+"-request" {
		http.Error(w, "Depozo: unexpected content type", 415)
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, max)
	if r.Header.Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "Depozo: bad gzip body", 400)
			return
		}
		body = io.LimitReader(gz, max)
	}
	w.Header().Set("Content-Type", "application/x-git-"+service+"-result")
	w.Header().Set("Cache-Control", "no-store")
	args := []string{"-c", "core.hooksPath=" + filepath.Join(s.Data, "hooks")}
	if service == "receive-pack" {
		// Old but harmless flaws are tolerated: they exist in many real histories.
		args = append(args, "-c", "receive.fsckObjects=true", "-c", "receive.fsck.zeroPaddedFilemode=ignore",
			"-c", "receive.fsck.missingSpaceBeforeDate=ignore", "-c", "receive.fsck.badTimezone=ignore")
	}
	c := s.git(repo.ID).Command(ctx, append(args, service, "--stateless-rpc", ".")...)
	c.Dir = string(s.git(repo.ID))
	c.Env = append(append(c.Env, "GIT_PROTOCOL="+protocol(r)), env...)
	c.Stdin = body
	c.Stdout = flusher{w}
	if err := c.Run(); err != nil && ctx.Err() == nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		slog.Warn("git", "service", service, "repo", repo.Name, "err", err)
	}
}

type flusher struct{ w http.ResponseWriter }

func (f flusher) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	http.NewResponseController(f.w).Flush()
	return n, err
}

// pushed reacts to every branch that moved since before. The caller holds the repository.
func (s *Server) pushed(ctx context.Context, repo store.Repo, before map[string]string) {
	git := s.git(repo.ID)
	after, err := git.BranchMap(ctx)
	if err != nil {
		slog.Error("after push", "repo", repo.Name, "err", err)
		return
	}
	var moved []string
	for name, sha := range after {
		if before[name] != sha {
			moved = append(moved, name)
		}
	}
	if len(moved) == 0 {
		return
	}
	s.DB.Exec("UPDATE repos SET pushed_at = ? WHERE id = ?", store.Now(), repo.ID)
	if after[repo.Branch] == "" {
		branch := moved[0]
		for _, b := range []string{"master", "main"} {
			if after[b] != "" {
				branch = b
			}
		}
		if err := git.SetHead(ctx, branch); err == nil {
			s.DB.Exec("UPDATE repos SET branch = ? WHERE id = ?", branch, repo.ID)
			repo.Branch = branch
		}
	}
	for _, b := range moved {
		if err := s.updatePulls(ctx, repo, b, after); err != nil {
			slog.Error("pull requests", "repo", repo.Name, "err", err)
		}
		if _, err := s.CI.Queue(ctx, repo, b, after[b]); err != nil {
			slog.Error("ci queue", "repo", repo.Name, "err", err)
		}
		if b == "pages" && repo.Pages {
			if err := s.publishBranch(ctx, repo); err != nil {
				slog.Error("pages", "repo", repo.Name, "err", err)
			}
		}
	}
	s.follow(ctx, repo)
}
