package mcpclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	mcppkg "github.com/modelcontextprotocol/go-sdk/mcp"

	"manifold/internal/config"
	"manifold/internal/tools"
	"manifold/internal/version"
)

const defaultRemoteMCPHTTPTimeout = 30 * time.Second

// defaultMCPDialTimeout caps the TCP handshake for remote MCP servers. A host
// that drops packets — a LAN box that is powered off, say — never refuses the
// connection, so the dial used to ride the full request timeout above: one
// unreachable server turned every startup into a ~90s wait (three 30s attempts)
// before the HTTP listener opened. Only the handshake is capped here; tool
// calls can legitimately run long, so the request timeout is left alone.
const defaultMCPDialTimeout = 3 * time.Second

// mcpDialer carries that cap. It is a package-level value so a test can pin the
// timeout without opening a socket, and so replacing the Transport literal
// cannot silently drop the cap.
var mcpDialer = &net.Dialer{
	Timeout:   defaultMCPDialTimeout,
	KeepAlive: 30 * time.Second,
}

// Manager holds active MCP client sessions and generated tool wrappers.
// mu guards the maps; it is never held while connecting or closing sessions.
type Manager struct {
	mu        sync.Mutex
	sessions  map[string]*mcppkg.ClientSession
	toolNames map[string][]string
	failures  map[string]string
}

// NewManager creates a new Manager.
func NewManager() *Manager {
	return &Manager{
		sessions:  map[string]*mcppkg.ClientSession{},
		toolNames: map[string][]string{},
		failures:  map[string]string{},
	}
}

// Close closes all active sessions.
func (m *Manager) Close() {
	m.mu.Lock()
	sessions := m.sessions
	m.sessions = map[string]*mcppkg.ClientSession{}
	m.mu.Unlock()
	for _, s := range sessions {
		_ = s.Close()
	}
}

// Failures returns a copy of the most recent per-server registration failures
// keyed by server name. A later successful registration or removal clears the
// entry. Empty when every registered server connected.
func (m *Manager) Failures() map[string]string {
	if m == nil {
		return map[string]string{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.failures)
}

// ToolNames returns the tool names registered for one server.
func (m *Manager) ToolNames(server string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.toolNames[server])
}

// RegisterFromConfig connects to configured MCP servers, lists their tools, and
// registers wrappers into the provided registry. Tools are registered with names
// in the form "<server>_<tool>" to avoid collisions.
// Path-dependent servers (those with PathDependent=true) are skipped since they
// require per-user/project context that isn't available at startup.
func (m *Manager) RegisterFromConfig(ctx context.Context, reg tools.Registry, mcpCfg config.MCPConfig) error {
	for _, srv := range mcpCfg.Servers {
		// Skip path-dependent servers - they need per-user project context
		// and are managed by MCPServerPool instead
		if srv.PathDependent {
			log.Debug().Str("server", srv.Name).Msg("skipping_path_dependent_mcp_server")
			continue
		}
		if err := m.RegisterOne(ctx, reg, srv); err != nil {
			// Don't fail entire setup. RegisterOne records the failure so a
			// missing binary or credential is observable instead of surfacing
			// as an agent loop.
			log.Warn().Str("server", srv.Name).Err(err).Msg("mcp_server_registration_failed")
			continue
		}
	}
	return nil
}

// RegisterOne connects to a single MCP server and registers its tools. A
// failure replaces the server's previous tools and stays visible through
// Failures until the server registers or is removed.
func (m *Manager) RegisterOne(ctx context.Context, reg tools.Registry, srv config.MCPServerConfig) error {
	err := m.registerOne(ctx, reg, srv)
	if err != nil && strings.TrimSpace(srv.Name) != "" {
		m.mu.Lock()
		m.failures[srv.Name] = err.Error()
		m.mu.Unlock()
	}
	return err
}

