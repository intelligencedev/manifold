package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/llm"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	"manifold/internal/tools/multitool"
)

type captureDelegator struct {
	req DelegateRequest
	ctx context.Context

	err error
	out string
}

func (d *captureDelegator) Run(ctx context.Context, req DelegateRequest, _ AgentTracer) (string, error) {
	d.ctx = ctx
	d.req = req
	return d.out, d.err
}

type captureTeamDelegator struct {
	req TeamDelegateRequest
	ctx context.Context

	err error
	out string
}

func (d *captureTeamDelegator) RunTeam(ctx context.Context, req TeamDelegateRequest, _ AgentTracer) (string, error) {
	d.ctx = ctx
	d.req = req
	return d.out, d.err
}

func TestRunDelegatedAgentCarriesSessionID(t *testing.T) {
	t.Parallel()

	spy := &captureDelegator{out: "delegated"}
	eng := &Engine{Delegator: spy, SessionID: "sess-delegate", ProjectID: "project-1", ObjectiveID: "objective-1", UserID: 7}
	args, err := json.Marshal(map[string]any{
		"agent_name": "writer",
		"prompt":     "draft this",
	})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	payload := eng.runDelegatedAgent(context.Background(), llm.ToolCall{
		ID:   "tool-1",
		Name: "agent_call",
		Args: args,
	})

	if spy.req.SessionID != "sess-delegate" {
		t.Fatalf("expected session id sess-delegate, got %q", spy.req.SessionID)
	}
	if spy.req.ProjectID != "project-1" {
		t.Fatalf("expected project id project-1, got %q", spy.req.ProjectID)
	}
	if spy.req.ObjectiveID != "objective-1" {
		t.Fatalf("expected objective id objective-1, got %q", spy.req.ObjectiveID)
	}
	if spy.req.UserID != 7 {
		t.Fatalf("expected user id 7, got %d", spy.req.UserID)
	}
	if spy.req.AgentName != "writer" {
		t.Fatalf("expected agent writer, got %q", spy.req.AgentName)
	}
	if string(payload) == "" {
		t.Fatal("expected payload from delegated run")
	}
}

func TestRunDelegatedAgentNormalizesCancellation(t *testing.T) {
	t.Parallel()

	spy := &captureDelegator{err: context.Canceled}
	eng := &Engine{Delegator: spy, SessionID: "sess-delegate", UserID: 7}
	args, err := json.Marshal(map[string]any{
		"agent_name": "writer",
		"prompt":     "draft this",
	})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	payload := eng.runDelegatedAgent(context.Background(), llm.ToolCall{
		ID:   "tool-1",
		Name: "agent_call",
		Args: args,
	})

	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if decoded["ok"] != false {
		t.Fatalf("expected failed payload, got %#v", decoded)
	}
	if decoded["error"] == "context canceled" {
		t.Fatalf("expected normalized cancellation, got %#v", decoded)
	}
	if decoded["error_code"] != "delegated_run_cancelled" || decoded["cancelled"] != true {
		t.Fatalf("expected cancellation metadata, got %#v", decoded)
	}
}

func TestRunDelegatedTeamNormalizesTimeout(t *testing.T) {
	t.Parallel()

	spy := &captureTeamDelegator{err: context.DeadlineExceeded}
	eng := &Engine{TeamDelegator: spy, SessionID: "sess-team", UserID: 7}
	args, err := json.Marshal(map[string]any{
		"team":   "alpha",
		"prompt": "coordinate this",
	})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	payload := eng.runDelegatedTeam(context.Background(), llm.ToolCall{
		ID:   "team-tool-1",
		Name: "delegate_to_team",
		Args: args,
	})

	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if decoded["ok"] != false {
		t.Fatalf("expected failed payload, got %#v", decoded)
	}
	if decoded["error_code"] != "delegated_run_timeout" || decoded["timed_out"] != true {
		t.Fatalf("expected timeout metadata, got %#v", decoded)
	}
}

func TestRunDelegatedTeamCarriesRunContext(t *testing.T) {
	t.Parallel()

	spy := &captureTeamDelegator{out: "team output"}
	eng := &Engine{TeamDelegator: spy, SessionID: "sess-team", ProjectID: "project-1", ObjectiveID: "objective-1", UserID: 7}
	args, err := json.Marshal(map[string]any{
		"team":   "alpha",
		"prompt": "coordinate this",
	})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	payload := eng.runDelegatedTeam(context.Background(), llm.ToolCall{
		ID:   "team-tool-1",
		Name: "delegate_to_team",
		Args: args,
	})

	if spy.req.SessionID != "sess-team" {
		t.Fatalf("expected session id sess-team, got %q", spy.req.SessionID)
	}
	if spy.req.ProjectID != "project-1" {
		t.Fatalf("expected project id project-1, got %q", spy.req.ProjectID)
	}
	if spy.req.ObjectiveID != "objective-1" {
		t.Fatalf("expected objective id objective-1, got %q", spy.req.ObjectiveID)
	}
	if spy.req.UserID != 7 {
		t.Fatalf("expected user id 7, got %d", spy.req.UserID)
	}
	if spy.req.TeamName != "alpha" {
		t.Fatalf("expected team alpha, got %q", spy.req.TeamName)
	}
	if spy.req.ParentCallID != "team-tool-1" {
		t.Fatalf("expected parent call id team-tool-1, got %q", spy.req.ParentCallID)
	}
	if string(payload) == "" {
		t.Fatal("expected payload from delegated team run")
	}
}

