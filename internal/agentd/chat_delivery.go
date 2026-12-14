package agentd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	chatpkg "manifold/internal/agentd/chat"
	"net/http"
	"sync"

	"manifold/internal/agent"
)

// Each live response has a single writer, shared by the model, delegated
// traces and keepalives. Never flush a partial frame or reuse a failed stream.
type chatSSEWriter struct {
	mu     sync.Mutex
	w      io.Writer
	flush  func() error
	cancel context.CancelFunc
	failed bool
}

func newChatSSEWriter(w http.ResponseWriter) (*chatSSEWriter, error) {
	if _, ok := w.(http.Flusher); !ok {
		return nil, fmt.Errorf("streaming not supported")
	}
	return &chatSSEWriter{w: w, flush: http.NewResponseController(w).Flush}, nil
}

func (s *chatSSEWriter) Write(payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	frame := make([]byte, 0, len(data)+8)
	frame = append(frame, "data: "...)
	frame = append(frame, data...)
	s.send(append(frame, '\n', '\n'))
}
func (s *chatSSEWriter) send(frame []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed {
		return
	}
	n, err := s.w.Write(frame)
	if err != nil || n != len(frame) || s.flush() != nil {
		s.failed = true
		if s.cancel != nil {
			s.cancel()
		}
	}
}
func (s *chatSSEWriter) WriteText(text string) { s.send([]byte(text)) }

// Map delegated events once. The destination owns framing, ordering and
// persistence. Neither the engine nor the tracer needs a response mutex.
type agentStreamTracer struct {
	writer  chatpkg.StreamWriter
	onTrace func(agent.AgentTrace)
}

func (t agentStreamTracer) Trace(ev agent.AgentTrace) {
	if t.onTrace != nil {
		t.onTrace(ev)
	}
	if t.writer != nil {
		t.writer.Write(agentTracePayload(ev))
	}
}
func agentTracePayload(ev agent.AgentTrace) map[string]any {
	return map[string]any{
		"type": ev.Type, "agent": ev.Agent, "team": ev.Team, "model": ev.Model,
		"call_id": ev.CallID, "parent_call_id": ev.ParentCallID, "depth": ev.Depth,
		"role": ev.Role, "content": ev.Content, "title": ev.Title,
		"tool_name": ev.ToolName, "tool_title": ev.ToolTitle, "args": ev.Args,
		"data": ev.Data, "tool_id": ev.ToolID, "error": ev.Error, "thought_summary": ev.ThoughtSummary,
	}
}
