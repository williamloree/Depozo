package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noInput struct{}

type listInput struct {
	Repo   string `json:"repo" jsonschema:"repository name"`
	Closed bool   `json:"closed,omitempty" jsonschema:"list closed ones instead of open ones"`
}

type itemInput struct {
	Repo   string `json:"repo" jsonschema:"repository name"`
	Number int    `json:"number" jsonschema:"issue or pull request number"`
}

type fileInput struct {
	Repo string `json:"repo" jsonschema:"repository name"`
	Path string `json:"path,omitempty" jsonschema:"file or folder, empty for the root"`
	Ref  string `json:"ref,omitempty" jsonschema:"branch, tag or commit, default is the main branch"`
}

type issueInput struct {
	Repo  string `json:"repo" jsonschema:"repository name"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty" jsonschema:"Markdown"`
}

type pullInput struct {
	Repo   string `json:"repo" jsonschema:"repository name"`
	Source string `json:"source" jsonschema:"branch to merge, already pushed"`
	Target string `json:"target,omitempty" jsonschema:"default is the main branch"`
	Title  string `json:"title"`
	Body   string `json:"body,omitempty" jsonschema:"Markdown"`
}

type commentInput struct {
	Repo   string `json:"repo" jsonschema:"repository name"`
	Number int    `json:"number" jsonschema:"issue or pull request number"`
	Body   string `json:"body" jsonschema:"Markdown"`
	Path   string `json:"path,omitempty" jsonschema:"to comment on one line of a pull request: the file"`
	Line   int    `json:"line,omitempty" jsonschema:"line number"`
	Side   string `json:"side,omitempty" jsonschema:"new or old, default new"`
}

type logInput struct {
	Repo string `json:"repo" jsonschema:"repository name"`
	Run  int64  `json:"run,omitempty" jsonschema:"run id, default is the last run"`
}

// tool registers a function whose result is sent back as JSON text.
func tool[In any](s *mcp.Server, name, description string, writes bool, f func(context.Context, In) (any, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !writes}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			v, err := f(ctx, in)
			if err != nil {
				return nil, nil, err
			}
			text, ok := v.(string)
			if !ok {
				b, err := json.Marshal(v)
				if err != nil {
					return nil, nil, err
				}
				text = string(b)
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
		})
}

// newMCP offers reading, and adding issues, pull requests and comments. Nothing merges, deletes or changes settings.
func newMCP(a api) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "depozo", Version: clientVersion}, nil)
	call := func(ctx context.Context, method, path string, in any) (any, error) {
		a := a
		a.ctx = ctx
		var out any
		err := a.call(method, path, in, &out)
		return out, err
	}
	at := func(repo string) string { return "/repos/" + url.PathEscape(repo) }

	tool(s, "list_repos", "List the repositories you can read.", false, func(ctx context.Context, _ noInput) (any, error) {
		return call(ctx, "GET", "/repos", nil)
	})
	tool(s, "read_file", "Read a text file, or list a folder.", false, func(ctx context.Context, in fileInput) (any, error) {
		return call(ctx, "GET", at(in.Repo)+"/file?ref="+url.QueryEscape(in.Ref)+"&path="+url.QueryEscape(in.Path), nil)
	})
	for name, what := range map[string]string{"list_issues": "issues", "list_pulls": "pulls"} {
		tool(s, name, "List "+what+".", false, func(ctx context.Context, in listInput) (any, error) {
			q := ""
			if in.Closed {
				q = "?state=closed"
			}
			return call(ctx, "GET", at(in.Repo)+"/"+what+q, nil)
		})
	}
	tool(s, "get_issue", "Read an issue and its comments.", false, func(ctx context.Context, in itemInput) (any, error) {
		return call(ctx, "GET", fmt.Sprintf("%s/items/%d?kind=issue", at(in.Repo), in.Number), nil)
	})
	tool(s, "get_pull", "Read a pull request: comments, changed lines, CI state and what blocks the merge.", false, func(ctx context.Context, in itemInput) (any, error) {
		return call(ctx, "GET", fmt.Sprintf("%s/items/%d?kind=pull&diff=1", at(in.Repo), in.Number), nil)
	})
	tool(s, "create_issue", "Create an issue.", true, func(ctx context.Context, in issueInput) (any, error) {
		return call(ctx, "POST", at(in.Repo)+"/issues", in)
	})
	tool(s, "create_pull", "Open a pull request from a pushed branch.", true, func(ctx context.Context, in pullInput) (any, error) {
		return call(ctx, "POST", at(in.Repo)+"/pulls", in)
	})
	tool(s, "add_comment", "Comment on an issue or a pull request, or on one changed line.", true, func(ctx context.Context, in commentInput) (any, error) {
		if in.Path != "" && in.Side == "" {
			in.Side = "new"
		}
		return call(ctx, "POST", fmt.Sprintf("%s/items/%d/comments", at(in.Repo), in.Number), in)
	})
	tool(s, "get_ci_log", "Read the end of a CI log.", false, func(ctx context.Context, in logInput) (any, error) {
		a := a
		a.ctx = ctx
		if in.Run == 0 {
			var runs []struct{ ID int64 }
			if err := a.call("GET", at(in.Repo)+"/runs", nil, &runs); err != nil {
				return nil, err
			}
			if len(runs) == 0 {
				return "No CI run yet.", nil
			}
			in.Run = runs[0].ID
		}
		res, err := a.request("GET", fmt.Sprintf("%s/runs/%d/log", at(in.Repo), in.Run), nil)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if n := len(b) - 50_000; n > 0 {
			b = b[n:]
		}
		return fmt.Sprintf("Run %d: %s\n%s", in.Run, res.Header.Get("X-Run-State"), b), err
	})
	return s
}

func serveMCP(c *cmd, args []string) error {
	if err := c.parse(args, 0, 0); err != nil {
		return err
	}
	a, _, err := c.server()
	if err != nil {
		return err
	}
	return newMCP(a).Run(c.ctx, &mcp.StdioTransport{})
}
