package computeruse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"manifold/internal/procsup"
)

// Target identifies a bound macOS application process and window.
type Target struct {
	Bundle string `json:"bundle"`
	PID    int    `json:"pid"`
	Window uint64 `json:"window_id"`
}

// Identity returns a stable human-readable identifier for logging and UI display.
func (t Target) Identity() string {
	return fmt.Sprintf("%s/%d/%d", t.Bundle, t.PID, t.Window)
}

// WindowInfo describes a top-level window belonging to the bound process.
type WindowInfo struct {
	ID      uint64 `json:"window_id"`
	PID     int    `json:"pid"`
	Title   string `json:"title"`
	Kind    string `json:"kind,omitempty"`
	Visible bool   `json:"is_on_screen"`
	Current bool   `json:"on_current_space"`
	Z       *int   `json:"z_index,omitempty"`
	Bounds  Rect   `json:"bounds"`
}

type driverBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (b driverBounds) rect() Rect {
	return Rect{X: b.X, Y: b.Y, W: b.Width, H: b.Height}
}

func (w *WindowInfo) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID      uint64       `json:"window_id"`
		PID     int          `json:"pid"`
		Title   string       `json:"title"`
		Kind    string       `json:"kind"`
		Visible bool         `json:"is_on_screen"`
		Current bool         `json:"on_current_space"`
		Z       *int         `json:"z_index"`
		Bounds  driverBounds `json:"bounds"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	w.ID = raw.ID
	w.PID = raw.PID
	w.Title = raw.Title
	w.Kind = raw.Kind
	w.Visible = raw.Visible
	w.Current = raw.Current
	w.Z = raw.Z
	w.Bounds = raw.Bounds.rect()
	return nil
}

// Element represents one accessibility node returned by cua-driver's get_window_state.
type Element struct {
	Index   *int   `json:"element_index"`
	Token   string `json:"element_token"`
	Role    string `json:"role"`
	Subrole string `json:"subrole"`
	Title   string `json:"title"`
	Label   string `json:"label"`
	Value   string `json:"value"`
	Frame   Rect   `json:"frame"`
	Hidden  bool   `json:"hidden"`
	Secure  bool   `json:"secure"`
}

func (e *Element) UnmarshalJSON(data []byte) error {
	var raw struct {
		Index    *int   `json:"element_index"`
		Token    string `json:"element_token"`
		Role     string `json:"role"`
		Subrole  string `json:"subrole"`
		Title    string `json:"title"`
		Label    string `json:"label"`
		Value    string `json:"value"`
		Frame    Rect   `json:"frame"`
		Hidden   bool   `json:"hidden"`
		Secure   bool   `json:"secure"`
		Password bool   `json:"is_password"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	e.Index = raw.Index
	e.Token = raw.Token
	e.Role = raw.Role
	e.Subrole = raw.Subrole
	e.Title = raw.Title
	e.Label = raw.Label
	e.Value = raw.Value
	e.Frame = raw.Frame
	e.Hidden = raw.Hidden
	e.Secure = raw.Secure || raw.Password
	return nil
}

// SnapshotOpts configures a window state read via cua-driver.
type SnapshotOpts struct {
	IncludeScreenshot bool
	Query             string
	Since             string
	MaxElements       int
	MaxDimension      int
	TimeoutMs         int
}

// WindowSnapshot holds one redacted observation of a target window.
type WindowSnapshot struct {
	Elements         []Element `json:"-"`
	Target           Target
	Title            string
	SnapshotID       string
	CaptureID        string
	UITreeRevision   uint64
	Bounds           Rect
	ScreenshotWidth  int
	ScreenshotHeight int
	PNG              []byte
	TreeMarkdown     string
	Truncated        bool
	TruncationReason string
	Degraded         bool
	DegradedReason   string
	RedactedCount    int
	Windows          []WindowInfo
	// PictureProblem says why a requested screenshot is missing.
	PictureProblem string
}

// ActionRequest represents one validated driver-level desktop action.
type ActionRequest struct {
	Action       string   `json:"action"`
	ElementToken string   `json:"element_token,omitempty"`
	X            *float64 `json:"x,omitempty"`
	Y            *float64 `json:"y,omitempty"`
	FromX        *float64 `json:"from_x,omitempty"`
	FromY        *float64 `json:"from_y,omitempty"`
	ToX          *float64 `json:"to_x,omitempty"`
	ToY          *float64 `json:"to_y,omitempty"`
	FromZoom     bool     `json:"from_zoom,omitempty"`
	Button       string   `json:"button,omitempty"`
	AXAction     string   `json:"ax_action,omitempty"`
	Text         string   `json:"text,omitempty"`
	Key          string   `json:"key,omitempty"`
	Keys         []string `json:"keys,omitempty"`
	Modifiers    []string `json:"modifiers,omitempty"`
	Direction    string   `json:"direction,omitempty"`
	By           string   `json:"by,omitempty"`
	Amount       int      `json:"amount,omitempty"`
	MenuPath     []string `json:"menu_path,omitempty"`
	URL          string   `json:"url,omitempty"`
	CaptureID    string   `json:"capture_id,omitempty"`
	Revision     uint64   `json:"ui_tree_revision,omitempty"`
}

