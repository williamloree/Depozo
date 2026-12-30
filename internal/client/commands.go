package client

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/williamloree/depozo/internal/gitx"
	"github.com/williamloree/depozo/internal/store"
)

const help = `Depozo, a minimal private Git forge.

  depozo login <address>              sign this computer in
  depozo logout
  depozo repo create [name] [--push]  create from this folder
  depozo repo list | clone <name> | import <address> [--name n] [--token t]
  depozo issue list | create [title] | view <n> | comment <n> [text] | close <n> | reopen <n>
  depozo pr list | create [title] | view <n> [--diff] | checkout <n> | comment <n> [text]
  depozo pr approve <n> | merge <n> [--squash] | close <n> | reopen <n>
  depozo ci status | logs [run]
  depozo release list | create <tag> [files...] [--title t] [--notes n]
  depozo backup > backup.tar.gz       whole server, owner only
  depozo mcp                          tools for Claude and others
  depozo version

  On the server: depozo serve | restore <file> | reset-password <name>

  --repo <name> picks a repository from anywhere, --json prints lists and views as JSON.
`

type command func(*cmd, []string) error

var commands = map[string]command{
	"login": login, "logout": logout, "credential": credential, "backup": backupAll, "mcp": serveMCP,
	"repo create": repoCreate, "repo list": repoList, "repo clone": repoClone, "repo import": repoImport,
	"issue list": list("issues"), "issue create": issueCreate, "issue view": view("issue"), "issue comment": comment, "issue close": state(false), "issue reopen": state(true),
	"pr list": list("pulls"), "pr create": prCreate, "pr view": view("pull"), "pr comment": comment, "pr close": state(false), "pr reopen": state(true),
	"pr checkout": prCheckout, "pr approve": prApprove, "pr merge": prMerge,
	"ci status": ciStatus, "ci logs": ciLogs,
	"release list": releaseList, "release create": releaseCreate,
}

// Main returns the exit code: 0 done, 1 failed, 2 wrong usage.
func Main(ctx context.Context, args []string, version string) int {
	clientVersion = version
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(help)
		return 0
	}
	run, rest := commands[args[0]], args[1:]
	if run == nil && len(args) > 1 {
		run, rest = commands[args[0]+" "+args[1]], args[2:]
	}
	if run == nil {
		fmt.Fprintf(os.Stderr, "depozo: unknown command %q\n\n%s", strings.Join(args, " "), help)
		return 2
	}
	c := &cmd{ctx: ctx, fs: flag.NewFlagSet("", flag.ContinueOnError), in: os.Stdin, out: os.Stdout}
	err := run(c, rest)
	var usage usageError
	if errors.As(err, &usage) {
		fmt.Fprintf(os.Stderr, "depozo: %v (see depozo help)\n", err)
		return 2
	} else if err != nil {
		fmt.Fprintln(os.Stderr, "depozo:", err)
		return 1
	}
	return 0
}

var clientVersion string

// ask reads one line; a password is not echoed on a terminal.
func (c *cmd) ask(question string, hidden bool, r *bufio.Reader) (string, error) {
	fmt.Fprint(os.Stderr, question)
	if fd := int(os.Stdin.Fd()); hidden && c.in == os.Stdin && term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	s, err := r.ReadString('\n')
	if err == io.EOF && s != "" {
		err = nil
	}
	return strings.TrimRight(s, "\r\n"), err
}

func login(c *cmd, args []string) error {
	if err := c.parse(args, 1, 1); err != nil {
		return err
	}
	server := strings.TrimRight(c.args[0], "/")
	if !strings.Contains(server, "://") {
		server = "https://" + server
	}
	u, err := url.Parse(server)
	if err != nil || u.Host == "" || u.Path != "" || u.User != nil {
		return usageError("give the address of the server, like https://code.example.com")
	}
	if h := u.Hostname(); u.Scheme != "https" && h != "localhost" && h != "127.0.0.1" {
		return errors.New("only https:// keeps your password safe")
	}
	r := bufio.NewReader(c.in)
	name, err := c.ask("Name: ", false, r)
	if err != nil {
		return err
	}
	password, err := c.ask("Password: ", true, r)
	if err != nil {
		return err
	}
	device, _ := os.Hostname()
	if device == "" {
		device = "computer"
	}
	var out struct{ Key string }
	if err := (api{ctx: c.ctx, server: server}).call("POST", "/login", m{"name": name, "password": password, "device": device}, &out); err != nil {
		return err
	}
	accounts, err := loadAccounts()
	if err != nil {
		return err
	}
	if old, ok := accounts[server]; ok {
		(api{c.ctx, server, old.Key}).call("POST", "/logout", nil, nil) // the previous key is useless now
	}
	accounts[server] = account{name, out.Key}
	if err := saveAccounts(accounts); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// The empty value removes the machine's other helpers for this address only.
	key := "credential." + server + ".helper"
	helper := "!'" + strings.ReplaceAll(filepath.ToSlash(exe), "'", `'\''`) + "' credential"
	if _, err := c.git("config", "--global", "--replace-all", key, ""); err != nil {
		return err
	}
	if _, err := c.git("config", "--global", "--add", key, helper); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Signed in to %s as %s. git push and git pull now work there.\n", server, name)
	return nil
}

