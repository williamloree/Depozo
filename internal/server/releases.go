package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

const maxAsset = 4 << 30

var assetRe = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._+-]{0,150}$`)
var tagRe = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._+-]{0,100}$`)

func (s *Server) assetPath(repo, rel int64, name string) string {
	return filepath.Join(s.Data, "releases", fmt.Sprint(repo), fmt.Sprint(rel), name)
}

func (s *Server) releasesPage(c *Ctx) error {
	rels, err := s.DB.Releases(c.Repo.ID)
	if err != nil {
		return err
	}
	return s.ok(c, "releases.html", "Releases", map[string]any{"Tab": "releases", "Releases": rels, "Reader": c.Lv >= auth.Read})
}

func (s *Server) newReleasePage(c *Ctx) error {
	tags, err := s.git(c.Repo.ID).Tags(c.Context())
	if err != nil {
		return err
	}
	return s.ok(c, "release_new.html", "New release", map[string]any{"Tab": "releases", "Tags": tags})
}

func (s *Server) createRelease(ctx context.Context, repo store.Repo, tag, title, notes string) (int64, error) {
	if !tagRe.MatchString(tag) || tag == "latest" {
		return 0, fail(400, "This tag cannot be used for a release")
	}
	if _, err := s.git(repo.ID).Tag(ctx, tag); err != nil {
		return 0, fail(400, "The tag %s does not exist on the server: push it first", tag)
	}
	if title == "" {
		title = tag
	}
	if err := checkText(title, notes); err != nil {
		return 0, err
	}
	res, err := s.DB.Exec("INSERT INTO releases(repo_id, tag, title, notes, created_at) VALUES (?,?,?,?,?)", repo.ID, tag, title, notes, store.Now())
	if store.IsUnique(err) {
		return 0, fail(409, "This tag already has a release")
	} else if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// addAsset stores a file under a temporary name until it is complete and recorded.
func (s *Server) addAsset(repo store.Repo, rel int64, name string, r io.Reader) error {
	if !assetRe.MatchString(name) || strings.HasSuffix(name, ".part") {
		return fail(400, "File names use letters, digits and . _ + -")
	}
	s.gate.RLock()
	defer s.gate.RUnlock()
	dst := s.assetPath(repo.ID, rel, name)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), "*.part")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), r)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return s.DB.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO assets(release_id, name, size, sha256) VALUES (?,?,?,?)", rel, name, n, hex.EncodeToString(h.Sum(nil)))
		if store.IsUnique(err) {
			return fail(409, "This release already has a file with this name")
		} else if err != nil {
			return err
		}
		return os.Rename(f.Name(), dst)
	})
}

// newRelease reads the form as a stream, so files never sit in memory. Files come after the text fields.
func (s *Server) newRelease(c *Ctx) error {
	c.R.Body = http.MaxBytesReader(c.W, c.R.Body, maxAsset)
	mr, err := c.R.MultipartReader()
	if err != nil {
		return fail(400, "The form is not readable")
	}
	fields := map[string]string{}
	var rel int64
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		} else if err == nil && p.FileName() == "" {
			b, e := io.ReadAll(io.LimitReader(p, 200_000))
			fields[p.FormName()], err = strings.TrimSpace(string(b)), e
			if err == nil {
				continue
			}
		} else if err == nil {
			if rel == 0 {
				rel, err = s.createRelease(c.Context(), c.Repo, fields["tag"], fields["title"], fields["notes"])
			}
			if err == nil {
				err = s.addAsset(c.Repo, rel, strings.ReplaceAll(p.FileName(), " ", "-"), p)
			}
		}
		if err != nil {
			if rel != 0 {
				s.dropRelease(c.Repo.ID, rel)
			}
			return err
		}
	}
	if rel == 0 {
		if _, err := s.createRelease(c.Context(), c.Repo, fields["tag"], fields["title"], fields["notes"]); err != nil {
			return err
		}
	}
	return c.Go("/" + c.Repo.Name + "/releases")
}

func (s *Server) dropRelease(repo, rel int64) error {
	if _, err := s.DB.Exec("DELETE FROM releases WHERE id = ? AND repo_id = ?", rel, repo); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Dir(s.assetPath(repo, rel, "x")))
}

func (s *Server) releaseID(repo int64, tag string) (id int64, err error) {
	return id, s.DB.QueryRow("SELECT id FROM releases WHERE repo_id = ? AND tag = ?", repo, tag).Scan(&id)
}

func (s *Server) deleteRelease(c *Ctx) error {
	id, err := s.releaseID(c.Repo.ID, c.R.PathValue("tag"))
	if err != nil {
		return err
	}
	if err := s.dropRelease(c.Repo.ID, id); err != nil {
		return err
	}
	return c.Go("/" + c.Repo.Name + "/releases")
}

func (s *Server) download(c *Ctx) error {
	rels, err := s.DB.Releases(c.Repo.ID)
	if err != nil {
		return err
	}
	tag, name := c.R.PathValue("tag"), c.R.PathValue("file")
	for _, r := range rels {
		// "latest" skips a release still waiting for its files.
		if tag != "" && r.Tag != tag || tag == "" && len(r.Assets) == 0 {
			continue
		}
		i := slices.IndexFunc(r.Assets, func(a store.Asset) bool { return a.Name == name })
		if i < 0 {
			return errNotFound
		}
		f, err := os.Open(s.assetPath(c.Repo.ID, r.ID, r.Assets[i].Name))
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		h := c.W.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", attachment(name))
		h.Set("ETag", `"`+r.Assets[i].SHA256+`"`)
		http.ServeContent(c.W, c.R, name, st.ModTime(), f)
		return nil
	}
	return errNotFound
}
