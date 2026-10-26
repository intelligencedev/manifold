package mass

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type decisionControl struct {
	pref Preference
	err  error
}

func (e decisionControl) Name() string { return "control" }
func (e decisionControl) Compare(context.Context, Task, Workspace, Workspace) (Preference, error) {
	return e.pref, e.err
}

func TestShadowPreservesControl(t *testing.T) {
	for _, mode := range []string{"disagree", "failure", "refusal", "oversize", "limit", "no transport"} {
		t.Run(mode, func(t *testing.T) {
			cfg := DefaultDecisionConfig()
			cfg.Mode = "shadow"
			primary := Preference{Winner: WinnerB, Rationale: "Evidence missing", FailedContracts: []string{"evidence"}}
			store := NewMemoryStore()
			calls := 0
			e := &ShadowEvaluator{Primary: decisionControl{pref: primary}, Config: cfg, Store: store, StudyID: "s", Stage: "search", Call: func(context.Context, DecisionConfig, json.RawMessage) (json.RawMessage, error) {
				calls++
				if mode == "failure" {
					return nil, errors.New("offline")
				}
				if mode == "refusal" {
					return json.RawMessage(`{"answers":{"preference":{"type":"refusal"}}}`), nil
				}
				return json.RawMessage(`{"answers":{"preference":{"type":"choice","choice":"A","probabilities":{"A":0.9,"B":0.05,"tie":0.05}}}}`), nil
			}}
			if mode == "oversize" {
				e.Config.MaxInputBytes = 1
			}
			if mode == "limit" {
				e.calls = cfg.MaxComparisons
			}
			if mode == "no transport" {
				e.Call = nil
			}
			got, err := e.Compare(context.Background(), Task{Prompt: "task"}, Workspace{Report: "a"}, Workspace{Report: "b"})
			if err != nil || !reflect.DeepEqual(got, primary) {
				t.Fatalf("changed control: %+v %v", got, err)
			}
			records, _ := store.ListJudgments(context.Background(), "s")
			if len(records) != 1 || !reflect.DeepEqual(records[0].Preference, primary) {
				t.Fatal(records)
			}
			o := records[0].Decision
			if mode == "disagree" && (o.Status != "ok" || o.Winner != WinnerA || o.Probability == nil || *o.Probability != 0.9) {
				t.Fatal(o)
			}
			if (mode == "failure" || mode == "refusal") && o.Status != "error" {
				t.Fatal(o)
			}
			if mode == "oversize" || mode == "limit" || mode == "no transport" {
				if calls != 0 || o.Status != "skipped" {
					t.Fatal(o, calls)
				}
			}
			if o.InputHash == "" || o.InputBytes == 0 {
				t.Fatal(o)
			}
		})
	}
}

func TestDecisionProtocols(t *testing.T) {
	for _, protocol := range []string{"systemone", "openai"} {
		c := DefaultDecisionConfig()
		c.Protocol = protocol
		raw := decisionPayload(c, "unaltered input")
		var payload map[string]json.RawMessage
		if json.Unmarshal(raw, &payload) != nil {
			t.Fatal(string(raw))
		}
		key := "state"
		response := `{"answers":{"preference":{"type":"choice","choice":"B","probabilities":{"B":0.7}}}}`
		if protocol == "openai" {
			key = "input"
			response = `{"answers":[{"name":"preference","type":"choice","choice":"B","probabilities":[{"value":"B","probability":0.7}]}]}`
		}
		if string(payload[key]) != `"unaltered input"` {
			t.Fatal(string(raw))
		}
		w, p, err := decisionAnswer(protocol, []byte(response))
		if err != nil || w != WinnerB || p == nil || *p != 0.7 {
			t.Fatal(w, p, err)
		}
	}
	for _, body := range []string{`{}`, `oops`, `{"answers":{"preference":{"type":"choice","choice":"invalid"}}}`, `{"answers":{"preference":{"type":"choice","choice":"A","probabilities":{"A":2}}}}`} {
		if _, _, err := decisionAnswer("systemone", []byte(body)); err == nil {
			t.Fatal(body)
		}
	}
}

func TestDecisionConfigAndWiring(t *testing.T) {
	c := DefaultDecisionConfig()
	if c.Mode != "off" || c.Validate() != nil {
		t.Fatal(c)
	}
	c.Mode = "shadow"
	if c.Validate() != nil {
		t.Fatal(c)
	}
	for _, change := range []func(*DecisionConfig){func(c *DecisionConfig) { c.Mode = "enforce" }, func(c *DecisionConfig) { c.Protocol = "unknown" }, func(c *DecisionConfig) { c.TimeoutSeconds = 0 }, func(c *DecisionConfig) { c.MaxComparisons = 0 }, func(c *DecisionConfig) { c.MaxInputBytes = 1 }} {
		bad := c
		change(&bad)
		if bad.Validate() == nil {
			t.Fatal(bad)
		}
	}
	control := decisionControl{pref: Preference{Winner: WinnerB}}
	cfg := DefaultPipelineConfig()
	study := &Study{ID: "s"}
	p := NewPipeline(study, SearchDeps{Evaluator: control}, cfg)
	if p.stageEvaluator("search").Name() != "control" {
		t.Fatal("off changed evaluator")
	}
	cfg.Decision = c
	p = NewPipeline(study, SearchDeps{Evaluator: control}, cfg)
	if _, ok := p.stageEvaluator("rank").(*ShadowEvaluator); !ok || study.Decision.Mode != "shadow" {
		t.Fatal("not wired")
	}
	if p.stageEvaluator("rank") == p.stageEvaluator("rank") {
		t.Fatal("stage limits not reset")
	}
}

func TestShadowPrimaryError(t *testing.T) {
	e := &ShadowEvaluator{Primary: decisionControl{err: errors.New("control failed")}, Config: DefaultDecisionConfig(), Call: func(context.Context, DecisionConfig, json.RawMessage) (json.RawMessage, error) {
		t.Fatal("shadow ran after control failure")
		return nil, nil
	}}
	if _, err := e.Compare(context.Background(), Task{}, Workspace{}, Workspace{}); err == nil || !strings.Contains(err.Error(), "control failed") {
		t.Fatal(err)
	}
}

func TestShadowRankPreservesOrderAndPairs(t *testing.T) {
	cfg := DefaultPipelineConfig()
	cfg.Decision.Mode = "shadow"
	cfg.Decision.MaxComparisons = 1
	store := NewMemoryStore()
	p := NewPipeline(&Study{ID: "rank"}, SearchDeps{Evaluator: decisionControl{pref: Preference{Winner: WinnerB, Rationale: "control"}}, Store: store, Decision: func(context.Context, DecisionConfig, json.RawMessage) (json.RawMessage, error) {
		return []byte(`{"answers":{"preference":{"type":"choice","choice":"A"}}}`), nil
	}}, cfg)
	p.Runs = []RunRecord{{ID: "left"}, {ID: "right"}, {ID: "third"}}
	pairs, err := p.RankStage(context.Background())
	if err != nil || len(pairs) != 3 || p.Runs[0].ID != "third" {
		t.Fatal(pairs, err, p.Runs)
	}
	records, _ := store.ListJudgments(context.Background(), "rank")
	if len(records) != 3 || records[0].LeftRunID != "left" || records[0].RightRunID != "right" || records[0].Decision.ComparisonKind != "round_robin" || records[1].Decision.Status != "skipped" {
		t.Fatal(records)
	}
}
