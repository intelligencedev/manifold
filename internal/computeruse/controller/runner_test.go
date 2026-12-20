package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	cu "manifold/internal/computeruse"
	"manifold/internal/computeruse/provider"
)

type fakeDesktopDriver struct {
	webHandler bool
	snaps      []cu.WindowSnapshot
	snapCalls  int
	dispatched []cu.ActionRequest
	receiptFn  func(cu.ActionRequest) (cu.ActionReceipt, error)
}

func (f *fakeDesktopDriver) WebHandler() bool { return f.webHandler }

func (f *fakeDesktopDriver) ListWindows(_ context.Context, pid int) ([]cu.WindowInfo, error) {
	return []cu.WindowInfo{{ID: 10, PID: pid, Title: "Safari"}}, nil
}

func (f *fakeDesktopDriver) Snapshot(_ context.Context, t cu.Target, opts cu.SnapshotOpts) (cu.WindowSnapshot, error) {
	idx := f.snapCalls
	if idx >= len(f.snaps) {
		idx = len(f.snaps) - 1
	}
	f.snapCalls++
	s := f.snaps[idx]
	s.Target = t
	return s, nil
}

func (f *fakeDesktopDriver) Zoom(_ context.Context, _ cu.Target, _, _, _, _ float64) ([]byte, string, error) {
	return []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, "image/png", nil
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
