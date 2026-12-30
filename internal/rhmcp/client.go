// Package rhmcp is the only way Go code in this module talks to the Robinhood
// MCP server. Every tool call passes guard.Check first; the underlying MCP
// session is never exposed, so callers cannot bypass the read-only policy.
package rhmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/JHove02/robinhood-reporter/internal/guard"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Endpoint is the Robinhood MCP server URL.
const Endpoint = "https://agent.robinhood.com/mcp/trading"

// Client is a guarded, read-only Robinhood MCP client.
type Client struct {
	session *mcp.ClientSession
}

// Connect opens a session using the given OAuth handler.
func Connect(ctx context.Context, h auth.OAuthHandler) (*Client, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "robinhood-reporter", Version: "0.1.0"}, nil)
	t := &mcp.StreamableClientTransport{
		Endpoint:             Endpoint,
		OAuthHandler:         h,
		DisableStandaloneSSE: true, // request/response only
	}
	s, err := c.Connect(ctx, t, nil)
	if err != nil {
		return nil, fmt.Errorf("rhmcp: connect: %w", err)
	}
	return &Client{session: s}, nil
}

// Close ends the session.
func (c *Client) Close() error { return c.session.Close() }

// ToolNames lists the server's tools. Listing is harmless; calling is guarded.
func (c *Client) ToolNames(ctx context.Context) ([]string, error) {
	var names []string
	for tool, err := range c.session.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("rhmcp: list tools: %w", err)
		}
		names = append(names, tool.Name)
	}
	return names, nil
}

// ToolSchema returns a tool's description and input schema from the server's
// tool list. Like ToolNames it only lists tools; it never calls one, so it is
// safe for tools the guard denies (e.g. to learn an order tool's parameters).
func (c *Client) ToolSchema(ctx context.Context, name string) (string, json.RawMessage, error) {
	for tool, err := range c.session.Tools(ctx, nil) {
		if err != nil {
			return "", nil, fmt.Errorf("rhmcp: list tools: %w", err)
		}
		if tool.Name != name && guard.ServerPrefix+tool.Name != name {
			continue
		}
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return "", nil, fmt.Errorf("rhmcp: %s: encode schema: %w", name, err)
		}
		return tool.Description, raw, nil
	}
	return "", nil, fmt.Errorf("rhmcp: no tool named %q on the server", name)
}

// Call invokes a read-only tool and returns its JSON payload. It refuses any
// tool the guard does not Allow, before anything is sent to the server.
func (c *Client) Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	if err := guard.Check(tool); err != nil {
		return nil, err
	}
	res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("rhmcp: %s: %w", tool, err)
	}
	text := textOf(res)
	if res.IsError {
		return nil, fmt.Errorf("rhmcp: %s returned an error: %s", tool, text)
	}
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			return nil, fmt.Errorf("rhmcp: %s: encode structured content: %w", tool, err)
		}
		return raw, nil
	}
	if !json.Valid([]byte(text)) {
		return nil, fmt.Errorf("rhmcp: %s returned non-JSON content: %.200s", tool, text)
	}
	return json.RawMessage(text), nil
}

func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}
