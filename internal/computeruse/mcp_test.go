package computeruse

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestMCPHandshakeAllowlistAndOversizedFrame(t *testing.T) {
	t.Parallel()
	srvR, cliW := io.Pipe()
	cliR, srvW := io.Pipe()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer srvW.Close()
		r := bufio.NewReader(srvR)
		for {
			line, err := r.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				ID     *int64 `json:"id"`
				Method string `json:"method"`
				Params struct {
					Arguments map[string]any `json:"arguments"`
				} `json:"params"`
			}
			if err := json.Unmarshal(line, &req); err != nil {
				return
			}
			if req.ID == nil {
				continue
			}
			var res any
			switch req.Method {
			case "initialize":
				res = map[string]any{"protocolVersion": "2024-11-05", "serverInfo": map[string]string{"name": "fake"}}
			case "tools/list":
				res = map[string]any{"tools": []map[string]any{{"name": "get_window_state"}, {"name": "click"}}}
			case "tools/call":
				args := req.Params.Arguments
				limit, ok := args["max_image_dimension"]
				if args["include_screenshot"] == true {
					if !ok || limit != float64(0) {
						t.Error("native image request missing")
					}
				} else if ok {
					t.Error("image limit set on AX read")
				}
				res = map[string]any{"ok": true}
			}
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *req.ID, "result": res})
			_, _ = srvW.Write(append(b, '\n'))
		}
	}()

	cli := NewMCPClient(cliR, cliW, nil, MCPOptions{MaxFrameBytes: 4096})
	defer cli.Stop()

	if _, err := cli.Initialize(t.Context(), "manifold-candidate", "0.1.0"); err != nil {
		t.Fatal(err)
	}
	tools, err := cli.ListTools(t.Context())
	if err != nil || len(tools) != 2 {
		t.Fatalf("tools = %#v err=%v", tools, err)
	}
	// Read-only tool allowed.
	if _, err := cli.CallReadOnlyTool(t.Context(), "get_window_state", nil); err != nil {
		t.Fatalf("expected read-only tool allowed, got %v", err)
	}
	if _, err := cli.CallReadOnlyTool(t.Context(), "get_window_state", map[string]any{"include_screenshot": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.CallReadOnlyTool(t.Context(), "get_window_state", map[string]any{"max_image_dimension": 42}); !errors.Is(err, ErrMCPToolDenied) {
		t.Fatal("accepted external image size override")
	}
	// Mutating tool denied locally without hitting server.
	if _, err := cli.CallReadOnlyTool(t.Context(), "click", map[string]any{"x": 1}); !errors.Is(err, ErrMCPToolDenied) {
		t.Fatalf("expected click denied, got %v", err)
	}

	timings := cli.Stop()
	if timings.AcknowledgedAt.Before(timings.AdmissionClosedAt) || timings.AdmissionClosedAt.Before(timings.RequestedAt) {
		t.Fatalf("invalid cancellation timestamps: %#v", timings)
	}
	<-done
}

func TestMCPRejectsOversizedFrame(t *testing.T) {
	t.Parallel()
	cliR, srvW := io.Pipe()
	_, cliW := io.Pipe()
	cli := NewMCPClient(cliR, cliW, nil, MCPOptions{MaxFrameBytes: 64})
	defer cli.Stop()

	go func() {
		_, _ = io.WriteString(srvW, strings.Repeat("a", 200)+"\n")
		_ = srvW.Close()
	}()
	select {
	case <-cli.readerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("reader did not terminate on oversized frame")
	}
	if !cli.IsClosed() {
		t.Fatal("expected client closed after oversized frame")
	}
}

type blockingWriteCloser struct {
	block  chan struct{}
	closed chan struct{}
}

func (b *blockingWriteCloser) Write([]byte) (int, error) {
	select {
	case <-b.block:
		return 0, io.ErrClosedPipe
	case <-b.closed:
		return 0, io.ErrClosedPipe
	}
}

func (b *blockingWriteCloser) Close() error {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
	return nil
}

func TestMCPBlockedWriterFencedByWatchdog(t *testing.T) {
	t.Parallel()
	cliR, _ := io.Pipe()
	bw := &blockingWriteCloser{block: make(chan struct{}), closed: make(chan struct{})}
	killed := make(chan struct{})
	cli := NewMCPClient(cliR, bw, func() error {
		close(killed)
		return nil
	}, MCPOptions{
		WriteTimeout: 80 * time.Millisecond,
		FenceTimeout: 150 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	_, err := cli.CallReadOnlyTool(ctx, "get_window_state", nil)
	if !errors.Is(err, ErrMCPWriteTimeout) {
		t.Fatalf("expected ErrMCPWriteTimeout, got %v", err)
	}
	select {
	case <-killed:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("watchdog did not terminate helper")
	}
	if !cli.IsClosed() {
		t.Fatal("client must be fenced after write timeout")
	}
	// Subsequent calls rejected immediately.
	if _, err := cli.CallReadOnlyTool(t.Context(), "get_window_state", nil); !errors.Is(err, ErrMCPClosed) {
		t.Fatalf("expected ErrMCPClosed after fence, got %v", err)
	}
}

func TestMCPReportsACallThatWasSentButNotAnswered(t *testing.T) {
	t.Parallel()
	srvR, cliW := io.Pipe()
	cliR, srvW := io.Pipe()
	defer srvW.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_, _ = bufio.NewReader(srvR).ReadBytes('\n')
		cancel()
	}()
	cli := NewMCPClient(cliR, cliW, nil, MCPOptions{MaxFrameBytes: 4096})
	defer cli.Stop()
	_, err := cli.CallTool(ctx, "click", nil)
	if !errors.Is(err, ErrMCPUnanswered) || !errors.Is(err, context.Canceled) {
		t.Fatalf("sent call = %v", err)
	}
	// This one never left.
	if _, err = cli.CallTool(ctx, "click", nil); errors.Is(err, ErrMCPUnanswered) {
		t.Fatalf("unsent call = %v", err)
	}
}
