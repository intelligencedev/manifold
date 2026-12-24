package mcpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Serve connects to Manifold's local Streamable HTTP MCP endpoint as an SDK client
// and exposes all authorized tools and resources over stdio using mcp.IOTransport.
func Serve(ctx context.Context, cfg Config, stdin io.ReadCloser, stdout io.WriteCloser) error {
	if err := validateEndpoint(cfg.Endpoint); err != nil {
		return err
	}
	if cfg.Token == "" {
		return errors.New("bearer token is required")
	}

	upstreamClient := mcp.NewClient(&mcp.Implementation{
		Name:    "manifold-mcp-bridge",
		Version: "0.1.0",
	}, nil)

	upstreamTransport := &mcp.StreamableClientTransport{
		Endpoint:             cfg.Endpoint,
		HTTPClient:           newBridgeHTTPClient(cfg.Token),
		DisableStandaloneSSE: true,
	}

	connectCtx := ctx
	var cancel context.CancelFunc
	if cfg.Timeout > 0 {
		connectCtx, cancel = context.WithTimeout(ctx, cfg.Timeout)
	}
	upstreamSession, err := upstreamClient.Connect(connectCtx, upstreamTransport, nil)
	if cancel != nil {
		cancel()
	}
	if err != nil {
		return fmt.Errorf("connect to Manifold MCP at %s (is Manifold running with External Access enabled?): %w", cfg.Endpoint, err)
	}
	defer func() { _ = upstreamSession.Close() }()

	downstream, err := buildProxyServer(ctx, upstreamSession)
	if err != nil {
		return err
	}

	stdioTransport := &mcp.IOTransport{
		Reader: stdin,
		Writer: stdout,
	}
	err = downstream.Run(ctx, stdioTransport)
	if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func buildProxyServer(ctx context.Context, upstream *mcp.ClientSession) (*mcp.Server, error) {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "manifold-desktop",
		Version: "0.1.0",
	}, nil)

	toolsRes, err := upstream.ListTools(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("discover upstream tools: %w", err)
	}
	for _, tool := range toolsRes.Tools {
		toolCopy := *tool
		toolName := tool.Name
		srv.AddTool(&toolCopy, func(callCtx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args any
			if len(req.Params.Arguments) > 0 {
				var decoded map[string]any
				if err := json.Unmarshal(req.Params.Arguments, &decoded); err != nil {
					return nil, fmt.Errorf("invalid tool arguments: %w", err)
				}
				args = decoded
			}
			return upstream.CallTool(callCtx, &mcp.CallToolParams{
				Name:      toolName,
				Arguments: args,
			})
		})
	}

	if resList, err := upstream.ListResources(ctx, nil); err == nil {
		for _, res := range resList.Resources {
			resCopy := *res
			uri := res.URI
			srv.AddResource(&resCopy, func(readCtx context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return upstream.ReadResource(readCtx, &mcp.ReadResourceParams{URI: uri})
			})
		}
	}

	return srv, nil
}
