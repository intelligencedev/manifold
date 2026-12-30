package agentd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"manifold/internal/agent"
	"manifold/internal/durable"

	"github.com/stretchr/testify/require"
)

type closedStream struct {
	*httptest.ResponseRecorder
	writes, flushes  int
	short, failFlush bool
}

func (s *closedStream) Write(buf []byte) (int, error) {
	s.writes++
	if s.short {
		return len(buf) - 1, nil
	}
	if s.failFlush {
		return s.ResponseRecorder.Write(buf)
	}
	return 0, io.ErrClosedPipe
}
func (s *closedStream) FlushError() error {
	s.flushes++
	return errors.New("private transport failure")
}

func TestChatStreamStopsAtFirstDisconnect(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		short, flush bool
	}{
		{"write", false, false}, {"short", true, false}, {"flush", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			httpWriter := &closedStream{ResponseRecorder: httptest.NewRecorder(), short: tc.short, failFlush: tc.flush}
			stream, err := newChatSSEWriter(httpWriter)
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stream.cancel = cancel
			var wg sync.WaitGroup
			for range 10 {
				wg.Go(func() { stream.Write(map[string]string{"type": "delta"}) })
				wg.Go(func() { stream.WriteText(": keepalive\n\n") })
			}
			wg.Wait()
			require.ErrorIs(t, ctx.Err(), context.Canceled)
			require.Equal(t, 1, httpWriter.writes)
			if tc.flush {
				require.Equal(t, 1, httpWriter.flushes)
			} else {
				require.Zero(t, httpWriter.flushes)
			}
		})
	}
}

func TestChatStreamTraceFrame(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	writer, err := newChatSSEWriter(rec)
	require.NoError(t, err)
	writer.Write(map[string]any{"type": "unencodable", "data": make(chan int)})
	var got []agent.AgentTrace
	tracer := agentStreamTracer{writer: writer}
	tracer.onTrace = func(event agent.AgentTrace) { got = append(got, event) }
	event := agent.AgentTrace{Team: "ops", Agent: "lead", Type: "agent_delta", Depth: 1, CallID: "call", Content: "hello\nworld", ParentCallID: "parent"}
	tracer.Trace(event)
	require.Equal(t, []agent.AgentTrace{event}, got)
	frames := chatFrames(t, rec.Body.String())
	require.Len(t, frames, 1)
	require.Equal(t, event.Content, frames[0]["content"])
	require.Equal(t, "ops", frames[0]["team"])
	require.Equal(t, "parent", frames[0]["parent_call_id"])
	require.EqualValues(t, 1, frames[0]["depth"])
}

func TestChatStreamTraceMediaFrame(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	writer, err := newChatSSEWriter(rec)
	require.NoError(t, err)
	tracer := agentStreamTracer{writer: writer}
	tracer.Trace(agent.AgentTrace{
		Type:  "agent_image",
		Agent: "gpt-image",
		Media: &agent.GeneratedMediaTrace{
			Name:     "generated_image_1.png",
			MIME:     "image/png",
			DataURL:  "data:image/png;base64,cG5n",
			URL:      "/api/projects/p1/files?path=images%2Fgenerated_image_1.png",
			RelPath:  "images/generated_image_1.png",
			FilePath: "/tmp/p1/images/generated_image_1.png",
		},
	})
	frames := chatFrames(t, rec.Body.String())
	require.Len(t, frames, 1)
	require.Equal(t, "image", frames[0]["type"])
	require.Equal(t, "generated_image_1.png", frames[0]["name"])
	require.Equal(t, "images/generated_image_1.png", frames[0]["rel_path"])
	require.Equal(t, "/api/projects/p1/files?path=images%2Fgenerated_image_1.png", frames[0]["url"])
}

func TestSameAttemptKeepsOneFinalAndAllDeltas(t *testing.T) {
	t.Parallel()
	store := durable.NewMemoryStore()
	a, task := spawnDurableChatTestRun(t, store)
	ctx := t.Context()
	claimed, run, ok, err := store.ClaimNext(ctx, []string{task.Queue}, "worker", time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	writer := newDurableChatEventWriter(durable.WithTaskContext(ctx, durable.TaskContext{Task: claimed, Run: run, Store: store, Client: a.durableClient}), task.ID, "session")
	writer.Write(map[string]any{"type": "bad", "data": make(chan int)})
	for range 2 {
		writer.Write(map[string]string{"type": "delta", "data": "ha"})
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { writer.Write(buildChatStreamFinalPayload("haha", 41)) })
	}
	wg.Wait()
	events, _, _, err := store.ListTaskEvents(ctx, task.UserID, task.ID, 0)
	require.NoError(t, err)
	var kinds []string
	for _, event := range events {
		if payload, ok := durableChatEventPayload(event); ok {
			kinds = append(kinds, durableChatPayloadString(payload, "type"))
		}
	}
	require.Equal(t, []string{"delta", "delta", "final"}, kinds)
}

func TestChatStreamStopJoinsInFlightKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var frames bytes.Buffer
		release := make(chan struct{})
		stream := &chatSSEWriter{w: &frames, flush: func() error { <-release; return nil }}
		stop := startStreamKeepalive(t.Context(), stream, true)
		synctest.Wait()
		time.Sleep(15 * time.Second)
		synctest.Wait()
		stopped := make(chan struct{})
		go func() { stop(); close(stopped) }()
		synctest.Wait()
		select {
		case <-stopped:
			t.Error("handler returned while keepalive was still flushing")
		default:
		}
		close(release)
		<-stopped
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, ": keepalive\n\n", frames.String())
	})
}
