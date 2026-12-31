package client

import (
	"context"
	"io"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/williamloree/depozo/internal/tools"
)

func newMCP(a api) *mcp.Server {
	return tools.New(clientVersion, func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
		a := a
		a.ctx = ctx
		return a.request(method, path, body)
	})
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
