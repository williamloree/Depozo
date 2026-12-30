// Package client is the depozo command line, and the MCP server built on it.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// account is what login keeps for one server.
type account struct {
	User string `json:"user"`
	Key  string `json:"key"`
}

func configFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "depozo", "config.json"), err
}

func loadAccounts() (map[string]account, error) {
	m := map[string]account{}
	file, err := configFile()
	if err != nil {
		return m, err
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	} else if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}

func saveAccounts(m map[string]account) error {
	file, err := configFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

type api struct {
	ctx    context.Context
	server string
	key    string
}

func (a api) request(method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(a.ctx, method, a.server+"/api/v1"+path, body)
	if err != nil {
		return nil, err
	}
	if a.key != "" {
		req.Header.Set("Authorization", "Bearer "+a.key)
	}
	// A redirect would resend the key elsewhere, or silently turn a POST into a GET.
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		defer res.Body.Close()
		var e struct{ Error string }
		json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&e)
		if res.StatusCode == 401 && a.key != "" {
			return nil, errors.New("this computer's key was refused: run depozo login " + a.server)
		}
		if e.Error == "" {
			e.Error = "the server answered " + res.Status + ", check the address"
		}
		return nil, errors.New(e.Error)
	}
	return res, nil
}

func (a api) call(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	res, err := a.request(method, path, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

type m = map[string]any

// usageError makes the program exit with 2.
type usageError string

func (e usageError) Error() string { return string(e) }

// cmd is one command being run, with its parsed flags.
type cmd struct {
	ctx  context.Context
	fs   *flag.FlagSet
	args []string
	repo string
	json bool
	in   io.Reader
	out  io.Writer
}

// parse accepts flags before and after the arguments.
func (c *cmd) parse(args []string, min, max int) error {
	c.fs.SetOutput(io.Discard)
	c.fs.StringVar(&c.repo, "repo", "", "repository, when not inside its folder")
	c.fs.BoolVar(&c.json, "json", false, "print JSON")
	for {
		if err := c.fs.Parse(args); err != nil {
			return usageError(err.Error())
		}
		if c.fs.NArg() == 0 {
			break
		}
		c.args = append(c.args, c.fs.Arg(0))
		args = c.fs.Args()[1:]
	}
	if len(c.args) < min || len(c.args) > max {
		return usageError("wrong number of arguments")
	}
	return nil
}

func (c *cmd) git(args ...string) (string, error) {
	g := exec.CommandContext(c.ctx, "git", args...)
	var stderr bytes.Buffer
	g.Stderr = &stderr
	out, err := g.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// show runs git with its own output, for pushes and clones.
func (c *cmd) show(args ...string) error {
	g := exec.CommandContext(c.ctx, "git", args...)
	g.Stdin, g.Stdout, g.Stderr = os.Stdin, os.Stderr, os.Stderr
	return g.Run()
}

// server picks the server of the current folder, or the only one known.
func (c *cmd) server() (api, string, error) {
	accounts, err := loadAccounts()
	if err != nil {
		return api{}, "", err
	}
	if origin, err := c.git("remote", "get-url", "origin"); err == nil {
		for s, a := range accounts {
			if name, ok := strings.CutPrefix(origin, s+"/"); ok {
				return api{c.ctx, s, a.Key}, strings.TrimSuffix(name, ".git"), nil
			}
		}
	}
	if s := os.Getenv("DEPOZO_SERVER"); s != "" {
		if a, ok := accounts[s]; ok {
			return api{c.ctx, s, a.Key}, "", nil
		}
		return api{}, "", errors.New("not signed in: run depozo login " + s)
	}
	switch len(accounts) {
	case 0:
		return api{}, "", errors.New("not signed in: run depozo login https://your-server")
	case 1:
		for s, a := range accounts {
			return api{c.ctx, s, a.Key}, "", nil
		}
	}
	return api{}, "", errors.New("several servers are known: set DEPOZO_SERVER to the address of one")
}

// target also needs a repository, and returns its API path.
func (c *cmd) target() (api, string, error) {
	a, name, err := c.server()
	if err != nil {
		return a, "", err
	}
	if c.repo != "" {
		name = c.repo
	}
	if name == "" {
		return a, "", errors.New("which repository? Go into its folder or add --repo <name>")
	}
	return a, "/repos/" + url.PathEscape(name), nil
}

func (c *cmd) print(v any) error {
	e := json.NewEncoder(c.out)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func date(sec int64) string {
	if sec == 0 {
		return ""
	}
	return time.Unix(sec, 0).Format("2006-01-02 15:04")
}
