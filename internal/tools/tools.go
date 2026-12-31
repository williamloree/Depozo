// Package tools is the MCP server: what an assistant can do with Depozo, over its JSON API.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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

type projectInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Code        bool   `json:"repository" jsonschema:"true to get an empty Git repository, false for a project that only runs images"`
}

type appInput struct {
	Project     string `json:"project" jsonschema:"name of the new project"`
	Description string `json:"description,omitempty"`
	Image       string `json:"image" jsonschema:"public Docker image, like nginx:alpine"`
	Port        int    `json:"port,omitempty" jsonschema:"port the application listens on, default is the one in EXPOSE"`
	Postgres    bool   `json:"postgres,omitempty" jsonschema:"add a Postgres database, its address is in DATABASE_URL"`
	Folders     string `json:"folders,omitempty" jsonschema:"folders to keep between versions, one per line"`
	Vars        string `json:"variables,omitempty" jsonschema:"one NAME=value per line; {url} becomes the address"`
}

type serviceInput struct {
	Project string `json:"project"`
	Service string `json:"service" jsonschema:"environment name, like prod or dev"`
}

type powerInput struct {
	Project string `json:"project"`
	Service string `json:"service" jsonschema:"environment name, like prod or dev"`
	Do      string `json:"do" jsonschema:"start, stop or restart"`
}

type serviceLogInput struct {
	Project   string `json:"project"`
	Service   string `json:"service" jsonschema:"environment name, like prod or dev"`
	Container string `json:"container,omitempty" jsonschema:"default is the one visitors reach"`
}

type scheduleInput struct {
	Project   string `json:"project"`
	Service   string `json:"service" jsonschema:"environment name, like prod or dev"`
	Name      string `json:"name"`
	Command   string `json:"command" jsonschema:"runs with sh in a container of the service"`
	Cron      string `json:"cron" jsonschema:"minute hour day month weekday, in the time of the server"`
	Container string `json:"container,omitempty" jsonschema:"default is the one visitors reach"`
}

// Do sends one request to the API of Depozo, with the key of the person.
type Do func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error)

// Error reads why the API refused.
func Error(res *http.Response) error {
	defer res.Body.Close()
	var e struct{ Error string }
	json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&e)
	if e.Error == "" {
		e.Error = "the server answered " + res.Status + ", check the address"
	}
	return errors.New(e.Error)
}

// New offers reading, adding, and running what exists. Nothing merges, deletes or changes settings.
func New(version string, do Do) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "depozo", Version: version}, nil)
	call := func(ctx context.Context, method, path string, in any) (any, error) {
		var body io.Reader
		if in != nil {
			b, err := json.Marshal(in)
			if err != nil {
				return nil, err
			}
			body = bytes.NewReader(b)
		}
		res, err := do(ctx, method, path, body)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		var out any
		err = json.NewDecoder(res.Body).Decode(&out)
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
		if in.Run == 0 {
			v, err := call(ctx, "GET", at(in.Repo)+"/runs", nil)
			if err != nil {
				return nil, err
			}
			runs, _ := v.([]any)
			if len(runs) == 0 {
				return "No CI run yet.", nil
			}
			run, _ := runs[0].(map[string]any)
			id, _ := run["id"].(float64)
			in.Run = int64(id)
		}
		res, err := do(ctx, "GET", fmt.Sprintf("%s/runs/%d/log", at(in.Repo), in.Run), nil)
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
	service := func(project, name string) string { return at(project) + "/services/" + url.PathEscape(name) }
	tool(s, "list_services", "List what a project has online: state, address, branch or image.", false, func(ctx context.Context, in struct {
		Project string `json:"project"`
	}) (any, error) {
		return call(ctx, "GET", at(in.Project)+"/services", nil)
	})
	tool(s, "create_project", "Create a project.", true, func(ctx context.Context, in projectInput) (any, error) {
		return call(ctx, "POST", "/repos", map[string]any{"name": in.Name, "description": in.Description, "bare": !in.Code})
	})
	tool(s, "create_app", "Create a project that runs a public Docker image, and put it online. Server owner only.", true, func(ctx context.Context, in appInput) (any, error) {
		f := map[string]string{"project": in.Project, "description": in.Description, "name": "prod", "kind": "image", "source": in.Image, "folders": in.Folders, "vars": in.Vars}
		if in.Port != 0 {
			f["port"] = fmt.Sprint(in.Port)
		}
		if in.Postgres {
			f["postgres"] = "1"
		}
		return call(ctx, "POST", "/apps", f)
	})
	tool(s, "deploy", "Deploy the newest version of a service.", true, func(ctx context.Context, in serviceInput) (any, error) {
		return call(ctx, "POST", service(in.Project, in.Service)+"/deploy", map[string]string{})
	})
	tool(s, "power", "Start, stop or restart a service.", true, func(ctx context.Context, in powerInput) (any, error) {
		return call(ctx, "POST", service(in.Project, in.Service)+"/power", map[string]string{"do": in.Do})
	})
	tool(s, "read_logs", "Read the last 300 lines written by a service. Its variables are hidden.", false, func(ctx context.Context, in serviceLogInput) (any, error) {
		return call(ctx, "GET", service(in.Project, in.Service)+"/logs?service="+url.QueryEscape(in.Container), nil)
	})
	tool(s, "list_schedules", "List the scheduled tasks of a service.", false, func(ctx context.Context, in serviceInput) (any, error) {
		return call(ctx, "GET", service(in.Project, in.Service)+"/schedules", nil)
	})
	tool(s, "create_schedule", "Schedule a command in a container of a service.", true, func(ctx context.Context, in scheduleInput) (any, error) {
		return call(ctx, "POST", service(in.Project, in.Service)+"/schedules", map[string]string{"name": in.Name, "command": in.Command, "cron": in.Cron, "service": in.Container})
	})
	tool(s, "server_state", "Processor, memory, disk and uptime of the server. Server owner only.", false, func(ctx context.Context, _ noInput) (any, error) {
		return call(ctx, "GET", "/server", nil)
	})
	return s
}