func logout(c *cmd, args []string) error {
	if err := c.parse(args, 0, 0); err != nil {
		return err
	}
	a, _, err := c.server()
	if err != nil {
		return err
	}
	remote := a.call("POST", "/logout", nil, nil)
	accounts, err := loadAccounts()
	if err != nil {
		return err
	}
	delete(accounts, a.server)
	if err := saveAccounts(accounts); err != nil {
		return err
	}
	c.git("config", "--global", "--remove-section", "credential."+a.server)
	if remote != nil {
		return fmt.Errorf("signed out here, but the key may still exist on the server: %w", remote)
	}
	fmt.Fprintln(c.out, "Signed out of", a.server)
	return nil
}

// credential answers git, which calls it by itself: https://git-scm.com/docs/gitcredentials
func credential(c *cmd, args []string) error {
	if len(args) != 1 || args[0] != "get" {
		return nil
	}
	in := map[string]string{}
	for s := bufio.NewScanner(c.in); s.Scan() && s.Text() != ""; {
		k, v, _ := strings.Cut(s.Text(), "=")
		in[k] = v
	}
	accounts, err := loadAccounts()
	if err != nil {
		return err
	}
	if a, ok := accounts[in["protocol"]+"://"+in["host"]]; ok {
		fmt.Fprintf(c.out, "username=%s\npassword=%s\n", a.User, a.Key)
	}
	return nil
}

