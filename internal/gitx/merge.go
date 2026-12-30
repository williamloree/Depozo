package gitx

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

var (
	ErrMoved    = errors.New("the branch has changed, reload and try again")
	ErrConflict = errors.New("the branches conflict")
)

// TryMerge returns the merged tree, or the conflicting files.
func (r Repo) TryMerge(ctx context.Context, target, head string) (string, []string, error) {
	out, err := r.run(ctx, "merge-tree", "--write-tree", "-z", "--name-only", "--no-messages", target, head)
	parts := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && len(parts) > 1 {
		return "", parts[1:], nil
	}
	return parts[0], nil, err
}

type Merge struct {
	Branch, Target, Head string // Target is the commit the branch must still point to
	Message              string
	Squash               bool
	Author, Committer    string // names
	Mail                 string // host used for both addresses
}

func (r Repo) Merge(ctx context.Context, m Merge) (string, error) {
	tree, conflicts, err := r.TryMerge(ctx, m.Target, m.Head)
	if err != nil {
		return "", err
	}
	if conflicts != nil {
		return "", ErrConflict
	}
	args := []string{"commit-tree", tree, "-p", m.Target}
	if !m.Squash {
		args = append(args, "-p", m.Head)
	}
	c := r.Command(ctx, args...)
	c.Env = append(c.Env, "GIT_AUTHOR_NAME="+m.Author, "GIT_AUTHOR_EMAIL="+m.Author+"@"+m.Mail, "GIT_COMMITTER_NAME="+m.Committer, "GIT_COMMITTER_EMAIL="+m.Committer+"@"+m.Mail)
	c.Stdin = strings.NewReader(m.Message)
	out, err := c.Output()
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(string(out))
	if _, err := r.run(ctx, "update-ref", "refs/heads/"+m.Branch, sha, m.Target); err != nil {
		return "", ErrMoved
	}
	return sha, nil
}

// KeepPull pins the commits of a pull request after its branch is gone.
func (r Repo) KeepPull(ctx context.Context, number, sha string) error {
	_, err := r.run(ctx, "update-ref", "refs/pull/"+number+"/head", sha)
	return err
}
