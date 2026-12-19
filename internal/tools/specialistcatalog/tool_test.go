package specialistcatalog

import (
	"context"
	"encoding/json"
	"testing"
)

type stubLister struct {
	list []Specialist
}

func (s stubLister) ActiveSpecialists() []Specialist { return s.list }

func decode(t *testing.T, tool *Tool, raw json.RawMessage) map[string]any {
	t.Helper()
	got, err := tool.Call(context.Background(), raw)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(encoded, &payload); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	return payload
}

func TestCallReportsTheListersSpecialists(t *testing.T) {
	t.Parallel()

	tool := New(stubLister{list: []Specialist{
		{Name: "alpha", Description: "first"},
		{Name: "beta", Description: "second"},
	}})

	payload := decode(t, tool, json.RawMessage(`{}`))
	if payload["ok"] != true {
		t.Fatalf("expected ok, got %#v", payload)
	}
	if payload["count"] != float64(2) {
		t.Fatalf("expected count 2, got %#v", payload["count"])
	}
	list, _ := payload["specialists"].([]any)
	if len(list) != 2 {
		t.Fatalf("expected 2 specialists, got %#v", payload["specialists"])
	}
	first, _ := list[0].(map[string]any)
	if first["name"] != "alpha" || first["description"] != "first" {
		t.Fatalf("unexpected first entry: %#v", first)
	}
}

// The tool takes no arguments, and models send anything from an empty object to
// nothing at all for such tools. None of it may fail the call.
func TestCallIgnoresArguments(t *testing.T) {
	t.Parallel()

	tool := New(stubLister{list: []Specialist{{Name: "alpha", Description: "first"}}})
	for _, raw := range []json.RawMessage{nil, json.RawMessage(``), json.RawMessage(`null`), json.RawMessage(`{"unexpected":1}`)} {
		payload := decode(t, tool, raw)
		if payload["ok"] != true || payload["count"] != float64(1) {
			t.Fatalf("args %q changed the result: %#v", raw, payload)
		}
	}
}

// An empty catalog must serialize as [] rather than null so callers can iterate
// the field unconditionally.
func TestCallWithNoSpecialistsReturnsEmptyList(t *testing.T) {
	t.Parallel()

	for name, tool := range map[string]*Tool{
		"nil lister":   New(nil),
		"empty lister": New(stubLister{}),
	} {
		payload := decode(t, tool, json.RawMessage(`{}`))
		if payload["ok"] != true || payload["count"] != float64(0) {
			t.Fatalf("%s: unexpected payload %#v", name, payload)
		}
		if list, ok := payload["specialists"].([]any); !ok || len(list) != 0 {
			t.Fatalf("%s: want an empty array, got %#v", name, payload["specialists"])
		}
	}
}

func TestJSONSchemaDeclaresNoRequiredArguments(t *testing.T) {
	t.Parallel()

	schema := New(nil).JSONSchema()
	if schema["name"] != ToolName {
		t.Fatalf("unexpected name: %#v", schema["name"])
	}
	params, ok := schema["parameters"].(map[string]any)
	if !ok {
		t.Fatalf("missing parameters: %#v", schema)
	}
	if params["type"] != "object" {
		t.Fatalf("unexpected parameter type: %#v", params["type"])
	}
	if _, exists := params["required"]; exists {
		t.Fatalf("zero-argument tool must not require anything: %#v", params)
	}
}

type stubTeamLister struct {
	teams []Team
}

func (s stubTeamLister) ActiveTeams(context.Context) []Team { return s.teams }

func TestCallReportsTeamsWhenTeamListerAttached(t *testing.T) {
	t.Parallel()

	tool := New(stubLister{list: []Specialist{{Name: "alpha", Description: "first"}}}).
		WithTeamLister(stubTeamLister{teams: []Team{{Name: "research", Description: "research team"}}})

	payload := decode(t, tool, json.RawMessage(`{}`))
	if payload["ok"] != true || payload["count"] != float64(1) || payload["team_count"] != float64(1) {
		t.Fatalf("unexpected payload: %#v", payload)
	}
	teams, _ := payload["teams"].([]any)
	if len(teams) != 1 {
		t.Fatalf("expected 1 team, got %#v", payload["teams"])
	}
	first, _ := teams[0].(map[string]any)
	if first["name"] != "research" || first["description"] != "research team" {
		t.Fatalf("unexpected first team: %#v", first)
	}
}
