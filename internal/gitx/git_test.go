package gitx

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type work struct {
	t   *testing.T
	dir string
}

func (w work) git(args ...string) string {
	w.t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@t", "-c", "core.autocrlf=false", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = w.dir
	out, err := c.CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w work) commit(files map[string]string) string {
	for n, s := range files {
		p := filepath.Join(w.dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	w.git("add", "-A")
	w.git("commit", "-qm", "change")
	return w.git("rev-parse", "HEAD")
}

func setup(t *testing.T) (Repo, work) {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "r.git")
	os.MkdirAll(bare, 0o755)
	r, err := Init(context.Background(), bare, "main")
	if err != nil {
		t.Fatal(err)
	}
	w := work{t, t.TempDir()}
	w.git("init", "-qb", "main")
	w.git("remote", "add", "origin", bare)
	return r, w
}

func TestReadAndDiff(t *testing.T) {
	ctx := context.Background()
	r, w := setup(t)
	first := w.commit(map[string]string{"README.md": "# hi\n", "src/é è.txt": "a\nb\nc\n", "bin": "\x00\x01", ".gitattributes": "secret.txt export-ignore\n", "secret.txt": "x"})
	w.git("checkout", "-qb", "feat/one")
	second := w.commit(map[string]string{"src/é è.txt": "a\n-- B\nc\n", "bin": "\x00\x02", "new.txt": "n"})
	w.git("push", "-q", "origin", "main", "feat/one")

	rev, sha, path, err := r.Split(ctx, "feat/one/src/é è.txt")
	if err != nil || rev != "feat/one" || sha != second || path != "src/é è.txt" {
		t.Fatal(rev, sha, path, err)
	}
	if s, n, err := r.Blob(ctx, sha, path, 3); err != nil || s != "a\n-" || n != 9 {
		t.Fatalf("%q %d %v", s, n, err)
	}
	if es, err := r.Tree(ctx, first, "src"); err != nil || len(es) != 1 || es[0].Name != "é è.txt" {
		t.Fatal(es, err)
	}
	if _, err := r.Tree(ctx, first, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing directory must be not found")
	}
	fs, _, err := r.Diff(ctx, first, second)
	if err != nil || len(fs) != 3 {
		t.Fatal(fs, err)
	}
	for _, f := range fs {
		switch f.Path {
		case "bin":
			if !f.Binary {
				t.Error("bin must be binary")
			}
		case "new.txt":
			if f.Status != "added" || f.Add != 1 {
				t.Error(f)
			}
		case "src/é è.txt":
			if f.Add != 1 || f.Del != 1 || f.Lines[3].Text != "-- B" || f.Lines[3].New != 2 {
				t.Error(f)
			}
		default:
			t.Error("unexpected file", f.Path)
		}
	}
	if fs, _, err := r.Diff(ctx, "", first); err != nil || len(fs) != 5 {
		t.Fatal("root diff", len(fs), err)
	}
	if cs, err := r.Log(ctx, "main..feat/one", 0, 10); err != nil || len(cs) != 1 || cs[0].SHA != second {
		t.Fatal(cs, err)
	}
	var buf bytes.Buffer
	if err := r.Archive(ctx, first, &buf); err != nil {
		t.Fatal(err)
	}
	var names []string
	for tr := tar.NewReader(&buf); ; {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		names = append(names, h.Name)
	}
	if !slices.Contains(names, "secret.txt") {
		t.Fatal("export-ignore must not hide files from CI", names)
	}
	for _, bad := range []string{"--output=x", "main..feat", "a b", "x.lock", "", "HEAD^", "/a"} {
		if _, err := r.Resolve(ctx, bad); err == nil {
			t.Errorf("%q must not resolve", bad)
		}
	}
}

func TestLastCommits(t *testing.T) {
	ctx := context.Background()
	r, w := setup(t)
	first := w.commit(map[string]string{"old.txt": "1", "dir/é a.txt": "1", "dir/b.txt": "1"})
	second := w.commit(map[string]string{"dir/é a.txt": "2"})
	w.git("push", "-q", "origin", "main")
	for dir, want := range map[string]map[string]string{"": {"old.txt": first, "dir": second}, "dir": {"é a.txt": second, "b.txt": first}} {
		es, err := r.Tree(ctx, second, dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := r.LastCommits(ctx, second, dir, es)
		if err != nil || len(got) != len(want) {
			t.Fatal(dir, got, err)
		}
		for name, sha := range want {
			if got[name].SHA != sha {
				t.Errorf("%s/%s: %s, want %s", dir, name, got[name].SHA, sha)
			}
		}
	}
	if n, err := r.CountCommits(ctx, second); n != 2 || err != nil {
		t.Fatal(n, err)
	}
}

func TestMerge(t *testing.T) {
	ctx := context.Background()
	r, w := setup(t)
	base := w.commit(map[string]string{"a": "1\n"})
	w.git("checkout", "-qb", "ok")
	ok := w.commit(map[string]string{"b": "2\n"})
	w.git("checkout", "-q", "main")
	w.git("checkout", "-qb", "clash")
	clash := w.commit(map[string]string{"a": "clash\n"})
	w.git("checkout", "-q", "main")
	main := w.commit(map[string]string{"a": "main\n"})
	w.git("push", "-q", "origin", "--all")

	if _, files, err := r.TryMerge(ctx, main, clash); err != nil || !slices.Equal(files, []string{"a"}) {
		t.Fatal(files, err)
	}
	m := Merge{Branch: "main", Target: main, Head: clash, Message: "m", Author: "a", Committer: "b", Mail: "x"}
	if _, err := r.Merge(ctx, m); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	m.Head = ok
	// Two simultaneous merges: exactly one wins, nothing is lost.
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			m := m
			m.Message, m.Squash = string(rune('a'+i)), i == 1
			_, errs[i] = r.Merge(ctx, m)
		})
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatal(errs)
	}
	head, _ := r.Branch(ctx, "main")
	if !r.IsAncestor(ctx, main, head) || r.IsAncestor(ctx, head, base) {
		t.Fatal("history lost")
	}
	if s, _, _ := r.Blob(ctx, head, "b", 10); s != "2\n" {
		t.Fatal("merged file is missing")
	}
}

func TestImport(t *testing.T) {
	ctx := context.Background()
	src, w := setup(t)
	w.commit(map[string]string{"a": "1"})
	w.git("branch", "-m", "trunk")
	w.git("tag", "v1")
	w.git("push", "-q", "origin", "trunk", "v1")
	src.SetHead(ctx, "trunk")
	src.run(ctx, "update-server-info")
	srv := httptest.NewServer(http.FileServer(http.Dir(filepath.Dir(string(src)))))
	defer srv.Close()

	dir := t.TempDir()
	dst, err := Init(ctx, dir, "main")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{srv.URL + "/r.git", "https://127.0.0.1/r.git", "https://localhost/r.git", "file:///etc", "ext::sh -c id", "https://user:pw@github.com/x"} {
		if _, err := dst.Import(ctx, bad, ""); err == nil {
			t.Errorf("%s must be refused", bad)
		}
	}
	localImport = true
	defer func() { localImport = false }()
	branch, err := dst.Import(ctx, srv.URL+"/r.git", "tok")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := src.Tag(ctx, "v1")
	b, _ := dst.Tag(ctx, "v1")
	if (branch != "trunk" && branch != "main") || a == "" || a != b {
		t.Fatal(branch, a, b)
	}
}