func backupAll(c *cmd, args []string) error {
	if err := c.parse(args, 0, 0); err != nil {
		return err
	}
	if c.out == os.Stdout && term.IsTerminal(int(os.Stdout.Fd())) {
		return usageError("send the backup to a file: depozo backup > backup.tar.gz")
	}
	a, _, err := c.server()
	if err != nil {
		return err
	}
	res, err := a.request("GET", "/backup", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	n, err := io.Copy(c.out, res.Body)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Saved %d MB. This file opens every repository and secret: keep it safe.\n", n>>20)
	return nil
}

func repoCreate(c *cmd, args []string) error {
	push := c.fs.Bool("push", false, "")
	description := c.fs.String("description", "", "")
	if err := c.parse(args, 0, 1); err != nil {
		return err
	}
	a, _, err := c.server()
	if err != nil {
		return err
	}
	top, inside := c.git("rev-parse", "--show-toplevel")
	name := ""
	if len(c.args) == 1 {
		name = c.args[0]
	} else if inside == nil {
		name = filepath.Base(top)
	} else {
		return usageError("give a name, or go into a git folder")
	}
	if *push {
		if inside != nil {
			return errors.New("--push needs a git folder: run git init and commit first")
		}
		if _, err := c.git("rev-parse", "--verify", "HEAD"); err != nil {
			return errors.New("nothing to push yet: commit first")
		}
	}
	_, has := c.git("remote", "get-url", "origin")
	if inside == nil && has == nil && *push {
		return errors.New("this folder already has an origin remote: remove it, or create without --push")
	}
	var repo store.Repo
	if err := a.call("POST", "/repos", m{"name": name, "description": *description}, &repo); err != nil {
		return err
	}
	address := a.server + "/" + repo.Name
	fmt.Fprintln(c.out, "Created", address)
	if inside != nil || has == nil {
		fmt.Fprintln(c.out, "Its git address is", address+".git")
		return nil
	}
	if _, err := c.git("remote", "add", "origin", address+".git"); err != nil {
		return err
	}
	if *push {
		return c.show("push", "-u", "origin", "HEAD")
	}
	return nil
}

func (c *cmd) table(rows func(w io.Writer)) error {
	w := tabwriter.NewWriter(c.out, 0, 4, 2, ' ', 0)
	rows(w)
	return w.Flush()
}

func repoList(c *cmd, args []string) error {
	if err := c.parse(args, 0, 0); err != nil {
		return err
	}
	a, _, err := c.server()
	if err != nil {
		return err
	}
	var repos []store.Repo
	if err := a.call("GET", "/repos", nil, &repos); err != nil || c.json {
		return errOr(err, func() error { return c.print(repos) })
	}
	return c.table(func(w io.Writer) {
		for _, r := range repos {
			fmt.Fprintf(w, "%s\t%s\t%s\n", r.Name, date(r.PushedAt), r.Description)
		}
	})
}

func errOr(err error, f func() error) error {
	if err != nil {
		return err
	}
	return f()
}

func repoClone(c *cmd, args []string) error {
	if err := c.parse(args, 1, 2); err != nil {
		return err
	}
	a, _, err := c.server()
	if err != nil {
		return err
	}
	return c.show(append([]string{"clone", "--", a.server + "/" + c.args[0] + ".git"}, c.args[1:]...)...)
}

func repoImport(c *cmd, args []string) error {
	name := c.fs.String("name", "", "")
	token := c.fs.String("token", os.Getenv("DEPOZO_IMPORT_TOKEN"), "")
	if err := c.parse(args, 1, 1); err != nil {
		return err
	}
	a, _, err := c.server()
	if err != nil {
		return err
	}
	var repo store.Repo
	if err := a.call("POST", "/import", m{"address": c.args[0], "name": *name, "token": *token}, &repo); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Imported", a.server+"/"+repo.Name)
	return nil
}

func list(what string) command {
	return func(c *cmd, args []string) error {
		closed := c.fs.Bool("closed", false, "")
		if err := c.parse(args, 0, 0); err != nil {
			return err
		}
		a, repo, err := c.target()
		if err != nil {
			return err
		}
		path := repo + "/" + what
		if *closed {
			path += "?state=closed"
		}
		var items []store.Item
		if err := a.call("GET", path, nil, &items); err != nil {
			return err
		}
		if c.json {
			return c.print(items)
		}
		return c.table(func(w io.Writer) {
			for _, i := range items {
				fmt.Fprintf(w, "#%d\t%s\t%s\t%s\t%s\n", i.Number, i.Title, i.Source, i.Author, date(i.CreatedAt))
			}
		})
	}
}

// text takes the argument, or everything piped in.
func (c *cmd) text(i int) (string, error) {
	if len(c.args) > i {
		return c.args[i], nil
	}
	if c.in == os.Stdin && term.IsTerminal(int(os.Stdin.Fd())) {
		return "", usageError("the text is missing")
	}
	b, err := io.ReadAll(c.in)
	return strings.TrimSpace(string(b)), err
}

func issueCreate(c *cmd, args []string) error {
	body := c.fs.String("body", "", "")
	if err := c.parse(args, 1, 1); err != nil {
		return err
	}
	a, repo, err := c.target()
	if err != nil {
		return err
	}
	var it store.Item
	if err := a.call("POST", repo+"/issues", m{"title": c.args[0], "body": *body}, &it); err != nil {
		return err
	}
	return c.made(a, repo, it)
}

func (c *cmd) made(a api, repo string, it store.Item) error {
	if c.json {
		return c.print(it)
	}
	fmt.Fprintf(c.out, "%s%s/%ss/%d\n", a.server, strings.TrimPrefix(repo, "/repos"), it.Kind, it.Number)
	return nil
}

func number(s string) (string, error) {
	s = strings.TrimPrefix(s, "#")
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return "", usageError("a number is expected, like 12")
	}
	return s, nil
}

// numbered parses "<n>" commands and finds their repository.
func (c *cmd) numbered(args []string, max int) (a api, repo, n string, err error) {
	if err = c.parse(args, 1, max); err != nil {
		return
	}
	if n, err = number(c.args[0]); err != nil {
		return
	}
	a, repo, err = c.target()
	return
}

type detail struct {
	Item     store.Item
	Comments []store.Comment
	Merge    *struct {
		Blocks, Conflicts, Approvals []string
		Run                          *store.Run
	}
	Files     []gitx.DiffFile
	Truncated bool
}

