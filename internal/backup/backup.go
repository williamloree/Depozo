// Package backup writes and restores the whole server as one tar.gz file.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/williamloree/depozo/internal/store"
)

var folders = []string{"repos", "releases", "pages", "logs", "dumps"}

// Write must run while pushes and uploads are paused. It leaves the folders named in skip out.
func Write(w io.Writer, db *store.DB, data string, skip ...string) error {
	snap := filepath.Join(data, "backup.db")
	os.Remove(snap)
	defer os.Remove(snap)
	if _, err := db.Exec("VACUUM INTO ?", snap); err != nil {
		return err
	}
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	if err := add(tw, snap, "depozo.db"); err != nil {
		return err
	}
	if err := add(tw, filepath.Join(data, "secret.key"), "secret.key"); err != nil {
		return err
	}
	for _, f := range folders {
		if slices.Contains(skip, f) {
			continue
		}
		err := filepath.WalkDir(filepath.Join(data, f), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(data, p)
			if err != nil {
				return err
			}
			if d.IsDir() {
				return tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: filepath.ToSlash(rel) + "/", Mode: 0o755})
			}
			if !d.Type().IsRegular() {
				return nil
			}
			return add(tw, p, filepath.ToSlash(rel))
		})
		if err != nil {
			return err
		}
	}
	return errors.Join(tw.Close(), gz.Close())
}

func add(tw *tar.Writer, file, name string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Size: st.Size(), Mode: int64(st.Mode().Perm()), ModTime: st.ModTime()}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, st.Size()) // a log may still be growing
	return err
}

// Restore only writes into an empty data folder.
func Restore(r io.Reader, data string) error {
	if err := os.MkdirAll(data, 0o755); err != nil {
		return err
	}
	es, err := os.ReadDir(data)
	if err != nil {
		return err
	}
	for _, e := range es {
		if e.Name() != "lost+found" {
			return errors.New("the data folder is not empty: restore into a new volume")
		}
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	if err := Extract(tar.NewReader(gz), data, 1<<50); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, gz); err != nil { // verifies the checksum
		return err
	}
	if _, err := os.Stat(filepath.Join(data, "depozo.db")); err != nil {
		return errors.New("this file is not a Depozo backup")
	}
	return nil
}

var ErrTooBig = errors.New("the archive is too big")

// Extract writes folders and regular files under dir. Links are skipped: they could leave it.
func Extract(tr *tar.Reader, dir string, max int64) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "/"))
		if name == "." {
			continue
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return errors.New("the archive holds an unsafe path")
		}
		if h.Typeflag == tar.TypeDir {
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if max -= h.Size; max < 0 {
			return ErrTooBig
		}
		if d := path.Dir(name); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		mode := fs.FileMode(0o644)
		if name == "secret.key" {
			mode = 0o600
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
}