func (m *Manager) registerOne(ctx context.Context, reg tools.Registry, srv config.MCPServerConfig) error {
	if strings.TrimSpace(srv.Name) == "" {
		return fmt.Errorf("server name required")
	}

	// If already exists, close it first (implicit update/replace)
	m.RemoveOne(srv.Name, reg)

	opts := &mcppkg.ClientOptions{}
	if srv.KeepAliveSeconds > 0 {
		opts.KeepAlive = time.Duration(srv.KeepAliveSeconds) * time.Second
	}
	client := mcppkg.NewClient(&mcppkg.Implementation{Name: "manifold", Version: version.Version}, opts)

	var session *mcppkg.ClientSession
	var err error

	if strings.TrimSpace(srv.Command) != "" {
		// Build command (validated)
		cleanCmd := filepath.Clean(srv.Command)
		if cleanCmd != srv.Command || filepath.IsAbs(cleanCmd) || strings.Contains(cleanCmd, string(os.PathSeparator)+"..") {
			return fmt.Errorf("invalid command path")
		}
		cmd := exec.Command(cleanCmd, srv.Args...)
		if workdir := strings.TrimSpace(srv.Workdir); workdir != "" {
			cmd.Dir = workdir
		}
		// Merge env
		if len(srv.Env) > 0 {
			env := os.Environ()
			for k, v := range srv.Env {
				env = append(env, fmt.Sprintf("%s=%s", k, v))
			}
			cmd.Env = env
		}
		log.Debug().
			Str("server", srv.Name).
			Str("command", cleanCmd).
			Strs("args", srv.Args).
			Msg("mcp_connecting_stdio")
		// Connect via stdio transport (SDK v1)
		session, err = client.Connect(ctx, &mcppkg.CommandTransport{Command: cmd}, nil)
	} else if strings.TrimSpace(srv.URL) != "" {
		// Connect via Streamable HTTP transport to remote server
		httpClient := buildMCPHTTPClient(srv)
		transport := &mcppkg.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: httpClient, DisableStandaloneSSE: true}
		session, err = client.Connect(ctx, transport, nil)
	} else {
		return fmt.Errorf("invalid config: neither command nor url provided")
	}
	if err != nil {
		log.Debug().Err(err).Str("server", srv.Name).Msg("mcp_connect_failed")
		return err
	}
	log.Debug().Str("server", srv.Name).Msg("mcp_connected_successfully")

	// List all tools and register wrappers
	// Use iterator to fetch all pages.
	log.Debug().Str("server", srv.Name).Msg("mcp_listing_tools")
	var discovered []*mcppkg.Tool
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			log.Debug().Err(err).Str("server", srv.Name).Msg("mcp_tool_iteration_error")
			break
		}
		discovered = append(discovered, tool)
	}
	keepLegacy := legacyNamedTools(reg, srv.Name, discovered)
	var tNames []string
	for _, tool := range discovered {
		t := &mcpTool{
			server:         srv.Name,
			keepLegacyName: keepLegacy[tool.Name],
			safariCapture:  runtime.GOOS == "darwin" && filepath.Base(srv.Command) == "safaridriver" && slices.Contains(srv.Args, "--mcp") && tool.Name == "screenshot",
			session:        session,
			tool:           tool,
			workdir:        strings.TrimSpace(srv.Workdir),
			defaults:       srv.ToolDefaults[tool.Name],
		}
		if other, taken := toolOwnedElsewhere(reg, srv.Name, t.Name()); taken {
			log.Warn().Str("server", srv.Name).Str("tool", t.Name()).Str("owner", other).Msg("mcp_tool_name_replaces_existing_tool")
		}
		reg.Register(t)
		tNames = append(tNames, t.Name())
	}
	m.mu.Lock()
	previous := m.sessions[srv.Name]
	m.sessions[srv.Name] = session
	m.toolNames[srv.Name] = tNames
	delete(m.failures, srv.Name)
	m.mu.Unlock()
	if previous != nil && previous != session {
		_ = previous.Close()
	}
	return nil
}

// RemoveOne closes the session for the named server and unregisters its tools.
func (m *Manager) RemoveOne(name string, reg tools.Registry) {
	if m == nil {
		return
	}
	m.mu.Lock()
	s := m.sessions[name]
	names := m.toolNames[name]
	delete(m.sessions, name)
	delete(m.toolNames, name)
	delete(m.failures, name)
	m.mu.Unlock()
	if s != nil {
		_ = s.Close()
	}
	if reg != nil {
		for _, tName := range names {
			reg.Unregister(tName)
		}
	}
}

// mcpTool adapts an MCP tool to the local tools.Tool interface.
type mcpTool struct {
	safariCapture  bool
	keepLegacyName bool
	server         string
	session        *mcppkg.ClientSession
	tool           *mcppkg.Tool
	workdir        string
	defaults       map[string]any
}

func (t *mcpTool) ToolOrigin() tools.ToolOrigin { return tools.ToolOriginMCP }

func (t *mcpTool) Name() string {
	canonical, legacy := dedupeMCPToolName(t.server, t.tool.Name)
	if t.keepLegacyName && legacy != "" {
		return legacy
	}
	return canonical
}

func (t *mcpTool) Aliases() []string {
	if t.keepLegacyName {
		return nil
	}
	canonical, legacy := dedupeMCPToolName(t.server, t.tool.Name)
	if legacy == "" || legacy == canonical {
		return nil
	}
	return []string{legacy}
}

