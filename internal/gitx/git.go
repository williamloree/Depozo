// Package gitx drives the real git program on bare repositories.
package gitx

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Repo string

//go:embed pre-receive
var preReceive []byte

// InstallHooks writes the one hook shared by every repository.
func InstallHooks(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "pre-receive"), preReceive, 0o755)
}

// Command builds a git command that ignores the machine's own git settings.
func (r Repo) Command(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "git", args...)
	c.WaitDelay = 5 * time.Second
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			c.Env = append(c.Env, e)
		}
	}
	c.Env = append(c.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_DIR="+string(r))
	if os.PathSeparator == '\\' {
		c.Env = append(c.Env, "GIT_CONFIG_GLOBAL=/dev/null")
	}
	return c
}

func (r Repo) run(ctx context.Context, args ...string) (string, error) {
	out, _, err := r.runMax(ctx, 32<<20, args...)
	return out, err
}

// runMax stops git once max bytes were read and reports the output as truncated.
func (r Repo) runMax(ctx context.Context, max int64, args ...string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c := r.Command(ctx, args...)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	pipe, err := c.StdoutPipe()
	if err != nil {
		return "", false, err
	}
	if err := c.Start(); err != nil {
		return "", false, err
	}
	out, readErr := io.ReadAll(io.LimitReader(pipe, max+1))
	if int64(len(out)) > max {
		cancel()
		c.Wait()
		return string(out[:max]), true, nil
	}
	if err := c.Wait(); err != nil {
		return string(out), false, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), false, readErr
}

func Init(ctx context.Context, path, branch string) (Repo, error) {
	r := Repo(path)
	if _, err := r.run(ctx, "init", "--quiet", "--bare", "--template=", "--initial-branch="+branch); err != nil {
		return r, err
	}
	// CI must see every file, even those a repository hides from archives.
	if err := os.MkdirAll(filepath.Join(path, "info"), 0o755); err != nil {
		return r, err
	}
	return r, os.WriteFile(filepath.Join(path, "info", "attributes"), []byte("* -export-ignore -export-subst\n"), 0o644)
}

func (r Repo) SetHead(ctx context.Context, branch string) error {
	_, err := r.run(ctx, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	return err
}

type Ref struct {
	Name string `json:"name"`
	SHA  string `json:"sha"`
	Time int64  `json:"time"`
}

func (r Repo) refs(ctx context.Context, prefix string) ([]Ref, error) {
	out, err := r.run(ctx, "for-each-ref", "--sort=-creatordate", "--format=%(refname)%00%(objectname)%00%(creatordate:unix)", prefix)
	if err != nil {
		return nil, err
	}
	refs := []Ref{}
	for l := range strings.Lines(out) {
		f := strings.Split(strings.TrimSpace(l), "\x00")
		if len(f) == 3 {
			refs = append(refs, Ref{strings.TrimPrefix(f[0], prefix), f[1], atoi(f[2])})
		}
	}
	return refs, nil
}

func (r Repo) Branches(ctx context.Context) ([]Ref, error) { return r.refs(ctx, "refs/heads/") }
func (r Repo) Tags(ctx context.Context) ([]Ref, error)     { return r.refs(ctx, "refs/tags/") }

// BranchMap is used to find what a push changed.
func (r Repo) BranchMap(ctx context.Context) (map[string]string, error) {
	refs, err := r.Branches(ctx)
	m := map[string]string{}
	for _, b := range refs {
		m[b.Name] = b.SHA
	}
	return m, err
}

var ErrNotFound = errors.New("not found")

var hexRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func (r Repo) resolve(ctx context.Context, rev string) (string, error) {
	out, err := r.run(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", ErrNotFound
	}
	return strings.TrimSpace(out), nil
}

func (r Repo) Branch(ctx context.Context, name string) (string, error) {
	if !ValidRef(name) {
		return "", ErrNotFound
	}
	return r.resolve(ctx, "refs/heads/"+name)
}

func (r Repo) Tag(ctx context.Context, name string) (string, error) {
	if !ValidRef(name) {
		return "", ErrNotFound
	}
	return r.resolve(ctx, "refs/tags/"+name)
}

// Resolve accepts a branch, a tag or a commit id.
func (r Repo) Resolve(ctx context.Context, rev string) (string, error) {
	if sha, err := r.Branch(ctx, rev); err == nil {
		return sha, nil
	}
	if sha, err := r.Tag(ctx, rev); err == nil {
		return sha, nil
	}
	if hexRe.MatchString(rev) {
		return r.resolve(ctx, rev)
	}
	return "", ErrNotFound
}

// Split separates "feature/x/src/main.go" into revision, commit and path.
func (r Repo) Split(ctx context.Context, s string) (rev, sha, path string, err error) {
	parts := strings.Split(strings.Trim(s, "/"), "/")
	for i := 1; i <= len(parts) && i <= 12; i++ {
		rev = strings.Join(parts[:i], "/")
		if sha, err = r.Resolve(ctx, rev); err == nil {
			return rev, sha, strings.Join(parts[i:], "/"), nil
		}
	}
	return "", "", "", ErrNotFound
}

var refRe = regexp.MustCompile(`^[^\x00-\x20\x7f~^:?*\[\\]+$`)

// ValidRef mirrors git check-ref-format for the names we accept.
func ValidRef(s string) bool {
	if s == "" || len(s) > 200 || s == "@" || strings.HasPrefix(s, "-") || !refRe.MatchString(s) ||
		strings.Contains(s, "..") || strings.Contains(s, "@{") || strings.HasSuffix(s, ".") {
		return false
	}
	for p := range strings.SplitSeq(s, "/") {
		if p == "" || strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".lock") {
			return false
		}
	}
	return true
}

func atoi(s string) int64 {
	var n int64
	fmt.Sscan(s, &n)
	return n
}
