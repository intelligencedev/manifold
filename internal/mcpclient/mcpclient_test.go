package mcpclient

import (
	"context"
	"net/http"
	"testing"
	"time"

	"manifold/internal/config"

	mcppkg "github.com/modelcontextprotocol/go-sdk/mcp"
)

// We'll test that sanitizeName works and that RegisterFromConfig skips bad servers.
func TestSanitizeName(t *testing.T) {
	in := "server:name/with spaces"
	out := sanitizeName(in)
	if out == in {
		t.Fatalf("expected change, got same: %s", out)
	}
	if out == "" {
		t.Fatalf("unexpected empty")
	}
}

func TestRegisterFromConfig_SkipsEmpty(t *testing.T) {
	m := NewManager()
	// Empty config should be fine
	var cfg config.MCPConfig
	if err := m.RegisterFromConfig(context.Background(), nil, cfg); err != nil {
		t.Fatalf("RegisterFromConfig returned error: %v", err)
	}
	_ = m
}

func TestMCPTool_Name(t *testing.T) {
	tool := &mcpTool{server: "s", session: nil, tool: &mcppkg.Tool{Name: "t", Description: "d"}}
	if n := tool.Name(); n == "" {
		t.Fatalf("empty name")
	}
}

func TestBuildMCPHTTPClient_DefaultTimeout(t *testing.T) {
	client := buildMCPHTTPClient(config.MCPServerConfig{URL: "https://example.com/mcp"})
	if client.Timeout != 30*time.Second {
		t.Fatalf("expected default timeout of 30s, got %s", client.Timeout)
	}
}

func TestBuildMCPHTTPClientDoesNotInventOrigin(t *testing.T) {
	t.Parallel()

	client := buildMCPHTTPClient(config.MCPServerConfig{URL: "http://127.0.0.1:8000/mcp"})
	rt, ok := client.Transport.(*headerRoundTripper)
	if !ok {
		t.Fatalf("transport = %T, want *headerRoundTripper", client.Transport)
	}
	if rt.origin != "" {
		t.Fatalf("origin = %q, want empty; an invented web origin can trigger local MCP DNS-rebinding protection", rt.origin)
	}
}

func TestBuildMCPHTTPClientPreservesConfiguredOrigin(t *testing.T) {
	t.Parallel()

	client := buildMCPHTTPClient(config.MCPServerConfig{
		URL:    "https://example.com/mcp",
		Origin: " https://client.example ",
	})
	rt, ok := client.Transport.(*headerRoundTripper)
	if !ok {
		t.Fatalf("transport = %T, want *headerRoundTripper", client.Transport)
	}
	if rt.origin != "https://client.example" {
		t.Fatalf("origin = %q, want configured origin", rt.origin)
	}
}

// One unreachable remote MCP server used to hold startup for ~90s: a host that
// drops packets never refuses the connection, so each dial rode the full 30s
// request timeout. The handshake is capped separately from the request, which
// tool calls legitimately need to be long.
func TestBuildMCPHTTPClient_CapsDialHandshake(t *testing.T) {
	if mcpDialer.Timeout != 3*time.Second {
		t.Fatalf("dial timeout = %s, want 3s", mcpDialer.Timeout)
	}
	client := buildMCPHTTPClient(config.MCPServerConfig{URL: "https://example.com/mcp"})
	rt, ok := client.Transport.(*headerRoundTripper)
	if !ok {
		t.Fatalf("transport = %T, want *headerRoundTripper", client.Transport)
	}
	transport, ok := rt.base.(*http.Transport)
	if !ok {
		t.Fatalf("base transport = %T, want *http.Transport", rt.base)
	}
	if transport.DialContext == nil {
		t.Fatal("DialContext is nil: the transport fell back to the default dialer, which has no handshake cap")
	}
	// The request timeout must stay generous; capping it would break long tool calls.
	if client.Timeout != defaultRemoteMCPHTTPTimeout {
		t.Fatalf("request timeout = %s, want %s", client.Timeout, defaultRemoteMCPHTTPTimeout)
	}
}

func TestMCPToolTitleUsesToolTitleAndAnnotations(t *testing.T) {
	t.Parallel()

	tool := &mcpTool{server: "s", tool: &mcppkg.Tool{Name: "t", Title: "Readable Tool"}}
	if got := tool.JSONSchema()["title"]; got != "Readable Tool" {
		t.Fatalf("title = %#v", got)
	}

	tool = &mcpTool{server: "s", tool: &mcppkg.Tool{Name: "t", Annotations: &mcppkg.ToolAnnotations{Title: "Annotated Tool"}}}
	if got := tool.JSONSchema()["title"]; got != "Annotated Tool" {
		t.Fatalf("annotation title = %#v", got)
	}
}