// ActionReceipt describes the structured outcome returned by cua-driver.
type ActionReceipt struct {
	Tool                     string `json:"tool"`
	Dispatched               bool   `json:"dispatched"`
	IsError                  bool   `json:"is_error"`
	Effect                   string `json:"effect,omitempty"`
	Code                     string `json:"code,omitempty"`
	Reason                   string `json:"reason,omitempty"`
	Message                  string `json:"message,omitempty"`
	UserDisturbance          string `json:"user_disturbance,omitempty"`
	SelfActivationSuppressed *bool  `json:"self_activation_suppressed,omitempty"`
}

// DriverCaller is the narrow MCP transport interface used by DriverSession.
type DriverCaller interface {
	CallTool(ctx context.Context, name string, args map[string]any) (json.RawMessage, error)
	Stop() CancellationTimings
}

// VirtualDisplay describes an off-screen virtual display owned by this session.
type VirtualDisplay struct {
	ID     int     `json:"display_id"`
	Name   string  `json:"name,omitempty"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// DriverSession is a thin, general adapter around unmodified cua-driver 0.76.8.
type DriverSession struct {
	caller     DriverCaller
	webHandler bool
	foreground bool
	vdEnabled  bool
	vdMu       sync.Mutex
	virtual    *VirtualDisplay
}

// SetForeground configures opt-in watch mode, which calls bring_to_front once
// when binding a target app window. Action delivery_mode remains "background".
func (s *DriverSession) SetForeground(enabled bool) {
	s.foreground = enabled
}

// Foreground reports whether opt-in watch mode is enabled for this session.
func (s *DriverSession) Foreground() bool {
	return s.foreground
}

// NewDriverSession wraps an existing MCP transport caller (useful for testing).
func NewDriverSession(caller DriverCaller) *DriverSession {
	return &DriverSession{caller: caller}
}

// OpenDriver verifies and launches cua-driver 0.76.8 under procsup with private
// stdio MCP pipes bound to the exclusive desktop lease. When bundled inside
// Manifold.app/Contents/Helpers/cua-driver, it runs with --direct --embedded so
// macOS TCC grants attach to Manifold.app directly without a separate app.
// captureConsent is set for the test picture during setup, and for tasks once
// that picture arrived, so the system never asks in the middle of a task.
func OpenDriver(ctx context.Context, sup *procsup.Supervisor, l Lease, check func(uint64) error, onQuarantine func(string), captureConsent bool) (*DriverSession, error) {
	cfg, embedded := ResolveDriverConfig()
	args := []string{"mcp"}
	if embedded {
		args = []string{"mcp", "--direct", "--embedded"}
	}
	c, _, err := StartMCPProcess(ctx, sup, l.RunID, cfg, args, MCPOptions{
		MaxFrameBytes: DefaultMaxFrameBytes,
		LeaseCheck:    check,
		LeaseEpoch:    l.Epoch,
		OnQuarantine:  onQuarantine,
		// Only the embedded driver acts for Manifold.
		CaptureConsent: captureConsent && embedded,
	})
	if err != nil {
		return nil, err
	}
	if _, err := c.Initialize(ctx, "manifold-desktop", "2"); err != nil {
		c.Stop()
		return nil, err
	}
	s := &DriverSession{caller: c, foreground: ForegroundMode(), vdEnabled: VirtualDisplayMode()}
	var perms struct {
		Accessibility bool `json:"accessibility"`
	}
	if _, err := s.callStructured(ctx, "check_permissions", map[string]any{"prompt": false, "probe_direct_capture": false}, &perms); err != nil || !perms.Accessibility {
		c.Stop()
		return nil, ErrHostAccess
	}
	return s, nil
}

// Stop removes any session-scoped virtual display, clears visual overlays, and
// terminates the underlying MCP transport and driver child process.
func (s *DriverSession) Stop() CancellationTimings {
	ClearOverlay()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.RemoveVirtualDisplay(ctx)
	return s.caller.Stop()
}

// WebHandler reports whether the currently bound app supports http/https URL opening.
func (s *DriverSession) WebHandler() bool {
	return s.webHandler
}

type mcpPart struct {
	Type     string `json:"type"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
	Text     string `json:"text"`
}