type tracingDelegator struct {
	req DelegateRequest
}

func (d *tracingDelegator) Run(ctx context.Context, req DelegateRequest, tracer AgentTracer) (string, error) {
	d.req = req
	if tracer != nil {
		tracer.Trace(AgentTrace{Type: "agent_start", Agent: req.AgentName, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth})
	}
	return "delegated", nil
}

type captureTracer struct {
	events []AgentTrace
}

func (t *captureTracer) Trace(ev AgentTrace) {
	t.events = append(t.events, ev)
}

func TestParallelToolAgentCallUsesDelegationTracer(t *testing.T) {
	t.Parallel()

	reg := tools.NewRegistry()
	reg.Register(multitool.NewParallel(reg))
	delegator := &tracingDelegator{}
	tracer := &captureTracer{}
	eng := &Engine{Tools: reg, Delegator: delegator, AgentTracer: tracer, SessionID: "sess-parallel", UserID: 42}

	raw := json.RawMessage(`{"tool_uses":[{"recipient_name":"functions.agent_call","tool_call_id":"child-agent-1","parameters":{"agent_name":"writer","prompt":"write a haiku"}}]}`)
	if _, err := eng.dispatchToolsAtStep(context.Background(), nil, []llm.ToolCall{{
		ID:   "parallel-1",
		Name: multitool.ToolName,
		Args: raw,
	}}, -1); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	if delegator.req.AgentName != "writer" {
		t.Fatalf("expected delegated agent writer, got %q", delegator.req.AgentName)
	}
	if delegator.req.ParentCallID != "child-agent-1" {
		t.Fatalf("expected child tool id as parent call id, got %q", delegator.req.ParentCallID)
	}
	if len(tracer.events) != 1 {
		t.Fatalf("expected one trace event, got %#v", tracer.events)
	}
	if tracer.events[0].ParentCallID != "child-agent-1" {
		t.Fatalf("expected traced parent call id child-agent-1, got %q", tracer.events[0].ParentCallID)
	}
}

type tracingTeamDelegator struct {
	req TeamDelegateRequest
}

func (d *tracingTeamDelegator) RunTeam(ctx context.Context, req TeamDelegateRequest, tracer AgentTracer) (string, error) {
	d.req = req
	if tracer != nil {
		tracer.Trace(AgentTrace{Type: "agent_start", Agent: "orchestrator", Team: req.TeamName, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth})
	}
	return "delegated team", nil
}

func TestParallelToolDelegateToTeamUsesDelegationTracer(t *testing.T) {
	t.Parallel()

	reg := tools.NewRegistry()
	reg.Register(multitool.NewParallel(reg))
	delegator := &tracingTeamDelegator{}
	tracer := &captureTracer{}
	eng := &Engine{Tools: reg, TeamDelegator: delegator, AgentTracer: tracer, SessionID: "sess-parallel", UserID: 42}

	raw := json.RawMessage(`{"tool_uses":[{"recipient_name":"functions.delegate_to_team","tool_call_id":"child-team-1","parameters":{"team":"alpha","prompt":"coordinate work"}}]}`)
	if _, err := eng.dispatchToolsAtStep(context.Background(), nil, []llm.ToolCall{{
		ID:   "parallel-1",
		Name: multitool.ToolName,
		Args: raw,
	}}, -1); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	if delegator.req.TeamName != "alpha" {
		t.Fatalf("expected delegated team alpha, got %q", delegator.req.TeamName)
	}
	if delegator.req.ParentCallID != "child-team-1" {
		t.Fatalf("expected child tool id as parent call id, got %q", delegator.req.ParentCallID)
	}
	if len(tracer.events) != 1 {
		t.Fatalf("expected one trace event, got %#v", tracer.events)
	}
	if tracer.events[0].Team != "alpha" {
		t.Fatalf("expected traced team alpha, got %q", tracer.events[0].Team)
	}
	if tracer.events[0].ParentCallID != "child-team-1" {
		t.Fatalf("expected traced parent call id child-team-1, got %q", tracer.events[0].ParentCallID)
	}
}

type panicDelegator struct{}

