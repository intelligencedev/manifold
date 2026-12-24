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
			require.Equal(t, 2500, args["max_elements"])
			require.Equal(t, DefaultAXTimeoutMs, args["timeout_ms"])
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
						{"element_index": 3, "role": "AXButton", "hidden": true},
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
	require.Len(t, snap.Elements, 1)
	require.Equal(t, "Submit", snap.Elements[0].Label)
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
	w, ok := pickWindow(ws, false)
	require.True(t, ok)
	require.Equal(t, uint64(3), w.ID)

	// Falls back to off-Space window when none are on current Space.
	w2, ok := pickWindow(ws[:2], false)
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

func TestForegroundWatchModeAndBringToFront(t *testing.T) {
	t.Setenv(EnvComputerUseForeground, "")
	require.False(t, ForegroundMode())
	t.Setenv(EnvComputerUseForeground, "1")
	require.True(t, ForegroundMode())
	t.Setenv(EnvComputerUseForeground, "true")
	require.False(t, ForegroundMode())

	newFake := func() *fakeDriverCaller {
		return &fakeDriverCaller{
			respond: func(name string, args map[string]any) (json.RawMessage, error) {
				switch name {
				case "list_apps":
					return json.RawMessage(`{"structuredContent":{"apps":[{"pid":42,"bundle_id":"com.apple.Safari","launch_path":"/System/Volumes/Preboot/Cryptexes/App/System/Applications/Safari.app"}]}}`), nil
				case "list_windows":
					return json.RawMessage(`{"structuredContent":{"windows":[{"window_id":7,"pid":42,"title":"Safari","is_on_screen":true,"on_current_space":true,"bounds":{"x":0,"y":0,"width":1000,"height":700}}]}}`), nil
				case "bring_to_front":
					require.Equal(t, 42, args["pid"])
					require.Equal(t, uint64(7), args["window_id"])
					return json.RawMessage(`{"structuredContent":{}}`), nil
				default:
					return json.RawMessage(`{}`), nil
				}
			},
		}
	}
	callNames := func(fc *fakeDriverCaller) []string {
		names := make([]string, 0, len(fc.calls))
		for _, c := range fc.calls {
			names = append(names, c.name)
		}
		return names
	}

	// Default (foreground off): BindApp does not call bring_to_front.
	fcOff := newFake()
	sOff := NewDriverSession(fcOff)
	require.False(t, sOff.Foreground())
	target, err := sOff.BindApp(t.Context(), "com.apple.Safari")
	require.NoError(t, err)
	require.Equal(t, Target{Bundle: "com.apple.Safari", PID: 42, Window: 7}, target)
	require.NotContains(t, callNames(fcOff), "bring_to_front")

	// Foreground on: BindApp calls bring_to_front once.
	fcOn := newFake()
	sOn := NewDriverSession(fcOn)
	sOn.SetForeground(true)
	require.True(t, sOn.Foreground())
	target, err = sOn.BindApp(t.Context(), "com.apple.Safari")
	require.NoError(t, err)
	require.Equal(t, Target{Bundle: "com.apple.Safari", PID: 42, Window: 7}, target)
	require.Contains(t, callNames(fcOn), "bring_to_front")

	// BringToFront refuses denied bundles and invalid targets.
	require.ErrorIs(t, sOn.BringToFront(t.Context(), Target{Bundle: "com.intelligence.manifold", PID: 42, Window: 7}), ErrPrivacyDenied)
	require.ErrorIs(t, sOn.BringToFront(t.Context(), Target{Bundle: "com.apple.Safari", PID: 0, Window: 7}), ErrPrivacyDenied)
	require.ErrorIs(t, sOn.BringToFront(t.Context(), Target{Bundle: "com.apple.Safari", PID: 42, Window: 0}), ErrPrivacyDenied)
}

