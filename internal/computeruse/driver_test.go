package computeruse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeDriverCaller struct {
	calls []struct {
		name string
		args map[string]any
	}
	respond func(name string, args map[string]any) (json.RawMessage, error)
}

func (f *fakeDriverCaller) CallTool(_ context.Context, name string, args map[string]any) (json.RawMessage, error) {
	f.calls = append(f.calls, struct {
		name string
		args map[string]any
	}{name: name, args: args})
	if f.respond != nil {
		return f.respond(name, args)
	}
	return json.RawMessage(`{"isError":false,"structuredContent":{"effect":"ok"}}`), nil
}

func (f *fakeDriverCaller) Stop() CancellationTimings {
	return CancellationTimings{State: CancelStopped}
}

func testPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestResolveAppAndParseTask(t *testing.T) {
	t.Parallel()
	scope, err := ParseTask("com.apple.Safari: research settings")
	require.NoError(t, err)
	require.Equal(t, "com.apple.Safari", scope.Bundle)
	require.Equal(t, "com.apple.Safari: research settings", scope.Goal)

	_, err = ParseTask("com.apple.Terminal: run rm")
	require.ErrorIs(t, err, ErrInstruction)

	_, err = ParseTask("no colon here")
	require.ErrorIs(t, err, ErrInstruction)

	_, err = ResolveApp("com.1password.1password")
	require.ErrorIs(t, err, ErrInstruction)
}

func TestValidateWebURL(t *testing.T) {
	t.Parallel()
	require.True(t, validateWebURL("https://www.reddit.com/r/LocalLLaMA/"))
	require.True(t, validateWebURL("http://localhost:8080/test?q=1"))
	require.False(t, validateWebURL("file:///etc/passwd"))
	require.False(t, validateWebURL("https://user:pass@example.com"))
	require.False(t, validateWebURL("javascript:alert(1)"))
}

func TestSnapshotRedactsOnlyVisibleSecureElementsAndAllowsTruncation(t *testing.T) {
	t.Parallel()
	whitePNG := testPNG(t, 200, 100, color.RGBA{255, 255, 255, 255})
	b64 := base64.StdEncoding.EncodeToString(whitePNG)

	fc := &fakeDriverCaller{
		respond: func(name string, args map[string]any) (json.RawMessage, error) {
			if name == "list_windows" {
				return json.RawMessage(`{"isError":false,"structuredContent":{"windows":[{"window_id":42,"pid":123,"title":"Login","is_on_screen":true,"on_current_space":true,"bounds":{"x":0,"y":0,"width":400,"height":200}}]}}`), nil
			}
			// Simulate Retina window (400x200 logical) resized to 200x100 PNG,
			// with one visible password field and one hidden password field.
			reply := map[string]any{
				"isError": false,
				"structuredContent": map[string]any{
					"snapshot_id":       "s00000001",
					"capture_id":        "cap1",
					"ui_tree_revision":  7,
					"window_title":      "Login - Sign in",
					"window_bounds":     map[string]any{"x": 0, "y": 0, "width": 400, "height": 200},
					"tree_markdown":     "[1] AXButton \"Submit\"\n[2] AXSecureTextField \"secret123\"\n[3] AXStaticText \"Hello world\"",
					"truncated":         true,
					"truncation_reason": "max_elements",
					"elements": []map[string]any{
						{"element_index": 1, "role": "AXButton", "label": "Submit", "frame": map[string]any{"x": 10, "y": 10, "w": 80, "h": 30}},
						{"element_index": 2, "role": "AXTextField", "is_password": true, "value": "secret123", "frame": map[string]any{"x": 100, "y": 60, "w": 120, "h": 40}},
						{"element_index": 4, "role": "AXSecureTextField", "hidden": true, "frame": map[string]any{"x": 0, "y": 0, "w": 400, "h": 200}},
					},
				},
				"content": []map[string]any{
					{"type": "image", "mimeType": "image/png", "data": b64},
				},
			}
			b, _ := json.Marshal(reply)
			return b, nil
		},
	}

	ds := NewDriverSession(fc)
	snap, err := ds.Snapshot(t.Context(), Target{Bundle: "com.apple.Safari", PID: 123, Window: 42}, SnapshotOpts{IncludeScreenshot: true})
	require.NoError(t, err)
	require.True(t, snap.Truncated)
	require.Equal(t, "max_elements", snap.TruncationReason)
	require.Equal(t, 1, snap.RedactedCount)
	require.Equal(t, 200, snap.ScreenshotWidth)
	require.Equal(t, 100, snap.ScreenshotHeight)
	require.NotContains(t, snap.TreeMarkdown, "secret123")
	require.Contains(t, snap.TreeMarkdown, "[REDACTED]")
	require.Contains(t, snap.TreeMarkdown, "Hello world")

	// Decode redacted PNG: visible password field at logical (100..220, 60..100)
	// maps to resized pixel (50..110, 30..50). Outside must remain white.
	decoded, err := png.Decode(bytes.NewReader(snap.PNG))
	require.NoError(t, err)
	rOut, gOut, bOut, _ := decoded.At(20, 20).RGBA()
	require.Equal(t, uint32(0xffff), rOut)
	require.Equal(t, uint32(0xffff), gOut)
	require.Equal(t, uint32(0xffff), bOut)

	rIn, gIn, bIn, _ := decoded.At(80, 40).RGBA()
	require.NotEqual(t, uint32(0xffff), rIn)
	require.NotEqual(t, uint32(0xffff), gIn)
	require.NotEqual(t, uint32(0xffff), bIn)
}

