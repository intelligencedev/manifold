package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	cu "manifold/internal/computeruse"

	"github.com/stretchr/testify/require"
)

func TestRunnerDoesNotBelieveDoneWithoutAnAction(t *testing.T) {
	done := actionJSON(`{"action":"done","summary":"Opened the page"}`)
	click := actionJSON(`{"action":"click","element_token":"s1:1"}`)
	refuse := func(a cu.ActionRequest) (cu.ActionReceipt, error) {
		return cu.ActionReceipt{Tool: a.Action, Code: "background_unavailable"}, nil
	}
	for name, tc := range map[string]struct {
		replies []string
		receipt func(cu.ActionRequest) (cu.ActionReceipt, error)
		status  string
		plans   int
		sent    int
	}{
		"claims twice":        {replies: []string{done, done}, status: unconfirmed, plans: 2},
		"acts when asked":     {replies: []string{done, click, done}, status: "verified", plans: 3, sent: 1},
		"only refused clicks": {replies: []string{click, done, done}, receipt: refuse, status: unconfirmed, plans: 3},
		"acts first":          {replies: []string{click, done}, status: "verified", plans: 2, sent: 1},
	} {
		t.Run(name, func(t *testing.T) {
			d, o := newTestRunnerOp(t, scriptModelServer(t, tc.replies).URL, true)
			ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{PNG: []byte{1}}}, receiptFn: tc.receipt}
			status, summary, verified := d.runDriverLoop(o, ds, allow, 1)
			require.Equal(t, tc.status, status)
			require.Equal(t, tc.status == "verified", verified)
			require.Equal(t, tc.plans, o.plans)
			require.Equal(t, tc.sent, o.sent)
			if !verified {
				require.Contains(t, summary, "No action was sent")
			}
		})
	}
}

func TestRunnerFindsAnotherWindow(t *testing.T) {
	size := cu.Rect{W: 300, H: 200}
	gone := errors.New("window closed")
	for name, tc := range map[string]struct {
		windows []cu.WindowInfo
		window  uint64
		status  string
	}{
		"skips one without a size": {windows: []cu.WindowInfo{{ID: 11}, {ID: 12, Visible: true, Bounds: size}}, window: 12, status: "verified"},
		"old one still listed":     {windows: []cu.WindowInfo{{ID: 10, Bounds: size}, {ID: 12, Visible: true, Bounds: size}}, window: 12, status: "verified"},
		"none left":                {window: 10, status: "observation failed"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := scriptModelServer(t, []string{actionJSON(`{"action":"press_key","key":"return"}`), actionJSON(`{"action":"done"}`)})
			d, o := newTestRunnerOp(t, srv.URL, true)
			ds := &fakeDesktopDriver{
				snaps:   []cu.WindowSnapshot{{PNG: []byte{1}}},
				windows: func() []cu.WindowInfo { return tc.windows },
				readable: func(target cu.Target) error {
					if target.Window != 12 {
						return gone
					}
					return nil
				},
			}
			status, summary, _ := d.runDriverLoop(o, ds, allow, 1)
			require.Equal(t, tc.status, status)
			require.Equal(t, tc.window, o.target.Window)
			if tc.status != "verified" {
				require.Equal(t, gone.Error(), summary)
			}
		})
	}
	t.Run("stops for the user", func(t *testing.T) {
		d, o := newTestRunnerOp(t, "http://127.0.0.1", true)
		ds := &fakeDesktopDriver{readable: func(cu.Target) error { return gone }}
		looks := 0
		status, _, _ := d.runDriverLoop(o, ds, func(uint64) error {
			if looks++; looks > 1 {
				return cu.ErrTakeover
			}
			return nil
		}, 1)
		require.Equal(t, "paused • user input detected", status)
	})
}

