package mass

import (
	"context"
	"errors"
	"testing"

	"manifold/internal/judgment"
	"manifold/internal/llm"
)

func TestChatEvaluatorDecode(t *testing.T) {
	provider := newScriptedProvider(scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON("compare_workspaces", `{"winner":"A","confidence":0.9,"rationale":"better evidence","failed_contracts":["x"]}`),
	}})
	ev := &ChatEvaluator{Provider: provider, Model: "test"}
	pref, err := ev.Compare(context.Background(), Task{Prompt: "p"}, Workspace{Report: "a"}, Workspace{Report: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if pref.Winner != WinnerA || pref.Confidence != 0.9 {
		t.Errorf("preference = %+v", pref)
	}
	if len(pref.FailedContracts) != 1 {
		t.Errorf("failed contracts = %v", pref.FailedContracts)
	}
}

func TestChatEvaluatorFencedFallback(t *testing.T) {
	provider := newScriptedProvider(scriptedCall{
		content: "Verdict:\n```json\n{\"winner\":\"tie\",\"rationale\":\"equal\"}\n```",
	})
	ev := &ChatEvaluator{Provider: provider, Model: "test"}
	pref, err := ev.Compare(context.Background(), Task{Prompt: "p"}, Workspace{}, Workspace{})
	if err != nil {
		t.Fatal(err)
	}
	if pref.Winner != WinnerTie {
		t.Errorf("winner = %v", pref.Winner)
	}
}

func TestChatEvaluatorMalformed(t *testing.T) {
	provider := newScriptedProvider(scriptedCall{content: "no structured verdict here"})
	ev := &ChatEvaluator{Provider: provider, Model: "test"}
	_, err := ev.Compare(context.Background(), Task{Prompt: "p"}, Workspace{}, Workspace{})
	if !errors.Is(err, ErrMalformedJudgment) {
		t.Errorf("err = %v, want ErrMalformedJudgment", err)
	}
}

// stubJevClient answers with a fixed choice.
type stubJevClient struct {
	choice string
	err    error
}

func (s *stubJevClient) Evaluate(_ context.Context, _ any, questions map[string]judgment.Question) (judgment.Response, error) {
	if s.err != nil {
		return judgment.Response{}, s.err
	}
	return judgment.Response{
		Answers: map[string]judgment.Answer{
			"preference": {Type: judgment.QuestionChoice, Choice: s.choice, Confidence: 0.8},
		},
	}, nil
}

func TestJevEvaluator(t *testing.T) {
	ev := &JevEvaluator{Client: &stubJevClient{choice: "B"}}
	pref, err := ev.Compare(context.Background(), Task{Prompt: "p"}, Workspace{}, Workspace{})
	if err != nil {
		t.Fatal(err)
	}
	if pref.Winner != WinnerB {
		t.Errorf("winner = %v", pref.Winner)
	}
}

// countingSink records audit judgments.
type countingSink struct {
	records []JudgmentRecord
}

func (c *countingSink) RecordJudgment(rec JudgmentRecord) { c.records = append(c.records, rec) }

func TestExternalJudgeEvaluatorAuditsWithoutFeedingLoop(t *testing.T) {
	provider := newScriptedProvider(scriptedCall{toolCalls: []llm.ToolCall{
		toolCallJSON("compare_workspaces", `{"winner":"A","rationale":"audit"}`),
	}})
	sink := &countingSink{}
	ext := &ExternalJudgeEvaluator{
		Inner: &ChatEvaluator{Provider: provider, Model: "judge"},
		Sink:  sink,
		Study: "s1",
	}
	pref, err := ext.Compare(context.Background(), Task{Prompt: "p"}, Workspace{}, Workspace{})
	if err != nil {
		t.Fatal(err)
	}
	if pref.Winner != WinnerA {
		t.Errorf("winner = %v", pref.Winner)
	}
	if len(sink.records) != 1 || sink.records[0].Judge != "external" {
		t.Errorf("audit records = %+v", sink.records)
	}
}

func TestAgreementRate(t *testing.T) {
	self := []Preference{{Winner: WinnerA}, {Winner: WinnerB}, {Winner: WinnerTie}}
	external := []Preference{{Winner: WinnerA}, {Winner: WinnerA}, {Winner: WinnerTie}}
	if got := AgreementRate(self, external); got != 2.0/3.0 {
		t.Errorf("agreement = %v, want 2/3", got)
	}
	if got := AgreementRate(nil, nil); got != 0 {
		t.Errorf("empty agreement = %v", got)
	}
}
