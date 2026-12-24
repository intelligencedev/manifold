package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cu "manifold/internal/computeruse"
	"manifold/internal/computeruse/provider"

	"github.com/stretchr/testify/require"
)

type fakeDesktopDriver struct {
	webHandler  bool
	windows     func() []cu.WindowInfo
	readable    func(cu.Target) error
	snaps       []cu.WindowSnapshot
	snapCalls   int
	screenshots []bool
	dispatched  []cu.ActionRequest
	drawnPaths  [][]cu.Point
	receiptFn   func(cu.ActionRequest) (cu.ActionReceipt, error)
}

func (f *fakeDesktopDriver) WebHandler() bool { return f.webHandler }

func (f *fakeDesktopDriver) ListWindows(_ context.Context, pid int) ([]cu.WindowInfo, error) {
	if f.windows != nil {
		return f.windows(), nil
	}
	return []cu.WindowInfo{{ID: 10, PID: pid, Title: "Safari"}}, nil
}

func (f *fakeDesktopDriver) Snapshot(_ context.Context, t cu.Target, opts cu.SnapshotOpts) (cu.WindowSnapshot, error) {
	if f.readable != nil {
		if err := f.readable(t); err != nil {
			return cu.WindowSnapshot{}, err
		}
	}
	idx := f.snapCalls
	if idx >= len(f.snaps) {
		idx = len(f.snaps) - 1
	}
	f.snapCalls++
	f.screenshots = append(f.screenshots, opts.IncludeScreenshot)
	s := f.snaps[idx]
	s.Target = t
	return s, nil
}

func (f *fakeDesktopDriver) Zoom(_ context.Context, _ cu.Target, _, _, _, _ float64) ([]byte, string, error) {
	return []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, "image/png", nil
}

func (f *fakeDesktopDriver) DrawPath(_ context.Context, _ cu.Target, _ cu.WindowSnapshot, pts []cu.Point, _ int) (cu.ActionReceipt, error) {
	f.drawnPaths = append(f.drawnPaths, pts)
	return cu.ActionReceipt{Tool: "draw_path", Dispatched: true, Effect: "ok"}, nil
}

func (f *fakeDesktopDriver) Dispatch(_ context.Context, _ cu.Target, req cu.ActionRequest) (cu.ActionReceipt, error) {
	f.dispatched = append(f.dispatched, req)
	if f.receiptFn != nil {
		return f.receiptFn(req)
	}
	return cu.ActionReceipt{Tool: req.Action, Dispatched: true, Effect: "ok"}, nil
}

func TestPruneHistoryImagesKeepsLatestWindow(t *testing.T) {
	t.Parallel()
	imgPart := provider.PNGImagePart([]byte{1, 2, 3}, "high")
	history := []provider.MultimodalMessage{
		{Role: "system", Text: "sys"},
		{Role: "user", Parts: []provider.ContentPart{provider.TextPart("1"), imgPart}},
		{Role: "assistant", Text: "{}"},
		{Role: "user", Parts: []provider.ContentPart{provider.TextPart("2"), imgPart}},
		{Role: "assistant", Text: "{}"},
		{Role: "user", Parts: []provider.ContentPart{provider.TextPart("3"), imgPart}},
		{Role: "assistant", Text: "{}"},
		{Role: "user", Parts: []provider.ContentPart{provider.TextPart("4"), imgPart}},
	}
	pruneHistoryImages(history, 2)
	countImages := func(m provider.MultimodalMessage) int {
		n := 0
		for _, p := range m.Parts {
			if p.Type == "image_url" {
				n++
			}
		}
		return n
	}
	require.Equal(t, 0, countImages(history[1]))
	require.Equal(t, 0, countImages(history[3]))
	require.Equal(t, 1, countImages(history[5]))
	require.Equal(t, 1, countImages(history[7]))
}