type mcpToolReply struct {
	IsError           bool            `json:"isError"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	Content           []mcpPart       `json:"content"`
}

func (s *DriverSession) callStructured(ctx context.Context, name string, args map[string]any, dst any) ([]mcpPart, error) {
	raw, err := s.caller.CallTool(ctx, name, args)
	if err != nil {
		return nil, err
	}
	var reply mcpToolReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, fmt.Errorf("computeruse: invalid %s reply: %w", name, err)
	}
	if reply.IsError {
		msg := extractReplyText(reply.Content)
		if msg == "" {
			msg = name + " failed"
		}
		return reply.Content, fmt.Errorf("computeruse: %s", msg)
	}
	if dst != nil && len(reply.StructuredContent) > 0 {
		if err := json.Unmarshal(reply.StructuredContent, dst); err != nil {
			return reply.Content, fmt.Errorf("computeruse: decode %s result: %w", name, err)
		}
	}
	return reply.Content, nil
}

func extractReplyText(parts []mcpPart) string {
	for _, p := range parts {
		if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
			return strings.TrimSpace(p.Text)
		}
	}
	return ""
}

type appInfo struct {
	PID    int    `json:"pid"`
	Bundle string `json:"bundle_id"`
	Path   string `json:"launch_path"`
}

func (s *DriverSession) resolvePID(ctx context.Context, bundle string) (int, error) {
	var resp struct {
		Apps []appInfo `json:"apps"`
	}
	if _, err := s.callStructured(ctx, "list_apps", nil, &resp); err != nil {
		return 0, err
	}
	pid := 0
	for _, app := range resp.Apps {
		if app.Bundle != bundle || app.PID <= 0 {
			continue
		}
		if pid != 0 || (!AllowSelfMode() && app.PID == os.Getpid()) {
			return 0, ErrMismatch
		}
		if strings.HasPrefix(strings.ToLower(bundle), "com.apple.") && app.Path != "" && !isAllowedAppleAppPath(app.Path) {
			canonical, err := filepath.EvalSymlinks(app.Path)
			if err != nil || !isAllowedAppleAppPath(canonical) {
				return 0, ErrPrivacyDenied
			}
		}
		pid = app.PID
	}
	return pid, nil
}

// ListWindows returns all non-indicator windows belonging to pid across all Spaces.
func (s *DriverSession) ListWindows(ctx context.Context, pid int) ([]WindowInfo, error) {
	var resp struct {
		Windows []WindowInfo `json:"windows"`
	}
	if _, err := s.callStructured(ctx, "list_windows", map[string]any{"pid": pid}, &resp); err != nil {
		return nil, err
	}
	out := make([]WindowInfo, 0, len(resp.Windows))
	for _, w := range resp.Windows {
		if w.PID == pid && w.ID > 0 && w.Kind != "window_sharing_indicator" {
			out = append(out, w)
		}
	}
	return out, nil
}

// pickWindow prefers an on-current-space visible window with highest Z index,
// falling back to any visible window, then any window with positive bounds.
func pickWindow(ws []WindowInfo, preferTitled bool) (WindowInfo, bool) {
	var best WindowInfo
	bestRank := -1
	for _, w := range ws {
		if w.ID == 0 || w.Bounds.W <= 0 || w.Bounds.H <= 0 {
			continue
		}
		rank := 0
		if w.Visible {
			rank = 1
		}
		if w.Visible && w.Current {
			rank = 2
		}
		if rank > bestRank {
			best = w
			bestRank = rank
			continue
		}
		// Safari also lists untitled auxiliary surfaces without stacking data.
		// Preserve the driver's order among equally ranked browser windows.
		betterZ := w.Z != nil && (best.Z == nil || *w.Z > *best.Z)
		titled := preferTitled && w.Z == nil && best.Z == nil && best.Title == "" && w.Title != ""
		if rank == bestRank && (betterZ || titled) {
			best = w
		}
	}
	return best, bestRank >= 0
}

const (
	bindPoll  = 150 * time.Millisecond
	bindPolls = 48
	// newWindowPoll is when an app that still shows no window is asked for a
	// new one, which gives a normal launch about two seconds.
	newWindowPoll = 14
)

// BindApp locates or background-launches bundle and selects an initial window.
func (s *DriverSession) BindApp(ctx context.Context, bundle string) (Target, error) {
	if deniedBundle(bundle) {
		return Target{}, ErrPrivacyDenied
	}
	s.webHandler = IsWebHandler(bundle)
	t := Target{Bundle: bundle}
	pid, err := s.resolvePID(ctx, bundle)
	if err != nil {
		return t, err
	}
	launched := pid == 0
	if pid == 0 {
		if !launchableBundle(bundle) {
			return t, fmt.Errorf("%w: open %s first", ErrNoWindow, bundle)
		}
		if _, err := s.callStructured(ctx, "launch_app", map[string]any{"bundle_id": bundle}, nil); err != nil {
			return t, err
		}
		for range 40 {
			if err := sleepCtx(ctx, 150*time.Millisecond); err != nil {
				return t, err
			}
			pid, err = s.resolvePID(ctx, bundle)
			if err != nil {
				return t, err
			}
			if pid > 0 {
				break
			}
		}
	}
	if pid <= 0 {
		return t, ErrMismatch
	}
	t.PID = pid
	for i := range bindPolls {
		ws, err := s.ListWindows(ctx, pid)
		if err != nil {
			return t, err
		}
		if len(ws) == 0 && !launched && launchableBundle(bundle) {
			launched = true
			if _, err := s.callStructured(ctx, "launch_app", map[string]any{"bundle_id": bundle}, nil); err != nil {
				return t, err
			}
		} else if w, ok := pickWindow(ws, bundle == "com.apple.Safari"); ok {
			t.Window = w.ID
			if s.foreground {
				_ = s.BringToFront(ctx, t)
			} else if s.vdEnabled {
				_, _ = s.MoveToVirtualDisplay(ctx, t)
			}
			return t, nil
		}
		if i == newWindowPoll {
			// A document app can run without any window, and launching it again
			// does not always open one. The driver runs the menu item behind
			// this shortcut. A refusal leaves the app as it was.
			if _, err := s.callStructured(ctx, "hotkey", map[string]any{
				"pid": pid, "keys": []string{"cmd", "n"}, "delivery_mode": "background",
			}, nil); err != nil && ctx.Err() != nil {
				return t, ctx.Err()
			}
		}
		if err := sleepCtx(ctx, bindPoll); err != nil {
			return t, err
		}
	}
	return t, ErrNoWindow
}

// PickWindow chooses the window of bundle to work in. It keeps the current one
// while that is still there.
func PickWindow(ws []WindowInfo, bundle string, current uint64) (WindowInfo, bool) {
	for _, w := range ws {
		if current != 0 && w.ID == current {
			return w, true
		}
	}
	return pickWindow(ws, bundle == "com.apple.Safari")
}

// BringToFront asks cua-driver to raise the target window for user visibility
// (opt-in watch mode). It refuses denied bundles and invalid targets.
func (s *DriverSession) BringToFront(ctx context.Context, t Target) error {
	if deniedBundle(t.Bundle) || t.PID <= 0 || t.Window == 0 {
		return ErrPrivacyDenied
	}
	_, err := s.callStructured(ctx, "bring_to_front", map[string]any{
		"pid":       t.PID,
		"window_id": t.Window,
	}, nil)
	return err
}

// EnsureVirtualDisplay creates (or reuses) a session-scoped off-screen virtual
// display via agent_display so windows can be moved off the user's screen.
// Any display created here is automatically removed on Stop().
func (s *DriverSession) EnsureVirtualDisplay(ctx context.Context, width, height int, name string) (VirtualDisplay, error) {
	s.vdMu.Lock()
	if s.virtual != nil {
		vd := *s.virtual
		s.vdMu.Unlock()
		return vd, nil
	}
	s.vdMu.Unlock()

	if width <= 0 {
		width = 1920
	}
	if height <= 0 {
		height = 1080
	}
	if strings.TrimSpace(name) == "" {
		name = "Agent Desktop"
	}
	var resp VirtualDisplay
	if _, err := s.callStructured(ctx, "agent_display", map[string]any{
		"action": "create",
		"width":  width,
		"height": height,
		"name":   name,
	}, &resp); err != nil {
		return VirtualDisplay{}, err
	}
	if resp.ID <= 0 || resp.Width <= 0 || resp.Height <= 0 {
		return VirtualDisplay{}, errors.New("computeruse: agent_display returned invalid display metadata")
	}
	if resp.Name == "" {
		resp.Name = name
	}
	s.vdMu.Lock()
	s.virtual = &resp
	s.vdMu.Unlock()
	return resp, nil
}

// RemoveVirtualDisplay removes the session-scoped virtual display if one exists.
func (s *DriverSession) RemoveVirtualDisplay(ctx context.Context) error {
	s.vdMu.Lock()
	vd := s.virtual
	s.virtual = nil
	s.vdMu.Unlock()
	if vd == nil || vd.ID <= 0 {
		return nil
	}
	_, err := s.callStructured(ctx, "agent_display", map[string]any{
		"action":     "remove",
		"display_id": vd.ID,
	}, nil)
	return err
}

// SetWindowFrame repositions and resizes an exact top-level window in desktop coordinates.
func (s *DriverSession) SetWindowFrame(ctx context.Context, t Target, x, y, width, height float64) error {
	if deniedBundle(t.Bundle) || t.PID <= 0 || t.Window == 0 {
		return ErrPrivacyDenied
	}
	if width < 1 || height < 1 {
		return errors.New("computeruse: window width and height must be at least 1")
	}
	_, err := s.callStructured(ctx, "set_window_frame", map[string]any{
		"pid":       t.PID,
		"window_id": t.Window,
		"x":         x,
		"y":         y,
		"width":     width,
		"height":    height,
	}, nil)
	return err
}

// MoveToVirtualDisplay creates or reuses the session's virtual display and moves
// the target window onto it using set_window_frame.
func (s *DriverSession) MoveToVirtualDisplay(ctx context.Context, t Target) (VirtualDisplay, error) {
	if deniedBundle(t.Bundle) || t.PID <= 0 || t.Window == 0 {
		return VirtualDisplay{}, ErrPrivacyDenied
	}
	vd, err := s.EnsureVirtualDisplay(ctx, 1920, 1080, "Agent Desktop")
	if err != nil {
		return VirtualDisplay{}, err
	}
	if err := s.SetWindowFrame(ctx, t, vd.X, vd.Y, vd.Width, vd.Height); err != nil {
		return vd, err
	}
	return vd, nil
}

// Snapshot reads the target window's AX tree and optional full screenshot,
// redacting only visible secure/password controls. Truncated trees succeed.
func (s *DriverSession) Snapshot(ctx context.Context, t Target, opts SnapshotOpts) (WindowSnapshot, error) {
	if deniedBundle(t.Bundle) || t.PID <= 0 || t.Window == 0 {
		return WindowSnapshot{}, ErrPrivacyDenied
	}
	maxElems := opts.MaxElements
	if maxElems <= 0 {
		maxElems = DefaultMaxElements
		// WebKit's depth-first walk counts containers even when the driver
		// omits them from the returned elements. Keep the wall clock bound.
		if t.Bundle == "com.apple.Safari" && opts.Query == "" {
			maxElems = 2500
		}
	}
	maxDim := opts.MaxDimension
	if maxDim <= 0 {
		maxDim = DefaultMaxImageDimension
	}
	timeoutMs := opts.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = DefaultAXTimeoutMs
	}
	args := map[string]any{
		"pid":                t.PID,
		"window_id":          t.Window,
		"tree_format":        "both",
		"max_elements":       maxElems,
		"timeout_ms":         timeoutMs,
		"include_screenshot": opts.IncludeScreenshot,
		"screenshot_format":  "png",
		"max_dimension":      maxDim,
	}
	if opts.Query != "" {
		args["query"] = opts.Query
	}
	if opts.Since != "" {
		args["since"] = opts.Since
	}

	var st struct {
		SnapshotID       string       `json:"snapshot_id"`
		CaptureID        string       `json:"capture_id"`
		UITreeRevision   uint64       `json:"ui_tree_revision"`
		WindowTitle      string       `json:"window_title"`
		WindowBounds     driverBounds `json:"window_bounds"`
		TreeMarkdown     string       `json:"tree_markdown"`
		Elements         []Element    `json:"elements"`
		Observations     []Element    `json:"observations"`
		Truncated        bool         `json:"truncated"`
		TruncationReason string       `json:"truncation_reason"`
		Degraded         bool         `json:"degraded"`
		DegradedReason   string       `json:"degraded_reason"`
		ScreenshotError  struct {
			Code   string `json:"code"`
			Reason string `json:"reason"`
		} `json:"screenshot_error"`
	}
	parts, err := s.callStructured(ctx, "get_window_state", args, &st)
	if err != nil {
		return WindowSnapshot{}, err
	}
	ws, _ := s.ListWindows(ctx, t.PID)
	title := st.WindowTitle
	if title == "" {
		for _, w := range ws {
			if w.ID == t.Window {
				title = w.Title
				break
			}
		}
	}

	secureIndices := map[int]bool{}
	excluded := map[string]bool{}
	var allElems []Element
	allElems = append(allElems, st.Elements...)
	allElems = append(allElems, st.Observations...)
	for _, el := range allElems {
		if (el.Hidden || IsSecureElement(el)) && el.Token != "" {
			excluded[el.Token] = true
		}
		if IsSecureElement(el) && el.Index != nil {
			secureIndices[*el.Index] = true
		}
	}
	secureRects := SecureRects(allElems)
	md := redactMarkdownSecureLines(st.TreeMarkdown, secureIndices)

	snap := WindowSnapshot{
		Target:           t,
		Title:            title,
		SnapshotID:       st.SnapshotID,
		CaptureID:        st.CaptureID,
		UITreeRevision:   st.UITreeRevision,
		Bounds:           st.WindowBounds.rect(),
		TreeMarkdown:     md,
		Truncated:        st.Truncated,
		TruncationReason: st.TruncationReason,
		Degraded:         st.Degraded,
		DegradedReason:   st.DegradedReason,
		RedactedCount:    len(secureRects),
		Windows:          ws,
	}

	// The same node may appear in both elements and observations.
	for _, el := range allElems {
		if !el.Hidden && !IsSecureElement(el) && !excluded[el.Token] && (el.Index == nil || !secureIndices[*el.Index]) {
			snap.Elements = append(snap.Elements, el)
		}
	}
	if opts.IncludeScreenshot {
		for _, p := range parts {
			if p.Type == "image" && p.MimeType == "image/png" && p.Data != "" {
				rawPNG, err := base64.StdEncoding.DecodeString(p.Data)
				if err != nil {
					return WindowSnapshot{}, fmt.Errorf("computeruse: invalid screenshot base64: %w", err)
				}
				cfg, err := png.DecodeConfig(bytes.NewReader(rawPNG))
				if err != nil {
					return WindowSnapshot{}, fmt.Errorf("computeruse: invalid screenshot png: %w", err)
				}
				snap.ScreenshotWidth = cfg.Width
				snap.ScreenshotHeight = cfg.Height
				if len(secureRects) > 0 && snap.Bounds.W > 0 && snap.Bounds.H > 0 {
					img, err := png.Decode(bytes.NewReader(rawPNG))
					if err != nil {
						return WindowSnapshot{}, err
					}
					masked := MaskRectsToImage(img, secureRects, snap.Bounds)
					var buf bytes.Buffer
					if err := png.Encode(&buf, masked); err != nil {
						return WindowSnapshot{}, err
					}
					snap.PNG = buf.Bytes()
				} else {
					snap.PNG = rawPNG
				}
				break
			}
		}
		if len(snap.PNG) == 0 {
			snap.PictureProblem = pictureProblem(st.ScreenshotError.Code + " " + st.ScreenshotError.Reason)
		}
	}
	return snap, nil
}

var markdownRowPrefix = regexp.MustCompile(`^\s*\[(\d+)\]`)

func redactMarkdownSecureLines(md string, secureIndices map[int]bool) string {
	if len(secureIndices) == 0 || md == "" {
		return md
	}
	lines := strings.Split(md, "\n")
	for i, line := range lines {
		m := markdownRowPrefix.FindStringSubmatch(line)
		if len(m) != 2 {
			continue
		}
		var idx int
		if _, err := fmt.Sscanf(m[1], "%d", &idx); err == nil && secureIndices[idx] {
			lines[i] = fmt.Sprintf("[%d] AXSecureTextField [REDACTED]", idx)
		}
	}
	return strings.Join(lines, "\n")
}

// Why a picture did not arrive.
const (
	// PictureConsent means the system has not asked about direct capture yet.
	PictureConsent = "consent"
	// PictureFailed means the capture failed for another reason.
	PictureFailed = "failed"
)

func pictureProblem(reason string) string {
	if strings.Contains(reason, "direct_capture_consent_required") {
		return PictureConsent
	}
	return PictureFailed
}

// TestPicture captures the main display once, checks that a picture came back
// and drops it.
func (s *DriverSession) TestPicture(ctx context.Context) error {
	parts, err := s.callStructured(ctx, "get_desktop_state", map[string]any{"max_image_dimension": 640}, nil)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if p.Type != "image" {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(p.Data)
		if err != nil {
			return fmt.Errorf("computeruse: invalid test picture: %w", err)
		}
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			return fmt.Errorf("computeruse: invalid test picture: %w", err)
		}
		return nil
	}
	return errors.New("computeruse: no test picture came back")
}

// Zoom captures a cropped high-detail image of a window region in screenshot pixel coordinates.
func (s *DriverSession) Zoom(ctx context.Context, t Target, x1, y1, x2, y2 float64) ([]byte, string, error) {
	if deniedBundle(t.Bundle) || t.PID <= 0 || t.Window == 0 {
		return nil, "", ErrPrivacyDenied
	}
	parts, err := s.callStructured(ctx, "zoom", map[string]any{
		"pid":       t.PID,
		"window_id": t.Window,
		"x1":        x1,
		"y1":        y1,
		"x2":        x2,
		"y2":        y2,
	}, nil)
	if err != nil {
		return nil, "", err
	}
	for _, p := range parts {
		if p.Type == "image" && p.Data != "" {
			data, err := base64.StdEncoding.DecodeString(p.Data)
			if err != nil {
				return nil, "", err
			}
			// Re-encode JPEG zoom output to PNG if needed for uniform provider transport.
			if p.MimeType == "image/png" {
				return data, "image/png", nil
			}
			img, _, err := image.Decode(bytes.NewReader(data))
			if err != nil {
				return nil, "", err
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return nil, "", err
			}
			return buf.Bytes(), "image/png", nil
		}
	}
	return nil, "", errors.New("computeruse: zoom returned no image")
}

// DrawPath executes a continuous multi-point freehand stroke in window-local
// screenshot coordinates using native macOS CGEvents. It raises the target
// window first so Metal/PencilKit canvases receive the drag sequence.
func (s *DriverSession) DrawPath(ctx context.Context, t Target, snap WindowSnapshot, pts []Point, durationMs int) (ActionReceipt, error) {
	if deniedBundle(t.Bundle) || t.PID <= 0 || t.Window == 0 || (!AllowSelfMode() && t.PID == os.Getpid()) {
		return ActionReceipt{Tool: "draw_path", Code: "denied"}, ErrPrivacyDenied
	}
	screenPts, ok := ScreenshotPathToScreen(pts, snap)
	if !ok {
		return ActionReceipt{Tool: "draw_path", Code: "invalid_action", Message: "draw_path requires at least 2 points and valid window bounds"}, errors.New("draw_path requires at least 2 points and valid window bounds")
	}
	_ = s.BringToFront(ctx, t)
	ShowPathOverlay(screenPts, "draw_path", false)
	if err := DrawScreenPath(ctx, screenPts, durationMs); err != nil {
		return ActionReceipt{Tool: "draw_path", Code: "dispatch_error", Message: err.Error()}, err
	}
	return ActionReceipt{
		Tool:       "draw_path",
		Dispatched: true,
		Effect:     "ok",
		Message:    fmt.Sprintf("drew %d-point stroke", len(screenPts)),
	}, nil
}

// Dispatch executes one validated background action via cua-driver 0.76.8 and returns
// its structured receipt without treating refusals as dispatched side effects.
func (s *DriverSession) Dispatch(ctx context.Context, t Target, req ActionRequest) (ActionReceipt, error) {
	if deniedBundle(t.Bundle) || t.PID <= 0 || t.Window == 0 || (!AllowSelfMode() && t.PID == os.Getpid()) {
		return ActionReceipt{Code: "denied"}, ErrPrivacyDenied
	}
	tool, args, err := s.buildDriverCall(t, req)
	if err != nil {
		return ActionReceipt{Tool: tool, Code: "invalid_action", Message: err.Error()}, err
	}
	raw, err := s.caller.CallTool(ctx, tool, args)
	if err != nil {
		return ActionReceipt{Tool: tool, Code: "transport_error", Message: err.Error()}, err
	}
	var reply mcpToolReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return ActionReceipt{Tool: tool, IsError: true, Code: "invalid_reply", Message: err.Error()}, err
	}
	receipt := ActionReceipt{
		Tool:    tool,
		IsError: reply.IsError,
		Message: extractReplyText(reply.Content),
	}
	var sc struct {
		Effect                   string `json:"effect"`
		Code                     string `json:"code"`
		Reason                   string `json:"reason"`
		UserDisturbance          string `json:"user_disturbance"`
		SelfActivationSuppressed *bool  `json:"self_activation_suppressed"`
	}
	if len(reply.StructuredContent) > 0 {
		_ = json.Unmarshal(reply.StructuredContent, &sc)
		receipt.Effect = sc.Effect
		receipt.Code = sc.Code
		receipt.Reason = sc.Reason
		receipt.UserDisturbance = sc.UserDisturbance
		receipt.SelfActivationSuppressed = sc.SelfActivationSuppressed
	}
	refused := receipt.Effect == "refused" ||
		receipt.Code == "background_unavailable" ||
		receipt.Code == "stale_revision" ||
		receipt.Code == "target_focus_unconfirmed" ||
		receipt.Code == "select_menu_would_raise_window" ||
		receipt.Code == "popup_menu_would_raise_window" ||
		receipt.Code == "context_menu_would_raise_window" ||
		receipt.Code == "drag_and_drop_session" ||
		receipt.Code == "user_busy"
	receipt.Dispatched = !refused && !reply.IsError
	return receipt, nil
}

func (s *DriverSession) buildDriverCall(t Target, req ActionRequest) (string, map[string]any, error) {
	args := map[string]any{}
	addRevision := func() {
		if req.Revision > 0 {
			args["ui_tree_revision"] = req.Revision
		}
	}
	addTarget := func(requireTarget bool) error {
		if req.ElementToken != "" {
			args["element_token"] = req.ElementToken
			return nil
		}
		if req.X != nil && req.Y != nil {
			args["pid"] = t.PID
			args["window_id"] = t.Window
			args["x"] = *req.X
			args["y"] = *req.Y
			if req.FromZoom {
				args["from_zoom"] = true
			} else if req.CaptureID != "" {
				args["capture_id"] = req.CaptureID
			}
			return nil
		}
		if requireTarget {
			return errors.New("provide element_token or both x and y")
		}
		args["pid"] = t.PID
		args["window_id"] = t.Window
		return nil
	}

	switch req.Action {
	case "open_url":
		if !s.webHandler {
			return "launch_app", nil, errors.New("application does not advertise http/https URL handling")
		}
		if !validateWebURL(req.URL) {
			return "launch_app", nil, errors.New("provide a valid absolute http or https URL without embedded credentials")
		}
		return "launch_app", map[string]any{
			"bundle_id": t.Bundle,
			"urls":      []string{strings.TrimSpace(req.URL)},
		}, nil

	case "click":
		if err := addTarget(true); err != nil {
			return "click", nil, err
		}
		args["delivery_mode"] = "background"
		if req.Button != "" {
			args["button"] = req.Button
		}
		if len(req.Modifiers) > 0 {
			args["modifier"] = req.Modifiers
		}
		if req.AXAction != "" {
			args["action"] = req.AXAction
		}
		addRevision()
		return "click", args, nil

	case "double_click":
		if err := addTarget(true); err != nil {
			return "double_click", nil, err
		}
		args["delivery_mode"] = "background"
		addRevision()
		return "double_click", args, nil

	case "right_click":
		if err := addTarget(true); err != nil {
			return "right_click", nil, err
		}
		args["delivery_mode"] = "background"
		if len(req.Modifiers) > 0 {
			args["modifier"] = req.Modifiers
		}
		addRevision()
		return "right_click", args, nil

	case "type_text":
		if req.Text == "" {
			return "type_text", nil, errors.New("text is required for type_text")
		}
		if err := addTarget(false); err != nil {
			return "type_text", nil, err
		}
		args["text"] = req.Text
		args["delivery_mode"] = "background"
		addRevision()
		return "type_text", args, nil

	case "set_value":
		if req.ElementToken == "" {
			return "set_value", nil, errors.New("element_token is required for set_value")
		}
		args["element_token"] = req.ElementToken
		args["value"] = req.Text
		addRevision()
		return "set_value", args, nil

	case "press_key":
		if strings.TrimSpace(req.Key) == "" {
			return "press_key", nil, errors.New("key is required for press_key")
		}
		if err := addTarget(false); err != nil {
			return "press_key", nil, err
		}
		args["key"] = strings.TrimSpace(req.Key)
		if len(req.Modifiers) > 0 {
			args["modifiers"] = req.Modifiers
		}
		args["delivery_mode"] = "background"
		addRevision()
		return "press_key", args, nil

	case "hotkey":
		if len(req.Keys) < 2 {
			return "hotkey", nil, errors.New("hotkey requires at least two keys (modifiers + key)")
		}
		if err := addTarget(false); err != nil {
			return "hotkey", nil, err
		}
		args["keys"] = req.Keys
		args["delivery_mode"] = "background"
		addRevision()
		return "hotkey", args, nil

	case "scroll":
		switch req.Direction {
		case "up", "down", "left", "right":
		default:
			return "scroll", nil, errors.New("direction must be up, down, left, or right")
		}
		if err := addTarget(false); err != nil {
			return "scroll", nil, err
		}
		args["direction"] = req.Direction
		by := req.By
		if by == "" {
			if req.Direction == "up" || req.Direction == "down" {
				by = "page"
			} else {
				by = "line"
			}
		}
		args["by"] = by
		amount := req.Amount
		if amount <= 0 {
			if by == "page" {
				amount = 1
			} else {
				amount = 4
			}
		}
		if amount > 20 {
			amount = 20
		}
		args["amount"] = amount
		args["delivery_mode"] = "background"
		addRevision()
		return "scroll", args, nil

	case "drag":
		if req.FromX == nil || req.FromY == nil || req.ToX == nil || req.ToY == nil {
			return "drag", nil, errors.New("from_x, from_y, to_x, and to_y are required for drag")
		}
		args["pid"] = t.PID
		args["window_id"] = t.Window
		args["from_x"] = *req.FromX
		args["from_y"] = *req.FromY
		args["to_x"] = *req.ToX
		args["to_y"] = *req.ToY
		if req.FromZoom {
			args["from_zoom"] = true
		}
		if len(req.Modifiers) > 0 {
			args["modifier"] = req.Modifiers
		}
		if s.foreground {
			args["delivery_mode"] = "foreground"
		} else {
			args["delivery_mode"] = "background"
		}
		addRevision()
		return "drag", args, nil

	case "invoke_menu":
		if len(req.MenuPath) == 0 || len(req.MenuPath) > 16 {
			return "invoke_menu", nil, errors.New("menu_path must contain 1 to 16 menu labels")
		}
		args["pid"] = t.PID
		args["window_id"] = t.Window
		args["path"] = req.MenuPath
		args["delivery_mode"] = "background"
		return "invoke_menu", args, nil

	default:
		return "", nil, fmt.Errorf("unknown action %q", req.Action)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
