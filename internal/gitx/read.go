package gitx

import (
	"bufio"
	"context"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Entry struct {
	Name, Mode, Type, SHA string
	Size                  int64
}

func (e Entry) Dir() bool { return e.Type == "tree" }

func (r Repo) Tree(ctx context.Context, sha, path string) ([]Entry, error) {
	args := []string{"--literal-pathspecs", "ls-tree", "-z", "--long", sha}
	if path != "" {
		args = append(args, "--", path+"/")
	}
	out, err := r.run(ctx, args...)
	if err != nil {
		return nil, err
	}
	var dirs, files []Entry
	for rec := range strings.SplitSeq(out, "\x00") {
		meta, name, ok := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 {
			continue
		}
		e := Entry{Name: name[strings.LastIndex(name, "/")+1:], Mode: f[0], Type: f[1], SHA: f[2], Size: atoi(f[3])}
		if e.Dir() {
			dirs = append(dirs, e)
		} else {
			files = append(files, e)
		}
	}
	if path != "" && len(dirs)+len(files) == 0 {
		return nil, ErrNotFound
	}
	return append(dirs, files...), nil
}

// Blob returns at most max bytes of a file, and its full size.
func (r Repo) Blob(ctx context.Context, sha, path string, max int64) (string, int64, error) {
	spec := sha + ":" + path
	if path == "" || strings.ContainsAny(path, "\n\x00") {
		return "", 0, ErrNotFound
	}
	out, err := r.run(ctx, "cat-file", "-s", spec)
	if err != nil {
		return "", 0, ErrNotFound
	}
	data, _, err := r.runMax(ctx, max, "cat-file", "blob", spec)
	if err != nil {
		return "", 0, ErrNotFound
	}
	return data, atoi(strings.TrimSpace(out)), nil
}

type Commit struct {
	SHA     string `json:"sha"`
	Author  string `json:"author"`
	Time    int64  `json:"time"`
	Subject string `json:"subject"`
	Body    string `json:"body,omitempty"`
	Parents []string
}

func (r Repo) Log(ctx context.Context, revRange string, skip, n int) ([]Commit, error) {
	out, err := r.run(ctx, "log", "--format=%x1e%H%x00%an%x00%at%x00%s%x00%b%x00%P%x00", "--skip="+strconv.Itoa(skip), "-n", strconv.Itoa(n), "--end-of-options", revRange, "--")
	if err != nil {
		return nil, err
	}
	commits := []Commit{}
	for rec := range strings.SplitSeq(out, "\x1e") {
		f := strings.Split(rec, "\x00")
		if len(f) >= 6 {
			commits = append(commits, Commit{f[0], f[1], atoi(f[2]), f[3], strings.TrimSpace(f[4]), strings.Fields(f[5])})
		}
	}
	return commits, nil
}

type DiffLine struct {
	Kind     string // " ", "+", "-", "@"
	Old, New int
	Text     string
}

type DiffFile struct {
	Path, OldPath string
	Status        string // added, deleted, renamed, or empty
	Binary        bool
	Add, Del      int
	Lines         []DiffLine
}

const maxDiff = 1 << 20

// Diff compares two commits; from may be empty to show a first commit.
func (r Repo) Diff(ctx context.Context, from, to string) ([]DiffFile, bool, error) {
	args := []string{"-c", "core.quotePath=false", "diff-tree", "-r", "-p", "-M", "--no-commit-id", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/"}
	if from == "" {
		args = append(args, "--root", to)
	} else {
		args = append(args, from, to)
	}
	out, cut, err := r.runMax(ctx, maxDiff, args...)
	if err != nil {
		return nil, false, err
	}
	return parseDiff(out), cut, nil
}

var hunkRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func parseDiff(s string) []DiffFile {
	var files []DiffFile
	var f *DiffFile
	var old, new, oldLeft, newLeft int
	for l := range strings.Lines(s) {
		l = strings.TrimSuffix(l, "\n")
		if f != nil && (oldLeft > 0 || newLeft > 0) && l != "" {
			d := DiffLine{Kind: l[:1], Text: l[1:]}
			switch l[0] {
			case '+':
				d.New = new
				new++
				newLeft--
				f.Add++
			case '-':
				d.Old = old
				old++
				oldLeft--
				f.Del++
			case ' ':
				d.Old, d.New = old, new
				old++
				new++
				oldLeft--
				newLeft--
			default: // "\ No newline at end of file"
				continue
			}
			f.Lines = append(f.Lines, d)
			continue
		}
		if rest, ok := strings.CutPrefix(l, "diff --git "); ok {
			files = append(files, DiffFile{})
			f = &files[len(files)-1]
			if h := len(rest) / 2; len(rest)%2 == 1 && !strings.HasPrefix(rest, `"`) { // "a/x b/x"
				f.Path = strings.TrimPrefix(rest[h+1:], "b/")
			}
			continue
		}
		if f == nil {
			continue
		}
		if m := hunkRe.FindStringSubmatch(l); m != nil {
			count := func(s string) int {
				if s == "" {
					return 1
				}
				return int(atoi(s))
			}
			old, oldLeft, new, newLeft = int(atoi(m[1])), count(m[2]), int(atoi(m[3])), count(m[4])
			f.Lines = append(f.Lines, DiffLine{Kind: "@", Text: l})
			continue
		}
		key, val, _ := strings.Cut(l, " ")
		switch {
		case key == "+++" && val != "/dev/null":
			f.Path = strings.TrimPrefix(unquote(val), "b/")
		case key == "---" && val != "/dev/null":
			f.Path = strings.TrimPrefix(unquote(val), "a/")
		case key == "new":
			f.Status = "added"
			if strings.HasPrefix(val, "mode") {
				f.Status = ""
			}
		case key == "deleted":
			f.Status = "deleted"
		case strings.HasPrefix(l, "rename from "):
			f.Status, f.OldPath = "renamed", unquote(l[12:])
		case strings.HasPrefix(l, "rename to "):
			f.Path = unquote(l[10:])
		case key == "Binary":
			f.Binary = true
		}
	}
	return files
}

func unquote(s string) string {
	s = strings.TrimSuffix(s, "\t") // git adds a tab after names with spaces
	if u, err := strconv.Unquote(s); err == nil && strings.HasPrefix(s, `"`) {
		return u
	}
	return s
}

func (r Repo) MergeBase(ctx context.Context, a, b string) (string, error) {
	out, err := r.run(ctx, "merge-base", a, b)
	if err != nil {
		return "", ErrNotFound
	}
	return strings.TrimSpace(out), nil
}

func (r Repo) IsAncestor(ctx context.Context, a, b string) bool {
	_, err := r.run(ctx, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// Archive streams the files of a commit as tar.
func (r Repo) Archive(ctx context.Context, sha string, w io.Writer) error {
	c := r.Command(ctx, "archive", "--format=tar", sha)
	c.Stdout = w
	return c.Run()
}

// LastCommits finds the newest commit that touched each entry of a folder.
// shortcut: looks at the 1,000 newest commits, older entries stay blank; add a commit-graph walk if that annoys.
func (r Repo) LastCommits(ctx context.Context, sha, dir string, entries []Entry) (map[string]Commit, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := []string{"--literal-pathspecs", "-c", "core.quotePath=false", "log", "--no-renames", "--name-only", "-n", "1000", "--format=%x1e%H%x00%an%x00%at%x00%s", "--end-of-options", sha, "--"}
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
		args = append(args, prefix)
	}
	c := r.Command(ctx, args...)
	pipe, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	for _, e := range entries {
		missing[e.Name] = true
	}
	found := map[string]Commit{}
	var last Commit
	lines := bufio.NewScanner(pipe)
	lines.Buffer(nil, 1<<20)
	for len(missing) > 0 && lines.Scan() {
		l := lines.Text()
		if rec, ok := strings.CutPrefix(l, "\x1e"); ok {
			if f := strings.Split(rec, "\x00"); len(f) == 4 {
				last = Commit{SHA: f[0], Author: f[1], Time: atoi(f[2]), Subject: f[3]}
			}
			continue
		}
		name, ok := strings.CutPrefix(unquote(l), prefix)
		name, _, _ = strings.Cut(name, "/")
		if ok && missing[name] {
			delete(missing, name)
			found[name] = last
		}
	}
	early := len(missing) == 0
	cancel()
	if err := c.Wait(); err != nil && !early && ctx.Err() == nil {
		return found, err
	}
	return found, lines.Err()
}

func (r Repo) CountCommits(ctx context.Context, sha string) (int64, error) {
	out, err := r.run(ctx, "rev-list", "--count", "--end-of-options", sha)
	return atoi(out), err
}