// legacyNamedTools returns the tools that must keep their doubled
// <server>_<server>_ name because the shorter one already means something else:
// another tool on this server (by its current or legacy name), another server's
// tool, or a built-in. Without this a server called "file" offering "file_read"
// would replace the built-in file_read.
func legacyNamedTools(reg tools.Registry, server string, discovered []*mcppkg.Tool) map[string]bool {
	claims := make(map[string]int, len(discovered))
	for _, tool := range discovered {
		canonical, legacy := dedupeMCPToolName(server, tool.Name)
		claims[canonical]++
		if legacy != "" {
			claims[legacy]++
		}
	}
	keep := make(map[string]bool)
	for _, tool := range discovered {
		canonical, legacy := dedupeMCPToolName(server, tool.Name)
		if legacy == "" {
			continue
		}
		_, taken := toolOwnedElsewhere(reg, server, canonical)
		if taken || claims[canonical] > 1 {
			keep[tool.Name] = true
		}
	}
	return keep
}

// toolOwnedElsewhere names the owner of a registered tool that does not belong
// to server. The same server can be registered by both the profile and the
// database, so its own earlier tools are not a conflict.
func toolOwnedElsewhere(reg tools.Registry, server, name string) (string, bool) {
	existing, ok := tools.LookupTool(reg, name)
	if !ok {
		return "", false
	}
	if other, ok := existing.(*mcpTool); ok {
		return other.server, other.server != server
	}
	return "built-in", true
}

// dedupeMCPToolName drops a tool's redundant leading server prefix. legacy is
// the doubled name it used to have, or empty when nothing was dropped.
func dedupeMCPToolName(server, toolName string) (canonical, legacy string) {
	cleanServer := sanitizeName(server)
	cleanTool := sanitizeName(toolName)
	legacy = sanitizeName(server + "_" + toolName)
	prefix := cleanServer + "_"
	if cleanServer != "" && len(cleanTool) > len(prefix) && strings.EqualFold(cleanTool[:len(prefix)], prefix) {
		return cleanServer + "_" + cleanTool[len(prefix):], legacy
	}
	return legacy, ""
}

func (t *mcpTool) Title() string {
	if t.tool == nil {
		return ""
	}
	if title := strings.TrimSpace(t.tool.Title); title != "" {
		return title
	}
	if t.tool.Annotations != nil {
		if title := strings.TrimSpace(t.tool.Annotations.Title); title != "" {
			return title
		}
	}
	return ""
}

func (t *mcpTool) JSONSchema() map[string]any {
	// Start with a safe default that OpenAI accepts: object with empty properties
	params := map[string]any{"type": "object", "properties": map[string]any{}}
	if t.tool.InputSchema != nil {
		if b, err := json.Marshal(t.tool.InputSchema); err == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil && m != nil {
				// Merge onto defaults
				maps.Copy(params, m)
			}
		}
	}
	// Enforce required fields for OpenAI tool schemas
	if params["type"] != "object" {
		params["type"] = "object"
	}
	if _, ok := params["properties"]; !ok || params["properties"] == nil {
		params["properties"] = map[string]any{}
	}
	// Normalize recursively to satisfy OpenAI's stricter requirements
	sanitizeSchema(params, "")
	description := t.tool.Description
	if t.safariCapture {
		props, _ := params["properties"].(map[string]any)
		if props == nil {
			props = map[string]any{}
			params["properties"] = props
		}
		delete(props, "foreground_wait_seconds")
		props["wait_seconds"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 30, "description": "Wait this many seconds before capture without changing application focus."}
		description += " Use wait_seconds for delayed captures. Keep Safari in the background even if rendering stalls."
	}
	return map[string]any{
		"title":       t.Title(),
		"description": description,
		"parameters":  params,
	}
}