func TestRunnerMultiTurnRefusalRecoveryAndIrreversibleTracking(t *testing.T) {
	var step atomic.Int32
	responses := []string{
		`{"thought":"open url","action":"open_url","element_token":"","x":0,"y":0,"from_x":0,"from_y":0,"to_x":0,"to_y":0,"x1":0,"y1":0,"x2":0,"y2":0,"from_zoom":false,"button":"","ax_action":"","text":"","key":"","keys":[],"modifiers":[],"direction":"","by":"","amount":0,"menu_path":[],"url":"https://www.reddit.com/r/LocalLLaMA/","query":"","window_id":0,"wait_ms":0,"irreversible":false,"summary":""}`,
		`{"thought":"try typing","action":"type_text","element_token":"s1:2","x":0,"y":0,"from_x":0,"from_y":0,"to_x":0,"to_y":0,"x1":0,"y1":0,"x2":0,"y2":0,"from_zoom":false,"button":"","ax_action":"","text":"muse glimmer","key":"","keys":[],"modifiers":[],"direction":"","by":"","amount":0,"menu_path":[],"url":"","query":"","window_id":0,"wait_ms":0,"irreversible":true,"summary":""}`,
		`{"thought":"done reading","action":"done","element_token":"","x":0,"y":0,"from_x":0,"from_y":0,"to_x":0,"to_y":0,"x1":0,"y1":0,"x2":0,"y2":0,"from_zoom":false,"button":"","ax_action":"","text":"","key":"","keys":[],"modifiers":[],"direction":"","by":"","amount":0,"menu_path":[],"url":"","query":"","window_id":0,"wait_ms":0,"irreversible":false,"summary":"Found temperature 0.7 and Q4_K_M quantization."}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(step.Add(1)) - 1
		if i >= len(responses) {
			i = len(responses) - 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": responses[i]}}},
		})
	}))
	defer srv.Close()

	d := testDesktop(t, filepath.Join(t.TempDir(), "runner.db"))
	d.directChat = true
	opID := randomID()
	runID := randomID()
	_, err := d.db.Exec(`INSERT INTO cu_operations(id,run_id,strategy,scope,target,status,step,epoch,created,updated) VALUES(?,?,?,?,?,'running',0,0,unixepoch(),unixepoch())`, opID, runID, "vision_v2", "com.apple.Safari", "com.apple.Safari")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	o := &operation{
		id:       opID,
		grant:    cu.Grant{ID: "g", ExpiresAt: time.Now().Add(time.Minute)},
		scope:    &cu.TaskScope{App: "Safari", Bundle: "com.apple.Safari", Goal: "Safari: research Muse Glimmer"},
		target:   cu.Target{Bundle: "com.apple.Safari", PID: 123, Window: 10},
		ctx:      ctx,
		cancel:   cancel,
		decision: make(chan bool, 1),
		steer:    make(chan string, 8),
		route: routing{
			directChat: true,
			model:      provider.OpenAICompat{BaseURL: srv.URL + "/v1", DefaultModel: "vision"},
			session:    opID,
			expires:    time.Now().Add(time.Minute),
		},
	}

	ds := &fakeDesktopDriver{
		webHandler: true,
		snaps: []cu.WindowSnapshot{
			{Title: "Safari", ScreenshotWidth: 1000, ScreenshotHeight: 700, PNG: []byte{1}, TreeMarkdown: "[1] AXTextField"},
		},
		receiptFn: func(req cu.ActionRequest) (cu.ActionReceipt, error) {
			if req.Action == "type_text" {
				// Simulate driver refusing background delivery — must NOT count as dispatched irreversible effect.
				return cu.ActionReceipt{Tool: "type_text", Dispatched: false, Effect: "refused", Code: "background_unavailable"}, nil
			}
			return cu.ActionReceipt{Tool: "launch_app", Dispatched: true, Effect: "ok"}, nil
		},
	}

	status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
	require.Equal(t, "verified", status)
	require.True(t, verified)
	require.Contains(t, summary, "temperature 0.7")
	require.Empty(t, o.dispatched, "refused irreversible action must not be recorded as dispatched")
	require.Len(t, ds.dispatched, 2)
}

func actionJSON(fields string) string {
	base := map[string]any{
		"thought":       "step",
		"action":        "done",
		"element_token": "",
		"x":             0,
		"y":             0,
		"from_x":        0,
		"from_y":        0,
		"to_x":          0,
		"to_y":          0,
		"points":        []cu.Point{},
		"x1":            0,
		"y1":            0,
		"x2":            0,
		"y2":            0,
		"from_zoom":     false,
		"button":        "",
		"ax_action":     "",
		"text":          "",
		"key":           "",
		"keys":          []string{},
		"modifiers":     []string{},
		"direction":     "",
		"by":            "",
		"amount":        0,
		"menu_path":     []string{},
		"url":           "",
		"query":         "",
		"window_id":     0,
		"wait_ms":       0,
		"irreversible":  false,
		"summary":       "",
	}
	var over map[string]any
	_ = json.Unmarshal([]byte(fields), &over)
	for k, v := range over {
		base[k] = v
	}
	raw, _ := json.Marshal(base)
	return string(raw)
}

func newTestRunnerOp(t *testing.T, baseURL string, directChat bool) (*Desktop, *operation) {
	t.Helper()
	d := testDesktop(t, filepath.Join(t.TempDir(), "runner.db"))
	d.directChat = directChat
	opID := randomID()
	runID := randomID()
	_, err := d.db.Exec(`INSERT INTO cu_operations(id,run_id,strategy,scope,target,status,step,epoch,created,updated) VALUES(?,?,?,?,?,'running',0,0,unixepoch(),unixepoch())`, opID, runID, "vision_v2", "com.apple.Safari", "com.apple.Safari")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	o := &operation{
		id:       opID,
		grant:    cu.Grant{ID: "g", ExpiresAt: time.Now().Add(time.Minute)},
		scope:    &cu.TaskScope{App: "Safari", Bundle: "com.apple.Safari", Goal: "Safari: test"},
		target:   cu.Target{Bundle: "com.apple.Safari", PID: 123, Window: 10},
		ctx:      ctx,
		cancel:   cancel,
		decision: make(chan bool, 1),
		steer:    make(chan string, 8),
		route: routing{
			directChat: directChat,
			model:      provider.OpenAICompat{BaseURL: baseURL + "/v1", DefaultModel: "vision"},
			session:    opID,
			expires:    time.Now().Add(time.Minute),
		},
	}
	return d, o
}

func scriptModelServer(t *testing.T, responses []string) *httptest.Server {
	t.Helper()
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(step.Add(1)) - 1
		if i >= len(responses) {
			i = len(responses) - 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": responses[i]}}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunnerZoomInspectSwitchWindowCoordClickAndCommit(t *testing.T) {
	srv := scriptModelServer(t, []string{
		actionJSON(`{"action":"inspect","query":"search"}`),
		actionJSON(`{"action":"zoom","x1":10,"y1":20,"x2":110,"y2":120}`),
		actionJSON(`{"action":"switch_window","window_id":10}`),
		actionJSON(`{"action":"click","x":55,"y":65,"from_zoom":true}`),
		actionJSON(`{"action":"invoke_menu","menu_path":["File","New Window"],"irreversible":true}`),
		actionJSON(`{"action":"done","summary":"completed all steps"}`),
	})
	d, o := newTestRunnerOp(t, srv.URL, true)
	ds := &fakeDesktopDriver{
		webHandler: true,
		snaps: []cu.WindowSnapshot{
			{Title: "Safari", CaptureID: "cap1", UITreeRevision: 7, ScreenshotWidth: 1000, ScreenshotHeight: 700, PNG: []byte{1}, TreeMarkdown: "[1] AXTextField"},
		},
	}
	status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
	require.Equal(t, "verified", status)
	require.True(t, verified)
	require.Equal(t, "completed all steps", summary)
	require.Len(t, ds.dispatched, 2)
	require.Equal(t, "click", ds.dispatched[0].Action)
	require.NotNil(t, ds.dispatched[0].X)
	require.Equal(t, 55.0, *ds.dispatched[0].X)
	require.Equal(t, "cap1", ds.dispatched[0].CaptureID)
	require.True(t, ds.dispatched[0].FromZoom)
	require.Equal(t, "invoke_menu", ds.dispatched[1].Action)
	require.Equal(t, []string{"File", "New Window"}, ds.dispatched[1].MenuPath)
	require.Len(t, o.dispatched, 1)
	require.Equal(t, "invoke_menu", o.dispatched[0].Action)
}

func TestRunnerBlockedAndInvalidStreakAndCancellation(t *testing.T) {
	t.Run("blocked", func(t *testing.T) {
		srv := scriptModelServer(t, []string{actionJSON(`{"action":"blocked","summary":"login required"}`)})
		d, o := newTestRunnerOp(t, srv.URL, true)
		ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{Title: "Safari", PNG: []byte{1}}}}
		status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
		require.Equal(t, "blocked", status)
		require.False(t, verified)
		require.Equal(t, "login required", summary)
	})

	t.Run("invalid json fails during structured inference", func(t *testing.T) {
		srv := scriptModelServer(t, []string{"{not-json", "{still-bad", "{nope"})
		d, o := newTestRunnerOp(t, srv.URL, true)
		ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{Title: "Safari", PNG: []byte{1}}}}
		status, _, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
		require.Equal(t, "model error", status)
		require.False(t, verified)
	})

	t.Run("takeover check", func(t *testing.T) {
		srv := scriptModelServer(t, []string{actionJSON(`{"action":"done","summary":"should not reach"}`)})
		d, o := newTestRunnerOp(t, srv.URL, true)
		ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{Title: "Safari", PNG: []byte{1}}}}
		status, _, verified := d.runDriverLoop(o, ds, func(uint64) error { return cu.ErrTakeover }, 1)
		require.Equal(t, "paused • user input detected", status)
		require.False(t, verified)
	})

	t.Run("approval denied", func(t *testing.T) {
		srv := scriptModelServer(t, []string{actionJSON(`{"action":"click","element_token":"s1:1","irreversible":true}`)})
		d, o := newTestRunnerOp(t, srv.URL, false)
		o.decision <- false
		ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{Title: "Safari", PNG: []byte{1}}}}
		status, _, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
		require.Equal(t, "denied", status)
		require.False(t, verified)
		require.Empty(t, ds.dispatched)
	})
}

func TestFormatObservationAndHelpers(t *testing.T) {
	t.Parallel()
	snap := cu.WindowSnapshot{
		Target:           cu.Target{Bundle: "com.apple.Safari", PID: 42, Window: 9},
		Title:            "Reddit",
		ScreenshotWidth:  1440,
		ScreenshotHeight: 900,
		UITreeRevision:   3,
		RedactedCount:    2,
		Truncated:        true,
		TruncationReason: "max_elements",
		Degraded:         true,
		DegradedReason:   "slow",
		Windows:          []cu.WindowInfo{{ID: 9, Title: "Reddit"}, {ID: 10, Title: "Docs"}},
		TreeMarkdown:     string(make([]byte, 17000)),
	}
	out := formatObservation(snap, "Research", true, 2, &cu.ActionReceipt{Tool: "click", Dispatched: true}, "note here")
	require.Contains(t, out, "Redacted 2 visible secure/password control(s).")
	require.Contains(t, out, "AX tree truncated (max_elements)")
	require.Contains(t, out, "AX tree degraded (slow)")
	require.Contains(t, out, "App windows: 9:\"Reddit\", 10:\"Docs\"")
	require.Contains(t, out, "Last action receipt:")
	require.Contains(t, out, "Note: note here")
	require.Contains(t, out, "AX markdown truncated for context")

	require.Equal(t, "paused • user input detected", takeoverOrAccess(cu.ErrTakeover))
	require.Equal(t, needsPermission, takeoverOrAccess(cu.ErrHostAccess))
	require.Contains(t, endWords(cu.ErrHostAccess, "Safari"), "Settings, Reach")
	require.Equal(t, needsPermission, takeoverOrAccess(cu.ErrAppAccess))
	require.Contains(t, endWords(cu.ErrAppAccess, "Safari"), "control Safari yet")
	require.Equal(t, cu.ErrTakeover.Error(), endWords(cu.ErrTakeover, "Safari"))
	require.Equal(t, "stopped", takeoverOrAccess(context.Canceled))
	require.Equal(t, "expired", takeoverOrAccess(context.DeadlineExceeded))
	require.Equal(t, "b", firstNonEmpty("", "  ", "b", "c"))
	require.Equal(t, "", firstNonEmpty("", " "))
}

func TestRunnerDrawPathLiveSteeringAndDryRun(t *testing.T) {
	t.Cleanup(cu.ResetRuntimeFlags)

	t.Run("draw_path and live steering", func(t *testing.T) {
		cu.ResetRuntimeFlags()
		srv := scriptModelServer(t, []string{
			actionJSON(`{"action":"draw_path","points":[{"x":100,"y":100},{"x":140,"y":140},{"x":180,"y":100}]}`),
			actionJSON(`{"action":"done","summary":"drew smile"}`),
		})
		d, o := newTestRunnerOp(t, srv.URL, true)
		d.current = o
		d.view.Chat = "chat-1"
		require.NoError(t, d.Steer("chat-1", "make the smile bigger"))

		ds := &fakeDesktopDriver{
			snaps: []cu.WindowSnapshot{
				{Title: "Freeform", Bounds: cu.Rect{X: 0, Y: 0, W: 800, H: 600}, ScreenshotWidth: 800, ScreenshotHeight: 600, PNG: []byte{1}},
			},
		}
		status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
		require.Equal(t, "verified", status)
		require.True(t, verified)
		require.Equal(t, "drew smile", summary)
		require.Len(t, ds.drawnPaths, 1)
		require.Len(t, ds.drawnPaths[0], 3)
	})

	t.Run("dry_run previews without dispatching", func(t *testing.T) {
		cu.ApplyRuntimeFlags(cu.Settings{DryRun: true})
		defer cu.ResetRuntimeFlags()
		srv := scriptModelServer(t, []string{
			actionJSON(`{"action":"click","x":120,"y":80}`),
			actionJSON(`{"action":"done","summary":"dry run complete"}`),
		})
		d, o := newTestRunnerOp(t, srv.URL, true)
		ds := &fakeDesktopDriver{
			snaps: []cu.WindowSnapshot{
				{Title: "Calculator", Bounds: cu.Rect{X: 0, Y: 0, W: 400, H: 500}, ScreenshotWidth: 400, ScreenshotHeight: 500, PNG: []byte{1}},
			},
		}
		status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
		require.Equal(t, previewed, status)
		require.False(t, verified, "a dry run changes nothing")
		require.Equal(t, "dry run complete", summary)
		require.Empty(t, ds.dispatched, "dry run must not dispatch OS actions")
	})

	t.Run("repeated identical action stops cleanly as blocked", func(t *testing.T) {
		cu.ResetRuntimeFlags()
		sameClick := actionJSON(`{"action":"click","x":120,"y":80}`)
		srv := scriptModelServer(t, []string{sameClick, sameClick, sameClick, sameClick})
		d, o := newTestRunnerOp(t, srv.URL, true)
		ds := &fakeDesktopDriver{
			snaps: []cu.WindowSnapshot{
				{Title: "Calculator", Bounds: cu.Rect{X: 0, Y: 0, W: 400, H: 500}, ScreenshotWidth: 400, ScreenshotHeight: 500, PNG: []byte{1}},
			},
		}
		status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
		require.Equal(t, "blocked", status)
		require.False(t, verified)
		require.Contains(t, summary, "repeating identical action")
		require.Len(t, ds.dispatched, 3)
	})
}

func TestStopCountsTheStepUnderWayAndBlocksTheNextTask(t *testing.T) {
	srv := scriptModelServer(t, []string{actionJSON(`{"action":"click","element_token":"s1:1","irreversible":true}`)})
	d, o := newTestRunnerOp(t, srv.URL, true)
	d.EnableStop()
	before := d.Stops()
	d.current = o
	ds := &fakeDesktopDriver{
		snaps: []cu.WindowSnapshot{{Title: "Safari", PNG: []byte{1}}},
		receiptFn: func(cu.ActionRequest) (cu.ActionReceipt, error) {
			d.Stop()
			return cu.ActionReceipt{Tool: "click", Code: "transport_error"}, fmt.Errorf("%w: %w", cu.ErrMCPUnanswered, context.Canceled)
		},
	}
	status, _, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
	require.Equal(t, "stopped", status)
	require.False(t, verified)
	require.Equal(t, 1, o.step)
	require.True(t, o.stopped)
	require.Equal(t, "outcome_unknown", o.dispatched[0].Effect)
	var state string
	require.NoError(t, d.db.QueryRow(`SELECT state FROM cu_effects WHERE operation=?`, o.id).Scan(&state))
	require.Equal(t, "outcome_unknown", state)

	d.current = nil
	scope := &cu.TaskScope{App: "Safari", Bundle: "com.apple.Safari", Goal: "Safari: again"}
	d.lookup = func(context.Context, string, bool) (Routes, error) { return Routes{Vision: o.route.model}, nil }
	require.ErrorIs(t, d.start(t.Context(), "chat", scope, nil, before), ErrStopped)

	// The keys also count between two tasks of an agent.
	between := d.Stops()
	d.Stop()
	require.ErrorIs(t, d.start(t.Context(), "chat", scope, nil, between), ErrStopped)
	require.Nil(t, d.current)
}

func TestRunnerDecisionsFirst(t *testing.T) {
	const done = `{"action":"done","summary":"verified"}`
	const typeText = `{"action":"type_text","text":"Manifold"}`
	const key = `{"action":"press_key","key":"return"}`
	for _, tc := range []struct {
		name   string
		picks  []string
		vision []string
		shots  []bool
		steps  int
	}{
		{"calculator", []string{"click_element", "click_element", "click_element", "click_element", "done"}, []string{done}, []bool{false, false, false, false, false, true}, 4},
		{"offline", []string{"error"}, []string{key, done}, []bool{false, true, true}, 1},
		{"timeout", []string{"timeout"}, []string{key, done}, []bool{false, true, true}, 1},
		{"safari", []string{"escalate_vision", "click_element", "done"}, []string{typeText, key, done}, []bool{false, true, true, false, false, true}, 3},
		{"unchanged", []string{"click_element", "click_element"}, []string{key, done}, []bool{false, false, false, true, true}, 3},
		{"refused", []string{"click_element", "click_element"}, []string{key, key, done}, []bool{false, true, false, true, true}, 4},
		{"deny", []string{"click_element"}, nil, []bool{false}, 0},
		{"approve", []string{"click_element"}, []string{done}, []bool{false, true}, 1},
		{"shadow", []string{"click_element", "done"}, []string{key, done}, []bool{true, true}, 1},
		{"steer", nil, []string{key, done}, []bool{true, true}, 1},
		{"dry", []string{"click_element"}, []string{done}, []bool{false, true}, 1},
		{"loop", []string{"click_element", "click_element"}, []string{done}, []bool{false, false, true}, 1},
		{"blind", []string{"done"}, []string{done}, []bool{false, true}, 0},
		{"recovered", []string{"click_element", "done"}, []string{done}, []bool{false, true, false, true}, 1},
		{"degraded", nil, []string{key, done}, []bool{false, true, true}, 1},
		{"truncated", nil, []string{key, done}, []bool{false, true, true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "dry" {
				cu.ApplyRuntimeFlags(cu.Settings{DryRun: true})
				t.Cleanup(cu.ResetRuntimeFlags)
			}
			var turns atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				idx := int(turns.Add(1)) - 1
				body, _ := io.ReadAll(r.Body)
				if idx >= len(tc.vision) {
					t.Error("unexpected vision call")
					http.Error(w, "unexpected", 400)
					return
				}
				if tc.name == "calculator" {
					for _, text := range []string{"Prior fast-path steps", "Step 1 decisions", "Step 2 decisions", "verify visually", "image_url"} {
						if !strings.Contains(string(body), text) {
							t.Errorf("missing %s", text)
						}
					}
				}
				if tc.name == "steer" && !strings.Contains(string(body), "change course") {
					t.Error("lost steering")
				}
				if tc.name == "shadow" && strings.Contains(string(body), "fast-path") {
					t.Error("shadow influenced vision")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": tc.vision[idx]}}}})
			}))
			defer srv.Close()
			d := testDesktop(t, filepath.Join(t.TempDir(), "selector.db"))
			_, err := d.db.Exec(`INSERT INTO cu_operations(id,run_id,strategy,scope,target,status,step,epoch,created,updated) VALUES('op','r','hybrid_v2','app','app','running',0,0,unixepoch(),unixepoch())`)
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			o := &operation{
				id: "op", ctx: ctx, cancel: cancel,
				scope:    &cu.TaskScope{Goal: "Search for Manifold and open the first result", Bundle: "com.apple.Safari"},
				grant:    cu.Grant{SessionID: "chat", ExpiresAt: time.Now().Add(time.Minute)},
				decision: make(chan bool, 1), steer: make(chan string, 1),
				route: routing{model: provider.OpenAICompat{BaseURL: srv.URL + "/v1", DefaultModel: "vision"}, shadow: tc.name == "shadow"},
			}
			if tc.name == "calculator" {
				o.scope = &cu.TaskScope{Goal: "Calculate 2 + 6", Bundle: "com.apple.calculator"}
			}
			if tc.name == "steer" {
				o.steer <- "change course"
			}
			d.current = o
			approvals := 0
			d.review = func() { approvals++; require.NoError(t, d.Decide("chat", d.view.Approval, tc.name == "approve")) }
			calls := 0
			o.route.selector = scriptedSelector(func(ctx context.Context, in selectorInput) (selectorResult, error) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.LessOrEqual(t, time.Until(deadline), selectorTimeout)
				require.Less(t, calls, len(tc.picks))
				intent := tc.picks[calls]
				calls++
				switch intent {
				case "error":
					return selectorResult{}, fmt.Errorf("offline")
				case "timeout":
					return selectorResult{}, context.DeadlineExceeded
				}
				pick := selectorResult{Intent: intent, TargetToken: in.candidates[0].token, TargetConf: .95, IntentConf: .99}
				if tc.name == "approve" || tc.name == "deny" {
					pick.IrreversibleProb = .5
				}
				return pick, nil
			})
			ds := &fakeDesktopDriver{}
			for i := range tc.shots {
				rev := uint64(i + 1)
				if tc.name == "unchanged" {
					rev = 1
				}
				token := fmt.Sprintf("s%d:1", i)
				if tc.name == "loop" {
					token = "same"
				}
				title := "Next"
				if tc.name == "calculator" {
					title = []string{"2", "+", "6", "=", "8", "8"}[i]
				}
				ds.snaps = append(ds.snaps, cu.WindowSnapshot{Truncated: tc.name == "truncated", UITreeRevision: rev, Elements: []cu.Element{{Token: token, Role: "AXButton", Title: title}}, PNG: []byte{1}})
			}
			if tc.name == "recovered" {
				ds.snaps[0].Degraded = true
			}
			if tc.name == "degraded" {
				for i := range ds.snaps {
					ds.snaps[i].Degraded = true
				}
			}
			if tc.name == "blind" {
				ds.snaps[1].PNG = nil
				ds.snaps[1].PictureProblem = cu.PictureFailed
			}
			if tc.name == "refused" {
				ds.receiptFn = func(a cu.ActionRequest) (cu.ActionReceipt, error) {
					return cu.ActionReceipt{Tool: a.Action, Dispatched: a.Action != "click", Code: "refused"}, nil
				}
			}
			status, summary, verified := d.runDriverLoop(o, ds, func(uint64) error { return nil }, 1)
			require.Equal(t, tc.shots, ds.screenshots)
			if tc.name == "recovered" {
				require.Equal(t, "s1:1", ds.dispatched[0].ElementToken)
			}
			require.Equal(t, len(tc.picks), calls)
			require.Equal(t, calls, o.selectorCalls)
			if tc.name == "calculator" {
				require.Equal(t, 4, o.selectorClicks)
				require.Equal(t, "done", o.selectorFallback)
			}
			if tc.name == "offline" {
				require.Equal(t, "error", o.selectorFallback)
			}
			require.EqualValues(t, len(tc.vision), turns.Load())
			require.Equal(t, tc.steps, o.step)
			if tc.name == "blind" {
				require.Equal(t, "blocked", status)
				require.False(t, verified)
				return
			}
			if tc.name == "deny" {
				require.Equal(t, "denied", status)
				require.Empty(t, ds.dispatched)
				require.Equal(t, 1, approvals)
				return
			}
			require.Equal(t, tc.name != "dry", verified, "%s %s", status, summary)
			if tc.name == "approve" {
				require.Equal(t, 1, approvals)
				require.Len(t, o.dispatched, 1)
			}
			if tc.name == "dry" {
				require.Empty(t, ds.dispatched)
			}
			if tc.name == "shadow" {
				require.Zero(t, o.selectorClicks, "a comparison acts on nothing")
				require.Equal(t, 2, o.compare.answers)
				require.Equal(t, 1, o.compare.agreed, "both said done, but only one wanted a click")
			}
			if tc.name == "calculator" {
				require.Equal(t, "s0:1", ds.dispatched[0].ElementToken)
				require.Equal(t, "s1:1", ds.dispatched[1].ElementToken)
				var count int
				require.NoError(t, d.db.QueryRow("SELECT count(*) FROM cu_effects WHERE state='dispatched'").Scan(&count))
				require.Equal(t, 4, count)
			}
		})
	}
}