func TestReel(t *testing.T) {
	t.Parallel()
	shot := func(b byte, w int) cu.WindowSnapshot {
		return cu.WindowSnapshot{PNG: []byte{b}, ScreenshotWidth: w, ScreenshotHeight: 5}
	}
	var r reel
	m, note := r.media(cu.ViewVideo)
	require.Empty(t, note)
	require.Empty(t, m.Frames)
	r.add(cu.WindowSnapshot{})
	for _, b := range []byte{1, 2, 2, 3, 4, 5} {
		r.add(shot(b, 9))
	}
	m, note = r.media(cu.ViewVideo)
	require.Equal(t, [][]byte{{2}, {3}, {4}, {5}}, m.Frames, "the latest screens, without repeats")
	require.Contains(t, note, "recording")
	m, _ = r.media(cu.ViewScreenshot)
	require.Equal(t, [][]byte{{5}}, m.Images)
	require.Empty(t, m.Frames)
	m, note = r.media("")
	require.Empty(t, m.Images)
	require.Empty(t, note)
	r.add(shot(6, 10))
	m, _ = r.media(cu.ViewVideo)
	require.Equal(t, [][]byte{{6}}, m.Frames, "a recording has one size")
}

func TestComparison(t *testing.T) {
	t.Parallel()
	snap := cu.WindowSnapshot{
		Bounds: cu.Rect{W: 100, H: 100}, ScreenshotWidth: 100, ScreenshotHeight: 100,
		Elements: []cu.Element{{Token: "a", Role: "AXButton", Title: "Go", Frame: cu.Rect{X: 10, Y: 10, W: 20, H: 20}}},
	}
	var c comparison
	for _, tc := range []struct {
		pick          selectorResult
		act           modelAction
		agree, counts bool
	}{
		{selectorResult{TargetToken: "a"}, modelAction{Action: "click", ElementToken: "a"}, true, true},
		{selectorResult{TargetToken: "a"}, modelAction{Action: "click", X: 15, Y: 15}, true, true},
		{selectorResult{TargetToken: "a"}, modelAction{Action: "click", X: 80, Y: 80}, false, true},
		{selectorResult{TargetToken: "a"}, modelAction{Action: "done"}, false, true},
		{selectorResult{FallbackReason: "done"}, modelAction{Action: "done"}, true, true},
		{selectorResult{FallbackReason: "escalate_vision"}, modelAction{Action: "type_text"}, true, true},
		{selectorResult{FallbackReason: "escalate_vision"}, modelAction{Action: "click", ElementToken: "a"}, false, true},
		{selectorResult{FallbackReason: "timeout"}, modelAction{Action: "click", ElementToken: "a"}, false, false},
	} {
		before := c.answers
		require.Equal(t, tc.agree, c.judge(tc.pick, tc.act, snap), "%+v %+v", tc.pick, tc.act)
		require.Equal(t, tc.counts, c.answers > before)
	}
	require.Equal(t, 7, c.answers)
	require.Equal(t, 4, c.agreed)
	require.Zero(t, average(5, 0))
}

// decisionServer answers like a System One endpoint and keeps what it was sent.
func decisionServer(t *testing.T, completed func(n int) float64) (string, *[]map[string]any) {
	t.Helper()
	var sent []map[string]any
	checks := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		sent = append(sent, body)
		answers := map[string]any{
			"intent":       map[string]any{"type": "choice", "choice": "click_element", "confidence": 1, "probabilities": map[string]any{"click_element": 1}},
			"target":       map[string]any{"type": "choice", "choice": "s1:1", "confidence": 1, "probabilities": map[string]any{"s1:1": 1}},
			"irreversible": map[string]any{"type": "noul", "noul": 0},
		}
		if _, ok := body["questions"].(map[string]any)["completed"]; ok {
			checks++
			answers = map[string]any{"completed": map[string]any{"type": "noul", "noul": completed(checks)}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "m", "answers": answers})
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &sent
}