func TestVirtualDisplayLifecycleAndSetWindowFrame(t *testing.T) {
	t.Setenv(EnvComputerUseVirtualDisplay, "")
	require.False(t, VirtualDisplayMode())
	t.Setenv(EnvComputerUseVirtualDisplay, "1")
	require.True(t, VirtualDisplayMode())
	t.Setenv(EnvComputerUseVirtualDisplay, "yes")
	require.False(t, VirtualDisplayMode())

	created := 0
	removed := 0
	framed := 0
	fc := &fakeDriverCaller{
		respond: func(name string, args map[string]any) (json.RawMessage, error) {
			switch name {
			case "agent_display":
				switch args["action"] {
				case "create":
					created++
					require.Equal(t, 1920, args["width"])
					require.Equal(t, 1080, args["height"])
					require.Equal(t, "Agent Desktop", args["name"])
					return json.RawMessage(`{"structuredContent":{"display_id":99,"x":2560,"y":0,"width":1920,"height":1080}}`), nil
				case "remove":
					removed++
					require.Equal(t, 99, args["display_id"])
					return json.RawMessage(`{"structuredContent":{}}`), nil
				}
			case "set_window_frame":
				framed++
				require.Equal(t, 42, args["pid"])
				require.Equal(t, uint64(7), args["window_id"])
				require.Equal(t, 2560.0, args["x"])
				require.Equal(t, 0.0, args["y"])
				require.Equal(t, 1920.0, args["width"])
				require.Equal(t, 1080.0, args["height"])
				return json.RawMessage(`{"structuredContent":{}}`), nil
			}
			return json.RawMessage(`{}`), nil
		},
	}

	s := NewDriverSession(fc)
	target := Target{Bundle: "com.apple.Safari", PID: 42, Window: 7}

	// Refusals before creating a display.
	_, err := s.MoveToVirtualDisplay(t.Context(), Target{Bundle: "com.intelligence.manifold", PID: 42, Window: 7})
	require.ErrorIs(t, err, ErrPrivacyDenied)
	require.Error(t, s.SetWindowFrame(t.Context(), target, 0, 0, 0, 100))
	require.ErrorIs(t, s.SetWindowFrame(t.Context(), Target{Bundle: "com.apple.Safari", PID: 0, Window: 7}, 0, 0, 100, 100), ErrPrivacyDenied)

	// First move creates the display and positions the window.
	vd, err := s.MoveToVirtualDisplay(t.Context(), target)
	require.NoError(t, err)
	require.Equal(t, 99, vd.ID)
	require.Equal(t, "Agent Desktop", vd.Name)
	require.Equal(t, 1, created)
	require.Equal(t, 1, framed)

	// Second move reuses the existing virtual display.
	vd2, err := s.MoveToVirtualDisplay(t.Context(), target)
	require.NoError(t, err)
	require.Equal(t, vd, vd2)
	require.Equal(t, 1, created)
	require.Equal(t, 2, framed)

	// Stop removes the virtual display automatically, and only once.
	_ = s.Stop()
	require.Equal(t, 1, removed)
	_ = s.Stop()
	require.Equal(t, 1, removed)
}

func TestPictureProblemsReachTheRunner(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]string{
		"direct_capture_consent_required: screen capture skipped": PictureConsent,
		"SCScreenshotManager timed out":                           PictureFailed,
	} {
		caller := &fakeDriverCaller{respond: func(name string, _ map[string]any) (json.RawMessage, error) {
			if name != "get_window_state" {
				return json.RawMessage(`{"structuredContent":{"windows":[]}}`), nil
			}
			return json.Marshal(map[string]any{"structuredContent": map[string]any{
				"screenshot_error": map[string]any{"code": "px_capture_unavailable", "reason": reason},
			}})
		}}
		s := NewDriverSession(caller)
		target := Target{Bundle: "com.apple.Safari", PID: 1, Window: 2}
		snap, err := s.Snapshot(t.Context(), target, SnapshotOpts{IncludeScreenshot: true})
		require.NoError(t, err)
		require.Equal(t, want, snap.PictureProblem)
		snap, err = s.Snapshot(t.Context(), target, SnapshotOpts{})
		require.NoError(t, err)
		require.Empty(t, snap.PictureProblem, "nothing is missing when no picture was asked for")
	}
}

func TestTestPictureNeedsARealPicture(t *testing.T) {
	t.Parallel()
	good := base64.StdEncoding.EncodeToString(testPNG(t, 4, 4, color.RGBA{A: 255}))
	for name, tc := range map[string]struct {
		reply string
		ok    bool
	}{
		"picture":   {`{"content":[{"type":"image","mimeType":"image/png","data":"` + good + `"}]}`, true},
		"text only": {`{"content":[{"type":"text","text":"ok"}]}`, false},
		"broken":    {`{"content":[{"type":"image","data":"AAAA"}]}`, false},
		"refused":   {`{"isError":true,"content":[{"type":"text","text":"no consent"}]}`, false},
	} {
		caller := &fakeDriverCaller{respond: func(string, map[string]any) (json.RawMessage, error) {
			return json.RawMessage(tc.reply), nil
		}}
		err := NewDriverSession(caller).TestPicture(t.Context())
		require.Equal(t, tc.ok, err == nil, name)
		require.Equal(t, "get_desktop_state", caller.calls[0].name)
		require.NotContains(t, caller.calls[0].args, "screenshot_out_file", "the picture never reaches the disk")
	}
}

