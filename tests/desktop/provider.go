package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"

	"manifold/internal/desktoptest"
)

// step is one scripted answer. A zero Status means 200.
type step struct {
	Text   string
	Status int
}

// provider is an OpenAI-compatible endpoint that answers from a script. It
// runs in the test process, so the app under test gains no code for it.
type provider struct {
	*httptest.Server

	mu       sync.Mutex
	steps    []step
	requests int
}

// scriptedReply answers once the script has run out.
const scriptedReply = "Scripted reply"

func newProvider(steps ...step) *provider {
	p := &provider{steps: steps}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"object": "list", "data": []any{
			map[string]any{"id": desktoptest.Model, "object": "model"},
		}})
	})
	mux.HandleFunc("POST /v1/chat/completions", p.complete)
	p.Server = httptest.NewServer(mux)
	return p
}

func (p *provider) endpoint() string { return p.URL + "/v1" }

func (p *provider) served() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
}

func (p *provider) next() step {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests++
	if len(p.steps) == 0 {
		return step{Text: scriptedReply}
	}
	next := p.steps[0]
	p.steps = p.steps[1:]
	return next
}

func (p *provider) complete(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Stream bool `json:"stream"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	answer := p.next()
	if answer.Status >= http.StatusBadRequest {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.Status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "scripted failure", "type": "scripted"}})
		return
	}
	message := map[string]any{"role": "assistant", "content": answer.Text}
	usage := map[string]any{"prompt_tokens": 8, "completion_tokens": 2, "total_tokens": 10}
	if !request.Stream {
		writeJSON(w, completion("chat.completion", usage, map[string]any{"index": 0, "message": message, "finish_reason": "stop"}))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, chunk := range []map[string]any{
		completion("chat.completion.chunk", nil, map[string]any{"index": 0, "delta": message}),
		completion("chat.completion.chunk", nil, map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}),
		completion("chat.completion.chunk", usage),
	} {
		data, err := json.Marshal(chunk)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
}

func completion(object string, usage map[string]any, choices ...map[string]any) map[string]any {
	if choices == nil {
		choices = []map[string]any{}
	}
	body := map[string]any{"id": "scripted", "object": object, "created": 0, "model": desktoptest.Model, "choices": choices}
	if usage != nil {
		body["usage"] = usage
	}
	return body
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