func view(kind string) command {
	return func(c *cmd, args []string) error {
		diff := c.fs.Bool("diff", false, "")
		a, repo, n, err := c.numbered(args, 1)
		if err != nil {
			return err
		}
		path := repo + "/items/" + n + "?kind=" + kind
		if *diff {
			path += "&diff=1"
		}
		if c.json {
			var raw any
			return errOr(a.call("GET", path, nil, &raw), func() error { return c.print(raw) })
		}
		var d detail
		if err := a.call("GET", path, nil, &d); err != nil {
			return err
		}
		i := d.Item
		fmt.Fprintf(c.out, "#%d %s [%s]\n%s, %s\n", i.Number, i.Title, i.State, i.Author, date(i.CreatedAt))
		if d.Merge != nil {
			fmt.Fprintf(c.out, "%s -> %s\n", i.Source, i.Target)
			if d.Merge.Run != nil {
				fmt.Fprintln(c.out, "CI:", d.Merge.Run.State)
			}
			for _, x := range d.Merge.Approvals {
				fmt.Fprintln(c.out, "Approved by", x)
			}
			if i.State == "open" {
				for _, b := range d.Merge.Blocks {
					fmt.Fprintln(c.out, "Blocked:", b)
				}
			}
			for _, f := range d.Merge.Conflicts {
				fmt.Fprintln(c.out, "  conflict in", f)
			}
		}
		if i.Body != "" {
			fmt.Fprintf(c.out, "\n%s\n", i.Body)
		}
		for _, f := range d.Files {
			fmt.Fprintf(c.out, "\n--- %s (+%d -%d)\n", f.Path, f.Add, f.Del)
			for _, l := range f.Lines {
				if l.Kind == "@" {
					fmt.Fprintln(c.out, l.Text)
				} else {
					fmt.Fprintln(c.out, l.Kind+l.Text)
				}
			}
		}
		for _, x := range d.Comments {
			where := ""
			if x.Path != "" {
				where = fmt.Sprintf(" on %s:%d", x.Path, x.Line)
			}
			fmt.Fprintf(c.out, "\n%s%s, %s\n%s\n", x.Author, where, date(x.CreatedAt), x.Body)
		}
		return nil
	}
}

func comment(c *cmd, args []string) error {
	a, repo, n, err := c.numbered(args, 2)
	if err != nil {
		return err
	}
	text, err := c.text(1)
	if err != nil {
		return err
	}
	return a.call("POST", repo+"/items/"+n+"/comments", m{"body": text}, nil)
}

func state(open bool) command {
	return func(c *cmd, args []string) error {
		a, repo, n, err := c.numbered(args, 1)
		if err != nil {
			return err
		}
		return a.call("POST", repo+"/items/"+n+"/state", m{"open": open}, nil)
	}
}

func prCreate(c *cmd, args []string) error {
	body := c.fs.String("body", "", "")
	target := c.fs.String("into", "", "")
	source := c.fs.String("from", "", "")
	if err := c.parse(args, 0, 1); err != nil {
		return err
	}
	a, repo, err := c.target()
	if err != nil {
		return err
	}
	if *source == "" {
		if *source, err = c.git("symbolic-ref", "--short", "HEAD"); err != nil {
			return errors.New("which branch? Add --from <branch>")
		}
	}
	title := ""
	if len(c.args) == 1 {
		title = c.args[0]
	} else if title, err = c.git("log", "-1", "--format=%s", *source, "--"); err != nil {
		return usageError("the title is missing")
	}
	var it store.Item
	if err := a.call("POST", repo+"/pulls", m{"source": *source, "target": *target, "title": title, "body": *body}, &it); err != nil {
		return err
	}
	return c.made(a, repo, it)
}

func prCheckout(c *cmd, args []string) error {
	_, _, n, err := c.numbered(args, 1)
	if err != nil {
		return err
	}
	if err := c.show("fetch", "origin", "refs/pull/"+n+"/head"); err != nil {
		return err
	}
	return c.show("checkout", "-B", "pr-"+n, "FETCH_HEAD")
}

// head fetches the last commit, which the server compares before it acts.
func head(a api, repo, n string) (string, error) {
	var d detail
	err := a.call("GET", repo+"/items/"+n+"?kind=pull", nil, &d)
	return d.Item.Head, err
}