func TestOnlyManifoldTurnsOnCaptureConsent(t *testing.T) {
	t.Parallel()
	const name = "CUA_DRIVER_ALLOW_CAPTURE_CONSENT_ALERT=1"
	base := []string{"HOME=/home", name}
	require.NotContains(t, driverEnv(base, false), name)
	require.Contains(t, driverEnv(base, true), name)
}

func TestSafariWindowTieBreak(t *testing.T) {
	t.Parallel()
	ws := []WindowInfo{
		{ID: 1, Bounds: Rect{434, 97, 872, 564}},
		{ID: 2, Bounds: Rect{0, 45, 1736, 1088}, Title: "Page"},
		{ID: 3, Bounds: Rect{0, 45, 1736, 1088}, Title: "Other"},
	}
	w, ok := pickWindow(ws, true)
	require.True(t, ok)
	require.Equal(t, uint64(2), w.ID)
	w, _ = pickWindow(ws, false)
	require.Equal(t, uint64(1), w.ID)
	ws[0].Visible = true
	w, _ = pickWindow(ws, true)
	require.Equal(t, uint64(1), w.ID)
}

func TestBindAppOpensAWindowWhenTheAppHasNone(t *testing.T) {
	t.Parallel()
	const window = `{"structuredContent":{"windows":[{"window_id":7,"pid":42,"title":"Untitled","is_on_screen":true,"on_current_space":true,"bounds":{"x":0,"y":0,"width":600,"height":400}}]}}`
	bind := func(t *testing.T, opens bool) ([]string, Target, error) {
		asked := false
		fc := &fakeDriverCaller{}
		fc.respond = func(name string, args map[string]any) (json.RawMessage, error) {
			switch name {
			case "list_apps":
				return json.RawMessage(`{"structuredContent":{"apps":[{"pid":42,"bundle_id":"org.example.editor"}]}}`), nil
			case "hotkey":
				require.Equal(t, 42, args["pid"])
				require.Equal(t, []string{"cmd", "n"}, args["keys"])
				require.Equal(t, "background", args["delivery_mode"])
				asked = true
				if !opens {
					return json.RawMessage(`{"isError":true}`), nil
				}
			case "list_windows":
				if asked && opens {
					return json.RawMessage(window), nil
				}
				return json.RawMessage(`{"structuredContent":{"windows":[]}}`), nil
			}
			return json.RawMessage(`{"structuredContent":{}}`), nil
		}
		target, err := NewDriverSession(fc).BindApp(t.Context(), "org.example.editor")
		var names []string
		for _, c := range fc.calls {
			if c.name == "hotkey" {
				names = append(names, c.name)
			}
		}
		return names, target, err
	}
	t.Run("opens", func(t *testing.T) {
		t.Parallel()
		asked, target, err := bind(t, true)
		require.NoError(t, err)
		require.EqualValues(t, 7, target.Window)
		require.Len(t, asked, 1)
	})
	t.Run("refuses", func(t *testing.T) {
		t.Parallel()
		asked, _, err := bind(t, false)
		require.ErrorIs(t, err, ErrNoWindow)
		require.Len(t, asked, 1, "asked once, not on every look")
	})
}

func TestPickWindowKeepsTheCurrentOne(t *testing.T) {
	t.Parallel()
	ws := []WindowInfo{{ID: 1}, {ID: 2, Visible: true, Current: true, Bounds: Rect{W: 9, H: 9}}, {ID: 3, Bounds: Rect{W: 9, H: 9}}}
	for current, want := range map[uint64]uint64{3: 3, 8: 2, 0: 2} {
		w, ok := PickWindow(ws, "com.apple.TextEdit", current)
		require.True(t, ok)
		require.Equal(t, want, w.ID)
	}
	_, ok := PickWindow(ws[:1], "com.apple.TextEdit", 5)
	require.False(t, ok, "a window without a size cannot be used")
}

func TestDecisionsViewSetting(t *testing.T) {
	ResetRuntimeFlags()
	t.Cleanup(ResetRuntimeFlags)
	t.Setenv(EnvComputerUseDecisionsView, "nonsense")
	require.Empty(t, DecisionsView())
	t.Setenv(EnvComputerUseDecisionsView, ViewVideo)
	require.Equal(t, ViewVideo, DecisionsView())
	ApplyRuntimeFlags(Settings{})
	require.Empty(t, DecisionsView(), "off unless the user turns it on")
	ApplyRuntimeFlags(Settings{DecisionsView: ViewScreenshot})
	require.Equal(t, ViewScreenshot, DecisionsView())
	require.Error(t, ValidateSettings(Settings{DecisionsView: "nonsense"}))
}
