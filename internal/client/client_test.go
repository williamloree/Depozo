package client

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/williamloree/depozo/internal/server"
)

func git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestCommandLine follows one person from login to release, on a demo server.
func TestCommandLine(t *testing.T) {
	ctx := context.Background()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + l.Addr().String()
	s, err := server.New(server.Config{Data: t.TempDir(), URL: address})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	h := &http.Server{Handler: s}
	go h.Serve(l)
	t.Cleanup(func() { h.Close(); s.DB.Close() })

	// The tests must not touch the real settings of this computer.
	home := t.TempDir()
	for _, k := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(k, home)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git(t, "config", "--global", "user.name", "Camille")
	git(t, "config", "--global", "user.email", "c@example.com")
	work := filepath.Join(home, "My-Tool")
	os.Mkdir(work, 0o755)
	t.Chdir(work)

	run := func(input string, args ...string) (string, error) {
		n := 1
		if commands[args[0]] == nil {
			n = 2
		}
		var out bytes.Buffer
		c := &cmd{ctx: ctx, fs: flag.NewFlagSet("", flag.ContinueOnError), in: strings.NewReader(input), out: &out}
		err := commands[strings.Join(args[:n], " ")](c, args[n:])
		return out.String(), err
	}
	ok := func(want string, args ...string) string {
		t.Helper()
		out, err := run("", args...)
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}

	if _, err := run("camille\nwrong\n", "login", address); err == nil {
		t.Fatal("wrong password accepted")
	}
	if _, err := run("camille\nx\n", "login", "http://code.example.com"); err == nil {
		t.Fatal("password sent without encryption")
	}
	if out, err := run("camille\ndemo-demo-demo\n", "login", address); err != nil {
		t.Fatal(out, err)
	}
	// In this test the running program is not depozo, so git gets its helper from a file.
	saved, _ := loadAccounts()
	helper := "!f() { echo username=camille; echo password=" + saved[address].Key + "; }; f"
	git(t, "config", "--global", "--replace-all", "credential."+address+".helper", helper)
	out, err := run("protocol=http\nhost="+l.Addr().String()+"\n\n", "credential", "get")
	if err != nil || !strings.Contains(out, "password=dpz_") {
		t.Fatal(out, err)
	}
	if out, _ := run("protocol=https\nhost=evil.example\n\n", "credential", "get"); out != "" {
		t.Fatal("key given to another server")
	}

	git(t, "init", "-qb", "main")
	if _, err := run("", "repo", "create", "--push"); err == nil {
		t.Fatal("pushed nothing")
	}
	os.WriteFile("a.txt", []byte("a\n"), 0o644)
	git(t, "add", ".")
	git(t, "commit", "-qm", "first")
	ok("Created", "repo", "create", "--push")
	ok("My-Tool", "repo", "list")
	ok("/My-Tool/issues/1", "issue", "create", "It breaks", "--body", "often")
	if _, err := run("piped text", "issue", "comment", "1"); err != nil {
		t.Fatal(err)
	}
	ok("piped text", "issue", "view", "#1")
	ok("", "issue", "close", "1")
	ok("It breaks", "issue", "list", "--closed")

	git(t, "checkout", "-qb", "fix")
	os.WriteFile("a.txt", []byte("b\n"), 0o644)
	git(t, "commit", "-qam", "Fix it")
	git(t, "push", "-q", "origin", "fix")
	ok("/My-Tool/pulls/2", "pr", "create")
	ok("+b", "pr", "view", "2", "--diff")
	ok("", "pr", "checkout", "2")
	ok("Merged #2 into main", "pr", "merge", "2", "--squash")
	ok("", "ci", "status")
	git(t, "tag", "v1")
	git(t, "push", "-q", "origin", "v1")
	ok("Sent a.txt", "release", "create", "v1", "a.txt", "--title", "One")
	var rels []map[string]any
	if err := json.Unmarshal([]byte(ok("", "release", "list", "--json")), &rels); err != nil || len(rels) != 1 {
		t.Fatal(rels, err)
	}
	if out := ok("", "backup"); !strings.HasPrefix(out, "\x1f\x8b") {
		t.Fatal("not a gzip file")
	}

	// The same account through MCP.
	here, there := mcp.NewInMemoryTransports()
	if _, err := newMCP(api{ctx, address, saved[address].Key}).Connect(ctx, here, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, there, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 19 {
		t.Fatal(len(tools.Tools), err)
	}
	for _, x := range tools.Tools {
		for _, bad := range []string{"merge", "delete", "setting"} {
			if strings.Contains(x.Name, bad) {
				t.Error("MCP must not offer", x.Name)
			}
		}
	}
	use := func(name string, args map[string]any, want string) {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(name, err)
		}
		if text := res.Content[0].(*mcp.TextContent).Text; res.IsError != (want == "!") || (want != "!" && !strings.Contains(text, want)) {
			t.Fatal(name, text)
		}
	}
	use("list_repos", nil, "potager")
	use("read_file", map[string]any{"repo": "potager"}, "README.md")
	use("read_file", map[string]any{"repo": "potager", "path": "main.go", "ref": "mint"}, "mint")
	use("list_issues", map[string]any{"repo": "potager"}, "reminder")
	use("list_pulls", map[string]any{"repo": "potager"}, "Add mint")
	use("get_pull", map[string]any{"repo": "potager", "number": 2}, "Even in winter?")
	use("create_issue", map[string]any{"repo": "potager", "title": "From Claude"}, `"number":3`)
	use("add_comment", map[string]any{"repo": "potager", "number": 2, "body": "ok", "path": "main.go", "line": 6}, "Add mint")
	use("get_ci_log", map[string]any{"repo": "potager"}, "No CI run yet")
	use("get_issue", map[string]any{"repo": "nope", "number": 1}, "!")

	ok("Signed out", "logout")
	if err := (api{ctx, address, saved[address].Key}).call("GET", "/me", nil, nil); err == nil {
		t.Fatal("the key still works after logout")
	}
}
