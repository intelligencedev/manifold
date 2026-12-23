package runindex

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"manifold/internal/durable"
)

// Trace is the shape of a run: who worked, when, and who handed work to whom.
// Lane zero is the lead. Times are seconds since the run started.
type Trace struct {
	Lanes  []string `json:"lanes"`
	Spans  []Span   `json:"spans"`
	Length float64  `json:"length"`
}

// Span is one stretch of work by one agent.
type Span struct {
	Lane  int     `json:"lane"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	// Wait marks a lead that is idle while its helpers work.
	Wait bool `json:"wait,omitempty"`
	// From and To are the lanes this work came from and reported back to.
	From  *int   `json:"from,omitempty"`
	To    *int   `json:"to,omitempty"`
	Model string `json:"model,omitempty"`
	// Asked is what the agent was asked to do.
	Asked  string `json:"asked,omitempty"`
	Error  string `json:"error,omitempty"`
	Steps  []Step `json:"steps,omitempty"`
	callID string
	parent string
}

// Step is one tool call.
type Step struct {
	Tool    string  `json:"tool"`
	Title   string  `json:"title,omitempty"`
	Args    string  `json:"args,omitempty"`
	At      float64 `json:"at"`
	Seconds float64 `json:"seconds"`
	Failed  bool    `json:"failed,omitempty"`
	id      string
	open    bool
}

// traceEvents are the only events that change the shape of a run.
var traceEvents = []string{
	"chat.agent_start", "chat.agent_final", "chat.agent_error",
	"chat.agent_tool_start", "chat.agent_tool_result",
	"chat.tool_start", "chat.tool_result", "chat.input_request", "chat.input_request_cancelled",
	"warpp.node_started", "warpp.node_completed", "warpp.node_failed",
}

const maxStepText = 400

type tracer struct {
	start time.Time
	lead  string
	calls []*Span
	steps []Step
}

// BuildTrace reads the shape of a run from its events. A run that has not
// ended is drawn up to end.
func BuildTrace(events []durable.Event, lead string, start, end time.Time) Trace {
	t := tracer{start: start, lead: lead}
	for _, event := range events {
		t.observe(event)
	}
	length := max(end.Sub(start).Seconds(), 0)
	if t.lead == "" {
		t.lead = "orchestrator"
	}
	trace := Trace{Lanes: []string{t.lead}, Spans: []Span{}, Length: length}
	t.closeOpen(length)
	helpers := t.place(&trace)
	trace.Spans = append(t.leadSpans(helpers, length), helpers...)
	return trace
}

func (t *tracer) observe(event durable.Event) {
	at := max(event.OccurredAt.Sub(t.start).Seconds(), 0)
	name, kind, _ := strings.Cut(event.Name, ".")
	payload := event.Payload
	if inner, ok := payload["event"].(map[string]any); ok {
		payload = inner
	}
	if name == "warpp" {
		t.observeNode(kind, payload, at)
		return
	}
	call := t.call(text(payload, "call_id"))
	switch kind {
	case "agent_start":
		if text(payload, "parent_call_id") == "" {
			// The agent the person talks to directly is the lead.
			if agent := text(payload, "agent"); agent != "" {
				t.lead = agent
			}
			return
		}
		if call != nil {
			return
		}
		t.calls = append(t.calls, &Span{Start: at, End: -1, Model: text(payload, "model"), Asked: firstLine(text(payload, "content"), maxStepText), callID: text(payload, "call_id"), parent: text(payload, "parent_call_id"), Steps: []Step{{Tool: text(payload, "agent")}}})
	case "agent_final", "agent_error":
		if call != nil {
			call.End = max(at, call.Start)
			call.Error = firstLine(text(payload, "error"), maxStepText)
		}
	case "agent_tool_start", "tool_start":
		steps := t.stepsOf(call)
		*steps = append(*steps, Step{Tool: first(text(payload, "tool_name"), text(payload, "title")), Title: first(text(payload, "tool_title"), text(payload, "title")), Args: clip(text(payload, "args"), maxStepText), At: at, id: text(payload, "tool_id"), open: true})
	case "agent_tool_result", "tool_result":
		finishStep(*t.stepsOf(call), text(payload, "tool_id"), at, text(payload, "error") != "" || resultFailed(text(payload, "data")))
	}
}

func (t *tracer) observeNode(kind string, payload map[string]any, at float64) {
	path := text(payload, "node_path")
	switch kind {
	case "node_started":
		t.steps = append(t.steps, Step{Tool: "flow_step", Title: path, At: at, id: path, open: true})
	case "node_completed", "node_failed":
		finishStep(t.steps, path, at, kind == "node_failed")
	}
}

func (t *tracer) call(id string) *Span {
	if id == "" {
		return nil
	}
	for _, call := range t.calls {
		if call.callID == id {
			return call
		}
	}
	return nil
}

func (t *tracer) stepsOf(call *Span) *[]Step {
	if call != nil {
		return &call.Steps
	}
	return &t.steps
}

func finishStep(steps []Step, id string, at float64, failed bool) {
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].open && (id == "" || steps[i].id == id) {
			steps[i].open, steps[i].Seconds, steps[i].Failed = false, max(at-steps[i].At, 0), failed
			return
		}
	}
}

func (t *tracer) closeOpen(length float64) {
	for _, call := range t.calls {
		if call.End < 0 {
			call.End = max(length, call.Start)
		}
	}
}

// place gives each helper a lane. An agent called twice keeps its lane unless
// both calls overlap.
func (t *tracer) place(trace *Trace) []Span {
	slices.SortStableFunc(t.calls, func(a, b *Span) int { return compare(a.Start, b.Start) })
	busyUntil := []float64{0}
	for _, call := range t.calls {
		// The first step only carried the agent's name to this point.
		name := first(call.Steps[0].Tool, "agent")
		call.Steps = call.Steps[1:]
		lane := -1
		for i := 1; i < len(trace.Lanes); i++ {
			if trace.Lanes[i] == name && busyUntil[i] <= call.Start {
				lane = i
				break
			}
		}
		if lane < 0 {
			trace.Lanes = append(trace.Lanes, name)
			busyUntil = append(busyUntil, 0)
			lane = len(trace.Lanes) - 1
		}
		call.Lane, busyUntil[lane] = lane, call.End
	}
	helpers := make([]Span, 0, len(t.calls))
	for _, call := range t.calls {
		from := 0
		if parent := t.call(call.parent); parent != nil {
			from = parent.Lane
		}
		call.From = &from
		if call.End < trace.Length {
			call.To = &from
		}
		helpers = append(helpers, *call)
	}
	return helpers
}

// leadSpans fills the time around the helpers with the lead's own work.
func (t *tracer) leadSpans(helpers []Span, length float64) []Span {
	spans := []Span{}
	cursor := 0.0
	add := func(until float64, wait bool) {
		if until > cursor || (len(spans) == 0 && !wait) {
			spans = append(spans, Span{Start: cursor, End: until, Wait: wait})
			cursor = until
		}
	}
	for _, helper := range helpers {
		if *helper.From != 0 || helper.End <= cursor {
			continue
		}
		add(max(helper.Start, cursor), false)
		add(helper.End, true)
	}
	add(length, false)
	// A step belongs to the stretch of work it started in, or to the one
	// before the wait it fell into.
	for _, step := range t.steps {
		for i := len(spans) - 1; i >= 0; i-- {
			if !spans[i].Wait && spans[i].Start <= step.At || i == 0 {
				spans[i].Steps = append(spans[i].Steps, step)
				break
			}
		}
	}
	return spans
}

// Outline drops everything but the shape, for lists.
func (t Trace) Outline() Trace {
	spans := make([]Span, len(t.Spans))
	for i, span := range t.Spans {
		spans[i] = Span{Lane: span.Lane, Start: span.Start, End: span.End, Wait: span.Wait, From: span.From, To: span.To}
	}
	t.Spans = spans
	return t
}

func resultFailed(data string) bool {
	var result struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	return strings.HasPrefix(strings.TrimSpace(data), "{") && json.Unmarshal([]byte(data), &result) == nil && (result.Error != "" || result.OK != nil && !*result.OK)
}

func compare(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func text(payload map[string]any, key string) string {
	value, _ := payload[key].(string)
	return strings.TrimSpace(value)
}

func first(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func clip(value string, most int) string {
	runes := []rune(value)
	if len(runes) <= most {
		return value
	}
	return strings.TrimSpace(string(runes[:most-1])) + "…"
}

// firstLine returns the first line that says something, without the marks
// that only matter to a Markdown renderer.
func firstLine(value string, most int) string {
	for line := range strings.Lines(value) {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>-*` "))
		line = strings.NewReplacer("**", "", "`", "").Replace(line)
		if line != "" {
			return clip(line, most)
		}
	}
	return ""
}
