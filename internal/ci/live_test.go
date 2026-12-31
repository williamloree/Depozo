package ci

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/store"
)

// TestLive needs a real Docker: DEPOZO_LIVE=1 go test ./internal/ci -run Live
func TestLive(t *testing.T) {
	if os.Getenv("DEPOZO_LIVE") == "" {
		t.Skip("DEPOZO_LIVE is not set")
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, err := auth.OpenBox(filepath.Join(dir, "key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO repos(name, description, pages_host, created_at, ci_enabled) VALUES ('live', '', 'live', 0, 1)"); err != nil {
		t.Fatal(err)
	}
	repo, err := db.RepoByID(1)
	if err != nil {
		t.Fatal(err)
	}
	bare, err := gitx.Init(ctx, filepath.Join(dir, "bare.git"), "main")
	if err != nil {
		t.Fatal(err)
	}
	r := &Runner{DB: db, Docker: NewDocker(), Box: box, LogDir: dir, Label: "live-test", Git: func(int64) gitx.Repo { return bare }}
	if err := r.Docker.Pull(ctx, "alpine:3.23"); err != nil { // a slow download must not eat the 8 seconds
		t.Fatal(err)
	}
	maxTime = 8 * time.Second
	r.Start(ctx)

	work := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@t"}, args...)...)
		c.Dir = work
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-qb", "main")
	for i, x := range []struct{ run, state, log string }{
		{"test ! -e " + Socket + " && echo clean", "passed", "clean"},
		{"exit 4", "failed", "exit code 4"},
		{"sleep 60", "failed", "stopped after 8s"},
	} {
		os.WriteFile(filepath.Join(work, File), []byte("steps:\n  - image: alpine:3.23\n    run: "+x.run+"\n"), 0o644)
		git("add", "-A")
		git("commit", "-qm", "x")
		git("push", "-q", string(bare), "main")
		if _, err := r.Queue(ctx, repo, "main", git("rev-parse", "HEAD")); err != nil {
			t.Fatal(err)
		}
		var state string
		for range 200 {
			db.QueryRow("SELECT state FROM runs WHERE id = ?", i+1).Scan(&state)
			if state == "passed" || state == "failed" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		log, _ := os.ReadFile(r.LogPath(int64(i + 1)))
		if state != x.state || !strings.Contains(string(log), x.log) {
			t.Fatalf("%s: %s\n%s", x.run, state, log)
		}
	}
	var left []any
	if err := r.Docker.call(ctx, "GET", `/containers/json?all=1&filters={"label":["depozo=live-test"]}`, nil, &left); err != nil || len(left) != 0 {
		t.Fatal("containers left behind", left, err)
	}
}
