package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/williamloree/depozo/internal/auth"
	"github.com/williamloree/depozo/internal/store"
)

const demoReadme = `# Potager

A small command that says when to water the garden.

| Plant | Every |
| --- | --- |
| Tomato | 2 days |
| Basil | 1 day |

- [x] Read the weather
- [ ] Send a reminder
`

const demoCode = `package main

import "fmt"

// waterEvery is in days.
var waterEvery = map[string]int{"tomato": 2, "basil": 1}

func main() {
	for plant, days := range waterEvery {
		fmt.Printf("%s: every %d days\n", plant, days)
	}
}
`

// Seed fills an empty server with invented data, for the demo and the screenshots.
func (s *Server) Seed(ctx context.Context) error {
	if s.owned.Load() {
		return fmt.Errorf("the demo only fills an empty server")
	}
	s.owned.Store(true)
	pw := auth.HashPassword("demo-demo-demo")
	for i, n := range []string{"camille", "noa"} {
		if _, err := s.DB.Exec("INSERT INTO users(name, password, is_owner, created_at) VALUES (?,?,?,?)", n, pw, i == 0, store.Now()); err != nil {
			return err
		}
	}
	camille, noa := &store.User{ID: 1, Name: "camille", IsOwner: true}, &store.User{ID: 2, Name: "noa"}
	repo, err := s.createRepo(ctx, camille, "potager", "When to water the garden")
	if err != nil {
		return err
	}
	if _, err := s.createRepo(ctx, camille, "recipes", "Family recipes"); err != nil {
		return err
	}
	if _, err := s.DB.Exec("INSERT INTO access(repo_id, user_id, level) VALUES (?, 2, ?)", repo.ID, auth.Write); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "depozo-seed-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	git := func(args ...string) error {
		c := exec.CommandContext(ctx, "git", append([]string{"-c", "user.name=Camille", "-c", "user.email=camille@example.com", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w: %s", args, err, out)
		}
		return nil
	}
	put := func(name, text string) error {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(text), 0o644)
	}
	save := func(msg, when string) error {
		if err := git("add", "-A"); err != nil {
			return err
		}
		return git("commit", "-qm", msg, "--date="+when)
	}
	before := map[string]string{}
	for _, step := range []func() error{
		func() error { return git("init", "-qb", "main") },
		func() error { return put("main.go", demoCode) },
		func() error { return save("First version", "12 days ago") },
		func() error {
			return put("docs/plants.md", "# Plants\n\nTomatoes like the sun, basil likes company.\n")
		},
		func() error { return save("Describe the plants", "9 days ago") },
		func() error { return put(".depozo.yml", "steps:\n  - image: golang:1.26\n    run: go vet main.go\n") },
		func() error { return save("Check the code on every push", "3 days ago") },
		func() error { return put("README.md", demoReadme) },
		func() error { return save("Explain how it works", "5 hours ago") },
		func() error { return git("tag", "v1.0.0") },
		func() error { return git("checkout", "-qb", "mint") },
		func() error {
			return put("main.go", strings.Replace(demoCode, `"basil": 1}`, `"basil": 1, "mint": 1}`, 1))
		},
		func() error { return git("commit", "-qam", "Add mint") },
		func() error { return git("push", "-q", string(s.git(repo.ID)), "main", "mint", "v1.0.0") },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	s.pushed(ctx, repo, before)
	if _, err := s.createIssue(repo, noa, "Send a reminder in the morning", "A message at **8 am** would be enough."); err != nil {
		return err
	}
	pull, err := s.createPull(ctx, repo, noa, "mint", "main", "Add mint", "Mint is thirsty: every day.")
	if err != nil {
		return err
	}
	if _, err := s.comment(ctx, repo, camille, pull.Number, "Even in winter?", "main.go", "new", 6); err != nil {
		return err
	}
	rel, err := s.createRelease(ctx, repo, "v1.0.0", "First harvest", "- Tomatoes and basil")
	if err != nil {
		return err
	}
	return s.addAsset(repo, rel, "potager-linux.txt", strings.NewReader("demo file\n"))
}