func (panicDelegator) Run(context.Context, DelegateRequest, AgentTracer) (string, error) {
	panic("delegator exploded")
}

type panicAgentTool struct{}

func (panicAgentTool) Name() string { return "boom" }
func (panicAgentTool) JSONSchema() map[string]any {
	return map[string]any{"description": "panics", "parameters": map[string]any{"type": "object"}}
}
func (panicAgentTool) Call(context.Context, json.RawMessage) (any, error) {
	panic("tool exploded")
}

func TestDispatchToolsTurnsPanicsIntoToolErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		call      llm.ToolCall
		wantPanic string
	}{
		{name: "registry tool", call: llm.ToolCall{ID: "c1", Name: "boom", Args: json.RawMessage(`{}`)}, wantPanic: "tool exploded"},
		{name: "delegation", call: llm.ToolCall{ID: "c1", Name: "ask_agent", Args: json.RawMessage(`{"to":"coder","prompt":"go"}`)}, wantPanic: "delegator exploded"},
		{name: "nested registry tool", call: llm.ToolCall{ID: "c1", Name: multitool.ToolName, Args: json.RawMessage(`{"tool_uses":[{"recipient_name":"functions.boom","parameters":{}}]}`)}, wantPanic: "tool exploded"},
		{name: "nested delegation", call: llm.ToolCall{ID: "c1", Name: multitool.ToolName, Args: json.RawMessage(`{"tool_uses":[{"recipient_name":"functions.ask_agent","parameters":{"to":"coder","prompt":"go"}}]}`)}, wantPanic: "delegator exploded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			registry := tools.NewRegistry()
			registry.Register(panicAgentTool{})
			registry.Register(multitool.NewParallel(registry))
			eng := &Engine{Tools: registry, Delegator: panicDelegator{}}

			msgs, err := eng.dispatchToolsAtStep(context.Background(), nil, []llm.ToolCall{tt.call}, -1)
			if err != nil {
				t.Fatalf("dispatch: %v", err)
			}
			if len(msgs) != 1 || msgs[0].Role != "tool" || msgs[0].ToolID != "c1" {
				t.Fatalf("expected one tool result for c1, got %#v", msgs)
			}
			if !strings.Contains(msgs[0].Content, "panicked") || !strings.Contains(msgs[0].Content, tt.wantPanic) {
				t.Fatalf("expected panic reported as tool error, got %q", msgs[0].Content)
			}
		})
	}
}

func TestDelegationRunsAsTheEngineUser(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		engineProject string
		checkedOut    string
		args          string
		wantProject   string
		wantErr       string
	}{
		{name: "memory's placeholder is not a project", engineProject: belief.DefaultProjectID, args: `{"to":"coder","prompt":"go"}`},
		{name: "the placeholder may be named", engineProject: belief.DefaultProjectID, args: `{"to":"coder","prompt":"go","project_id":"default"}`},
		{name: "the placeholder grants no other project", engineProject: belief.DefaultProjectID, args: `{"to":"coder","prompt":"go","project_id":"theirs"}`, wantErr: "does not match the current project"},
		{name: "a real project may share the placeholder's name", engineProject: belief.DefaultProjectID, checkedOut: belief.DefaultProjectID, args: `{"to":"coder","prompt":"go"}`, wantProject: belief.DefaultProjectID},
		{name: "model user_id is ignored", engineProject: "mine", args: `{"to":"coder","prompt":"go","user_id":7}`, wantProject: "mine"},
		{name: "current project may be named", engineProject: "mine", args: `{"to":"coder","prompt":"go","project_id":"mine"}`, wantProject: "mine"},
		{name: "another project is rejected", engineProject: "mine", args: `{"to":"coder","prompt":"go","project_id":"theirs","user_id":7}`, wantErr: "does not match the current project"},
		{name: "project may be chosen without a current one", args: `{"to":"coder","prompt":"go","project_id":"picked","user_id":7}`, wantProject: "picked"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spy := &captureDelegator{out: "ok"}
			eng := &Engine{Delegator: spy, UserID: 5, ProjectID: tt.engineProject}
			ctx := t.Context()
			if tt.checkedOut != "" {
				ctx = sandbox.WithProjectID(ctx, tt.checkedOut)
			}
			payload := eng.runDelegatedTool(ctx, llm.ToolCall{ID: "c1", Name: "ask_agent", Args: json.RawMessage(tt.args)})
			if tt.wantErr != "" {
				if !strings.Contains(string(payload), tt.wantErr) || spy.ctx != nil {
					t.Fatalf("expected rejection without delegating, got %s (delegated=%t)", payload, spy.ctx != nil)
				}
				return
			}
			if spy.req.UserID != 5 || spy.req.ProjectID != tt.wantProject {
				t.Fatalf("delegated as user=%d project=%q, want user=5 project=%q", spy.req.UserID, spy.req.ProjectID, tt.wantProject)
			}
		})
	}
}

