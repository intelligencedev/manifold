package mcpclient

import (
	"context"
	"errors"
	"testing"
	"time"

	mcppkg "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSafariCapture(t *testing.T) {
	tool := &mcpTool{tool: &mcppkg.Tool{Name: "screenshot"}}
	for _, enabled := range []bool{false, true} {
		tool.safariCapture = enabled
		p := tool.JSONSchema()["parameters"].(map[string]any)["properties"].(map[string]any)
		if _, ok := p["foreground_wait_seconds"]; ok {
			t.Fatal("activation option exposed")
		}
		if _, ok := p["wait_seconds"]; ok != enabled {
			t.Fatal("wrong screenshot schema")
		}
	}
	if _, err := tool.Call(t.Context(), []byte(`{"foreground_wait_seconds":10}`)); err == nil {
		t.Fatal("accepted legacy activation request")
	}
	for _, v := range []any{-1, 0, 31, 1.2, "10", true, nil} {
		if prepareSafariCapture(t.Context(), map[string]any{"wait_seconds": v}) == nil {
			t.Fatalf("accepted %v", v)
		}
	}
	if err := prepareSafariCapture(t.Context(), map[string]any{}); err != nil {
		t.Fatal("unexpected foreground change")
	}
	args := map[string]any{"wait_seconds": float64(1), "full_page": true}
	start := time.Now()
	if err := prepareSafariCapture(t.Context(), args); err != nil || len(args) != 1 || args["full_page"] != true || time.Since(start) < time.Second {
		t.Fatalf("capture failed: %v %v", args, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := prepareSafariCapture(ctx, map[string]any{"wait_seconds": 10})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