// sanitizeSchema normalizes a JSON schema map in-place to meet OpenAI function
// tool requirements. It ensures:
// - object schemas always have a properties map
// - array schemas always have an items schema (defaults to {"type":"string"})
// - recursively sanitizes nested properties/items/oneOf/anyOf/allOf
func sanitizeSchema(s map[string]any, prop string) {
	// Helper to check type == value or contains value in array type
	hasType := func(v any, want string) bool {
		switch tt := v.(type) {
		case string:
			return tt == want
		case []any:
			for _, x := range tt {
				if xs, ok := x.(string); ok && xs == want {
					return true
				}
			}
		case []string:
			if slices.Contains(tt, want) {
				return true
			}
		}
		return false
	}

	// Ensure object has properties
	if hasType(s["type"], "object") {
		if _, ok := s["properties"].(map[string]any); !ok {
			s["properties"] = map[string]any{}
		}
	}
	// Ensure arrays have items
	if hasType(s["type"], "array") {
		if _, ok := s["items"].(map[string]any); !ok {
			// Best-effort default to string list
			s["items"] = map[string]any{"type": "string"}
		}
	}
	if props, ok := s["properties"].(map[string]any); ok {
		for k, v := range props {
			if m, ok := v.(map[string]any); ok {
				sanitizeSchema(m, k)
			}
		}
	}
	if it, ok := s["items"].(map[string]any); ok {
		sanitizeSchema(it, prop+"[]")
	}
	for _, key := range []string{"oneOf", "anyOf", "allOf"} {
		if arr, ok := s[key].([]any); ok {
			for _, v := range arr {
				if m, ok := v.(map[string]any); ok {
					sanitizeSchema(m, prop)
				}
			}
		}
	}
	// Normalize required to []string, if given in other forms
	if req, ok := s["required"]; ok {
		switch rr := req.(type) {
		case []any:
			out := make([]string, 0, len(rr))
			for _, x := range rr {
				if xs, ok := x.(string); ok {
					out = append(out, xs)
				}
			}
			s["required"] = out
		}
	}
}

func (t *mcpTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args any
	if len(raw) > 0 {
		// accept any JSON as arguments; if not an object, server may reject
		_ = json.Unmarshal(raw, &args)
	}
	if args == nil {
		args = map[string]any{}
	}
	args = t.applyDefaults(ctx, args)
	if t.safariCapture {
		if err := prepareSafariCapture(ctx, args); err != nil {
			return nil, err
		}
	}
	res, err := t.session.CallTool(ctx, &mcppkg.CallToolParams{Name: t.tool.Name, Arguments: args})
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, nil
	}
	// Convert result into a compact JSON structure for our agent.
	// Try to extract textual content for convenience.
	texts := make([]string, 0, len(res.Content))
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcppkg.TextContent:
			texts = append(texts, v.Text)
		default:
			// content types will be preserved in raw form below
		}
	}
	out := map[string]any{
		"ok":         !res.IsError,
		"text":       strings.Join(texts, "\n"),
		"structured": res.StructuredContent,
	}
	// Also include raw content for completeness
	if b, err := json.Marshal(res.Content); err == nil {
		var anyc any
		if json.Unmarshal(b, &anyc) == nil {
			out["content"] = anyc
		}
	}
	return out, nil
}

func sanitizeName(s string) string {
	// Keep it simple: replace spaces and slashes with underscores
	s = strings.ReplaceAll(s, " ", "_")
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, ":", "_")
	return s
}

// buildMCPHTTPClient constructs an HTTP client with optional proxy/TLS and header injection.
func buildMCPHTTPClient(srv config.MCPServerConfig) *http.Client {
	tr := &http.Transport{DialContext: mcpDialer.DialContext}
	if p := strings.TrimSpace(srv.HTTP.ProxyURL); p != "" {
		if u, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: srv.HTTP.TLS.InsecureSkipVerify} // #nosec G402
	rt := &headerRoundTripper{
		base:    tr,
		headers: srv.Headers,
		bearer:  strings.TrimSpace(srv.BearerToken),
		// A native HTTP client has no web origin. Inventing one causes MCP
		// servers with DNS-rebinding protection to reject localhost requests.
		origin:   strings.TrimSpace(srv.Origin),
		protocol: strings.TrimSpace(srv.ProtocolVersion),
	}
	cli := &http.Client{Transport: rt}
	if srv.HTTP.TimeoutSeconds > 0 {
		cli.Timeout = time.Duration(srv.HTTP.TimeoutSeconds) * time.Second
	} else {
		cli.Timeout = defaultRemoteMCPHTTPTimeout
	}
	return cli
}

type headerRoundTripper struct {
	base     http.RoundTripper
	headers  map[string]string
	bearer   string
	origin   string
	protocol string
}

func (t *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	if r.Header.Get("Accept") == "" {
		r.Header.Set("Accept", "application/json, text/event-stream")
	}
	if t.origin != "" && r.Header.Get("Origin") == "" {
		r.Header.Set("Origin", t.origin)
	}
	if t.protocol != "" && r.Header.Get("MCP-Protocol-Version") == "" {
		r.Header.Set("MCP-Protocol-Version", t.protocol)
	}
	for k, v := range t.headers {
		if r.Header.Get(k) == "" {
			r.Header.Set(k, v)
		}
	}
	if t.bearer != "" && r.Header.Get("Authorization") == "" {
		r.Header.Set("Authorization", "Bearer "+t.bearer)
	}
	return t.base.RoundTrip(r)
}