func TestTeamDelegationWithoutAProject(t *testing.T) {
	t.Parallel()
	spy := &captureTeamDelegator{out: "ok"}
	eng := &Engine{TeamDelegator: spy, ProjectID: belief.DefaultProjectID}
	payload := eng.runDelegatedTool(t.Context(), llm.ToolCall{ID: "c1", Name: "delegate_to_team", Args: json.RawMessage(`{"team":"t","prompt":"go"}`)})
	if !strings.Contains(string(payload), `"ok":true`) || spy.req.ProjectID != "" {
		t.Fatalf("delegated to project %q, payload %s", spy.req.ProjectID, payload)
	}
}

func TestTeamDelegationKeepsTheEngineScope(t *testing.T) {
	t.Parallel()
	spy := &captureTeamDelegator{out: "ok"}
	eng := &Engine{TeamDelegator: spy, UserID: 5, ProjectID: "mine", SessionID: "sess-mine", ObjectiveID: "obj-mine"}
	args := `{"team":"t","prompt":"go","user_id":7,"session_id":"sess-theirs","objective_id":"obj-theirs"}`
	payload := eng.runDelegatedTool(context.Background(), llm.ToolCall{ID: "c1", Name: "delegate_to_team", Args: json.RawMessage(args)})
	if !strings.Contains(string(payload), `"ok":true`) {
		t.Fatalf("unexpected payload %s", payload)
	}
	if spy.req.UserID != 5 || spy.req.ProjectID != "mine" || spy.req.SessionID != "sess-mine" || spy.req.ObjectiveID != "obj-mine" {
		t.Fatalf("team delegated with user=%d project=%q session=%q objective=%q", spy.req.UserID, spy.req.ProjectID, spy.req.SessionID, spy.req.ObjectiveID)
	}
}

func TestDelegateToolUsesCallerRegistry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	args := json.RawMessage(`{"to":"writer","prompt":"go"}`)
	spy := &captureDelegator{out: "written"}
	eng := &Engine{Delegator: spy, Tools: tools.NewOverlayRegistry(tools.NewFilteredRegistry(tools.NewRegistry(), []string{"read_file"}))}
	tc := llm.ToolCall{Name: "ask_agent", Args: args, ID: "call-one"}
	got, err := eng.DelegateTool(ctx, tc)
	if err != nil || !strings.Contains(string(got), "tool not allowed") || spy.req.Prompt != "" {
		t.Fatalf("disabled call: %s %v", got, err)
	}
	got, handled := eng.nestedToolDispatcher()(ctx, tc.Name, tc.Args, tc.ID)
	if !handled || !strings.Contains(string(got), "tool not allowed") || spy.req.Prompt != "" {
		t.Fatalf("nested dispatch bypassed filter: %s", got)
	}
	eng.Tools = tools.NewFilteredRegistry(tools.NewRegistry(), []string{tc.Name})
	got, err = eng.DelegateTool(ctx, tc)
	if err != nil || spy.req.CallID != tc.ID || !strings.Contains(string(got), "written") {
		t.Fatalf("allowed call: %s %v", got, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := eng.DelegateTool(cancelled, tc); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := eng.DelegateTool(ctx, llm.ToolCall{Name: "other"}); err == nil {
		t.Fatal("ordinary tool admitted")
	}
}

// A run with tools switched off must not delegate even when the model emits
// an agent call it was never offered. Before the disabled view existed the
// empty registry fell through to the engine-capability default.
func TestDisabledToolsRefuseDelegation(t *testing.T) {
	t.Parallel()
	spy := &captureDelegator{out: "ran"}
	team := &captureTeamDelegator{out: "ran"}
	eng := &Engine{Delegator: spy, TeamDelegator: team, Tools: tools.ApplyTopLevelPolicy(tools.NewRegistry(), false, nil)}
	for _, tc := range []llm.ToolCall{
		{ID: "a", Name: "ask_agent", Args: json.RawMessage(`{"to":"writer","prompt":"go"}`)},
		{ID: "b", Name: "agent_call", Args: json.RawMessage(`{"agent_name":"writer","prompt":"go"}`)},
		{ID: "c", Name: "delegate_to_team", Args: json.RawMessage(`{"team":"t","prompt":"go"}`)},
	} {
		got, err := eng.DelegateTool(t.Context(), tc)
		if err != nil || !strings.Contains(string(got), "tool not allowed") {
			t.Fatalf("%s: %s %v", tc.Name, got, err)
		}
	}
	if spy.req.Prompt != "" || team.req.Prompt != "" {
		t.Fatalf("delegated with tools disabled: agent=%q team=%q", spy.req.Prompt, team.req.Prompt)
	}
}
