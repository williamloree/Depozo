package server

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/williamloree/depozo/internal/backup"
	"github.com/williamloree/depozo/internal/store"
)

const maxSite = 1 << 30

func (s *Server) siteDir(id int64) string { return filepath.Join(s.Data, "pages", fmt.Sprint(id)) }

// publish unpacks next to the current site, then swaps both.
func (s *Server) publish(id int64, r io.Reader) error {
	s.gate.RLock()
	defer s.gate.RUnlock()
	tmp, err := os.MkdirTemp(filepath.Join(s.Data, "pages"), "new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := backup.Extract(tar.NewReader(r), tmp, maxSite); err != nil {
		return err
	}
	dir, old := s.siteDir(id), tmp+".old"
	s.swap.Lock()
	defer s.swap.Unlock()
	defer os.RemoveAll(old)
	if err := os.Rename(dir, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		os.Rename(old, dir)
		return err
	}
	return nil
}

func (s *Server) publishBranch(ctx context.Context, repo store.Repo) error {
	git := s.git(repo.ID)
	sha, err := git.Branch(ctx, "pages")
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(git.Archive(ctx, sha, pw)) }()
	defer pr.Close()
	return s.publish(repo.ID, pr)
}

var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var notHost = regexp.MustCompile(`[^a-z0-9]+`)

func hostFor(name string) string {
	h := strings.Trim(notHost.ReplaceAllString(strings.ToLower(name), "-"), "-")
	return strings.Trim(h[:min(len(h), 60)], "-")
}

func (s *Server) SiteURL(r store.Repo) string {
	port := ""
	if p := s.base.Port(); p != "" {
		port = ":" + p
	}
	return s.base.Scheme + "://" + r.PagesHost + "." + s.PagesDomain + port + "/"
}

func (s *Server) siteLabel(host string) (string, bool) {
	if s.PagesDomain == "" {
		return "", false
	}
	host, _, _ = strings.Cut(strings.ToLower(host), ":")
	return strings.CutSuffix(strings.TrimSuffix(host, "."), "."+s.PagesDomain)
}

func (s *Server) site(label string) (id int64, ok bool) {
	return id, s.DB.QueryRow("SELECT id FROM repos WHERE pages_host = ? AND pages_enabled = 1", label).Scan(&id) == nil
}

func (s *Server) serveSite(w http.ResponseWriter, r *http.Request, label string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	id, ok := s.site(label)
	if !ok {
		http.Error(w, "404 not found", 404)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		http.Error(w, "method not allowed", 405)
		return
	}
	root, err := os.OpenRoot(s.siteDir(id))
	if err != nil {
		http.Error(w, "404 not found", 404)
		return
	}
	defer root.Close()
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "."
	}
	if st, err := root.Stat(name); err == nil && st.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(w, r, "/"+name+"/", http.StatusFound)
			return
		}
		name = path.Join(name, "index.html")
	} else if err != nil && path.Ext(name) == "" {
		name += ".html" // /about serves about.html
	}
	w.Header().Set("Cache-Control", "no-cache")
	if f, err := root.Open(name); err == nil {
		defer f.Close()
		if st, err := f.Stat(); err == nil && !st.IsDir() {
			http.ServeContent(w, r, st.Name(), st.ModTime(), f)
			return
		}
	}
	if f, err := root.Open("404.html"); err == nil {
		defer f.Close()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(404)
		io.Copy(w, f)
		return
	}
	http.Error(w, "404 not found", 404)
}

// siteHosts are the names Traefik must send here.
func (s *Server) siteHosts() []string {
	if s.PagesDomain == "" {
		return nil
	}
	hosts, _ := store.List(s.DB, func(r store.Scanner) (h string, err error) {
		err = r.Scan(&h)
		return h + "." + s.PagesDomain, err
	}, "SELECT pages_host FROM repos WHERE pages_enabled = 1")
	return hosts
}