func prApprove(c *cmd, args []string) error {
	a, repo, n, err := c.numbered(args, 1)
	if err != nil {
		return err
	}
	sha, err := head(a, repo, n)
	if err != nil {
		return err
	}
	return a.call("POST", repo+"/pulls/"+n+"/approve", m{"sha": sha}, nil)
}

func prMerge(c *cmd, args []string) error {
	squash := c.fs.Bool("squash", false, "")
	a, repo, n, err := c.numbered(args, 1)
	if err != nil {
		return err
	}
	sha, err := head(a, repo, n)
	if err != nil {
		return err
	}
	var it store.Item
	if err := a.call("POST", repo+"/pulls/"+n+"/merge", m{"sha": sha, "squash": *squash}, &it); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Merged #%d into %s (%.7s)\n", it.Number, it.Target, it.Merged)
	return nil
}

func ciStatus(c *cmd, args []string) error {
	branch := c.fs.String("branch", "", "")
	if err := c.parse(args, 0, 0); err != nil {
		return err
	}
	a, repo, err := c.target()
	if err != nil {
		return err
	}
	var runs []store.Run
	if err := a.call("GET", repo+"/runs?branch="+url.QueryEscape(*branch), nil, &runs); err != nil {
		return err
	}
	if c.json {
		return c.print(runs)
	}
	return c.table(func(w io.Writer) {
		for _, r := range runs {
			fmt.Fprintf(w, "%d\t%s\t%s\t%.7s\t%s\n", r.ID, r.State, r.Branch, r.SHA, date(r.CreatedAt))
		}
	})
}

// ciLogs follows a run until it ends, and fails when the run failed.
func ciLogs(c *cmd, args []string) error {
	if err := c.parse(args, 0, 1); err != nil {
		return err
	}
	a, repo, err := c.target()
	if err != nil {
		return err
	}
	id := ""
	if len(c.args) == 1 {
		if id, err = number(c.args[0]); err != nil {
			return err
		}
	} else {
		var runs []store.Run
		if err := a.call("GET", repo+"/runs", nil, &runs); err != nil {
			return err
		}
		if len(runs) == 0 {
			return errors.New("no CI run yet")
		}
		id = fmt.Sprint(runs[0].ID)
	}
	for from := int64(0); ; {
		res, err := a.request("GET", fmt.Sprintf("%s/runs/%s/log?from=%d", repo, id, from), nil)
		if err != nil {
			return err
		}
		n, err := io.Copy(c.out, res.Body)
		res.Body.Close()
		if err != nil {
			return err
		}
		from += n
		switch res.Header.Get("X-Run-State") {
		case "passed":
			return nil
		case "failed":
			return errors.New("the run failed")
		}
		select {
		case <-c.ctx.Done():
			return c.ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func releaseList(c *cmd, args []string) error {
	if err := c.parse(args, 0, 0); err != nil {
		return err
	}
	a, repo, err := c.target()
	if err != nil {
		return err
	}
	var rels []store.Release
	if err := a.call("GET", repo+"/releases", nil, &rels); err != nil {
		return err
	}
	if c.json {
		return c.print(rels)
	}
	return c.table(func(w io.Writer) {
		for _, r := range rels {
			fmt.Fprintf(w, "%s\t%s\t%d files\t%s\n", r.Tag, r.Title, len(r.Assets), date(r.CreatedAt))
		}
	})
}

func releaseCreate(c *cmd, args []string) error {
	title := c.fs.String("title", "", "")
	notes := c.fs.String("notes", "", "")
	if err := c.parse(args, 1, 100); err != nil {
		return err
	}
	a, repo, err := c.target()
	if err != nil {
		return err
	}
	tag, files := c.args[0], c.args[1:]
	for _, f := range files { // fail before anything is published
		if st, err := os.Stat(f); err != nil {
			return err
		} else if !st.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file", f)
		}
	}
	if err := a.call("POST", repo+"/releases", m{"tag": tag, "title": *title, "notes": *notes}, nil); err != nil {
		return err
	}
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		res, err := a.request("PUT", repo+"/releases/"+url.PathEscape(tag)+"/"+url.PathEscape(filepath.Base(name)), f)
		f.Close()
		if err != nil {
			return fmt.Errorf("the release exists, but %s was not sent: %w", name, err)
		}
		res.Body.Close()
		fmt.Fprintln(c.out, "Sent", filepath.Base(name))
	}
	fmt.Fprintf(c.out, "%s%s/releases\n", a.server, strings.TrimPrefix(repo, "/repos"))
	return nil
}