func TestRunnerShowsTheAppToTheDecisionModel(t *testing.T) {
	t.Cleanup(cu.ResetRuntimeFlags)
	done := actionJSON(`{"action":"done","summary":"ok"}`)
	for _, view := range []string{"", cu.ViewScreenshot, cu.ViewVideo} {
		t.Run("view "+view, func(t *testing.T) {
			cu.ApplyRuntimeFlags(cu.Settings{DecisionsFirst: true, DecisionsView: view})
			endpoint, sent := decisionServer(t, func(int) float64 { return .9 })
			d, o := newTestRunnerOp(t, scriptModelServer(t, []string{done}).URL, true)
			sel, shadow, _, got := desktopSelector(Routes{Selector: endpoint, SelectorProtocol: "systemone", SelectorModel: "m"}, o.id, time.Now().Add(time.Minute))
			require.Equal(t, view, got)
			o.route.selector, o.route.shadow, o.route.view = sel, shadow, got
			button := []cu.Element{{Token: "s1:1", Role: "AXButton", Title: "Go"}}
			ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{UITreeRevision: 1, PNG: []byte{1}, Elements: button}, {UITreeRevision: 2, PNG: []byte{2}, Elements: button}}}
			status, _, _ := d.runDriverLoop(o, ds, allow, 1)
			require.Equal(t, "verified", status)
			require.Equal(t, 1, o.selectorClicks)
			first := (*sent)[0]
			require.Equal(t, view == cu.ViewScreenshot, first["images"] != nil)
			require.Equal(t, view == cu.ViewVideo, first["videos"] != nil)
			require.Equal(t, view != "", ds.screenshots[0], "text alone needs no picture")
			last := (*sent)[len(*sent)-1]["questions"].(map[string]any)
			require.Equal(t, view != "", last["completed"] != nil)
		})
	}
	_, _, _, view := desktopSelector(Routes{Selector: "https://api.openai.com/v1/decisions", SelectorProtocol: "openai", SelectorModel: "m"}, "s", time.Now().Add(time.Minute))
	require.Empty(t, view, "this service takes no recordings")
}

type checkingSelector struct {
	scriptedSelector
	p     []float64
	calls int
}

func (c *checkingSelector) Completed(context.Context, string, []byte) (float64, error) {
	c.calls++
	if c.calls > len(c.p) {
		return 0, errors.New("offline")
	}
	return c.p[c.calls-1], nil
}

func TestRunnerLooksAgainWhenTheDecisionModelDoubtsIt(t *testing.T) {
	click, done := actionJSON(`{"action":"click","x":5,"y":5}`), actionJSON(`{"action":"done"}`)
	for name, tc := range map[string]struct {
		p            []float64
		view         string
		plans, calls int
	}{
		"doubt":   {p: []float64{.1}, view: cu.ViewScreenshot, plans: 3, calls: 1},
		"agrees":  {p: []float64{.9}, view: cu.ViewVideo, plans: 2, calls: 1},
		"offline": {view: cu.ViewScreenshot, plans: 2, calls: 1},
		"off":     {p: []float64{.1}, plans: 2},
	} {
		t.Run(name, func(t *testing.T) {
			d, o := newTestRunnerOp(t, scriptModelServer(t, []string{click, done, done}).URL, true)
			sel := &checkingSelector{p: tc.p, scriptedSelector: func(context.Context, selectorInput) (selectorResult, error) {
				return selectorResult{Intent: "escalate_vision"}, nil
			}}
			o.route.selector, o.route.view = sel, tc.view
			ds := &fakeDesktopDriver{snaps: []cu.WindowSnapshot{{PNG: []byte{1}, Elements: []cu.Element{{Token: "s1:1", Role: "AXButton", Title: "Go"}}}}}
			status, _, _ := d.runDriverLoop(o, ds, allow, 1)
			require.Equal(t, "verified", status)
			require.Equal(t, tc.plans, o.plans)
			require.Equal(t, tc.calls, sel.calls)
		})
	}
}