func TestDispatchActionsAndRefusalHandling(t *testing.T) {
	t.Parallel()
	px, py := 120.0, 240.0
	fx, fy, tx, ty := 10.0, 20.0, 100.0, 120.0
	cases := []struct {
		name     string
		req      ActionRequest
		wantTool string
		wantErr  bool
		reply    string
		wantDisp bool
	}{
		{
			name:     "click by token",
			req:      ActionRequest{Action: "click", ElementToken: "s00000001:5", Revision: 3},
			wantTool: "click",
			reply:    `{"isError":false,"structuredContent":{"effect":"ok"}}`,
			wantDisp: true,
		},
		{
			name:     "click by coordinates",
			req:      ActionRequest{Action: "click", X: &px, Y: &py, CaptureID: "cap1"},
			wantTool: "click",
			reply:    `{"isError":false,"structuredContent":{"effect":"ok"}}`,
			wantDisp: true,
		},
		{
			name:     "type_text refused by background",
			req:      ActionRequest{Action: "type_text", Text: "hello", X: &px, Y: &py},
			wantTool: "type_text",
			reply:    `{"isError":false,"structuredContent":{"effect":"refused","code":"background_unavailable","reason":"electron"}}`,
			wantDisp: false,
		},
		{
			name:     "hotkey",
			req:      ActionRequest{Action: "hotkey", Keys: []string{"cmd", "l"}},
			wantTool: "hotkey",
			reply:    `{"isError":false,"structuredContent":{"effect":"unverifiable"}}`,
			wantDisp: true,
		},
		{
			name:     "invoke_menu",
			req:      ActionRequest{Action: "invoke_menu", MenuPath: []string{"File", "New Tab"}},
			wantTool: "invoke_menu",
			reply:    `{"isError":false,"structuredContent":{"effect":"ok"}}`,
			wantDisp: true,
		},
		{
			name:     "drag",
			req:      ActionRequest{Action: "drag", FromX: &fx, FromY: &fy, ToX: &tx, ToY: &ty},
			wantTool: "drag",
			reply:    `{"isError":false,"structuredContent":{"effect":"unverifiable"}}`,
			wantDisp: true,
		},
		{
			name:     "open_url allowed on web handler",
			req:      ActionRequest{Action: "open_url", URL: "https://example.com"},
			wantTool: "launch_app",
			reply:    `{"isError":false,"structuredContent":{"launch_state":"running"}}`,
			wantDisp: true,
		},
		{
			name:    "click missing target",
			req:     ActionRequest{Action: "click"},
			wantErr: true,
		},
		{
			name:    "open_url rejects file scheme",
			req:     ActionRequest{Action: "open_url", URL: "file:///etc/passwd"},
			wantErr: true,
		},
	}

	target := Target{Bundle: "com.apple.Safari", PID: 99, Window: 10}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fc := &fakeDriverCaller{
				respond: func(name string, args map[string]any) (json.RawMessage, error) {
					if name != "launch_app" {
						require.Equal(t, "background", args["delivery_mode"])
					}
					return json.RawMessage(tc.reply), nil
				},
			}
			ds := NewDriverSession(fc)
			ds.webHandler = true
			receipt, err := ds.Dispatch(t.Context(), target, tc.req)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantTool, receipt.Tool)
			require.Equal(t, tc.wantDisp, receipt.Dispatched)
		})
	}
}

func TestPickWindowPrefersCurrentSpaceVisible(t *testing.T) {
	t.Parallel()
	z1, z5 := 1, 5
	ws := []WindowInfo{
		{ID: 1, Visible: false, Current: false, Bounds: Rect{0, 0, 800, 600}},
		{ID: 2, Visible: true, Current: false, Z: &z5, Bounds: Rect{0, 0, 800, 600}},
		{ID: 3, Visible: true, Current: true, Z: &z1, Bounds: Rect{0, 0, 800, 600}},
	}
	w, ok := pickWindow(ws)
	require.True(t, ok)
	require.Equal(t, uint64(3), w.ID)

	// Falls back to off-Space window when none are on current Space.
	w2, ok := pickWindow(ws[:2])
	require.True(t, ok)
	require.Equal(t, uint64(2), w2.ID)
}

func TestValidMCPArgs(t *testing.T) {
	t.Parallel()
	require.True(t, validMCPArgs([]string{"mcp"}))
	require.True(t, validMCPArgs([]string{"mcp", "--direct", "--embedded"}))
	require.True(t, validMCPArgs([]string{"mcp", "--direct", "--embedded", "--host-bundle-id", "com.intelligence.manifold.refactor"}))
	require.False(t, validMCPArgs(nil))
	require.False(t, validMCPArgs([]string{"serve"}))
	require.False(t, validMCPArgs([]string{"mcp", "--dangerously-bypass-approvals"}))
	require.False(t, validMCPArgs([]string{"mcp", "--host-bundle-id"}))
}

func TestResolveDriverConfigFallback(t *testing.T) {
	t.Parallel()
	cfg, embedded := ResolveDriverConfig()
	require.False(t, embedded)
	require.Equal(t, PinnedReleaseDriverPath, cfg.PinnedPath)
	require.Equal(t, PinnedReleaseDriverSHA256, cfg.ExpectedSHA256)
}