func TestFinishRecordsTheComparison(t *testing.T) {
	d, o := newTestRunnerOp(t, "http://127.0.0.1", true)
	o.sent, o.plans, o.selectorCalls = 2, 3, 4
	o.compare = comparison{view: cu.ViewVideo, answers: 3, agreed: 2, selectorMs: 400, plannerMs: 9000}
	require.NoError(t, d.finish(o, "verified"))
	var view string
	var got [7]int64
	require.NoError(t, d.db.QueryRow(`SELECT selector_view,actions,selector_calls,selector_answers,selector_agreed,selector_ms,vision_calls,vision_ms FROM cu_operations WHERE id=?`, o.id).
		Scan(&view, &got[0], &got[1], &got[2], &got[3], &got[4], &got[5], &got[6]))
	require.Equal(t, cu.ViewVideo, view)
	require.Equal(t, [7]int64{2, 4, 3, 2, 400, 3, 9000}, got)
	var v Status
	o.showSelector(&v)
	require.EqualValues(t, 100, v.SelectorMs)
	require.EqualValues(t, 3000, v.PlannerMs)
}

func TestCompactVideoFrameDownscalesRealPNG(t *testing.T) {
	t.Parallel()
	img := image.NewRGBA(image.Rect(0, 0, 1440, 900))
	for y := range 900 {
		for x := range 1440 {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	var raw bytes.Buffer
	require.NoError(t, png.Encode(&raw, img))

	var r reel
	r.add(cu.WindowSnapshot{PNG: raw.Bytes(), ScreenshotWidth: 1440, ScreenshotHeight: 900})
	// Identical PNG should not duplicate a frame in the reel.
	r.add(cu.WindowSnapshot{PNG: raw.Bytes(), ScreenshotWidth: 1440, ScreenshotHeight: 900})

	vid, _ := r.media(cu.ViewVideo)
	require.Len(t, vid.Frames, 1)
	require.Equal(t, "image/jpeg", http.DetectContentType(vid.Frames[0]))
	cfg, _, err := image.DecodeConfig(bytes.NewReader(vid.Frames[0]))
	require.NoError(t, err)
	require.Equal(t, maxVideoFrameDim, cfg.Width)
	require.Equal(t, 480, cfg.Height)
	require.NotEmpty(t, vid.Frames[0])

	shot, _ := r.media(cu.ViewScreenshot)
	require.Len(t, shot.Images, 1)
	shotCfg, _, err := image.DecodeConfig(bytes.NewReader(shot.Images[0]))
	require.NoError(t, err)
	require.Equal(t, 1280, shotCfg.Width)
}

func TestSelectorGuardRequiresTwoTimeoutsToTrip(t *testing.T) {
	t.Parallel()
	_, o := newTestRunnerOp(t, "http://127.0.0.1", true)
	o.route.view = cu.ViewVideo
	var sawDeadline time.Duration
	o.route.selector = scriptedSelector(func(ctx context.Context, _ selectorInput) (selectorResult, error) {
		if dl, ok := ctx.Deadline(); ok {
			sawDeadline = time.Until(dl)
		}
		return selectorResult{}, context.DeadlineExceeded
	})
	snap := cu.WindowSnapshot{
		UITreeRevision: 1,
		Elements:       []cu.Element{{Token: "s1:1", Role: "AXButton", Title: "Go"}},
	}

	var g selectorGuard
	pick1, act1 := g.pick(o, snap, "", 0)
	require.Empty(t, act1.Action)
	require.Equal(t, "timeout", pick1.FallbackReason)
	require.Empty(t, g.tripReason, "first timeout should cool down instead of permanently tripping")
	require.Equal(t, 2, g.cooldown)
	require.Greater(t, sawDeadline, selectorTimeout, "video mode should use extended media timeout")

	// Second consecutive timeout trips the guard.
	pick2, _ := g.pick(o, snap, "", 0)
	require.Equal(t, "timeout", pick2.FallbackReason)
	require.Equal(t, "timeout", g.tripReason)
}
