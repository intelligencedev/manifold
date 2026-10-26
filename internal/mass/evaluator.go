package mass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"manifold/internal/judgment"
	"manifold/internal/llm"
)

// ErrMalformedJudgment marks an evaluator reply that could not be decoded.
var ErrMalformedJudgment = errors.New("mass: malformed evaluator judgment")

// Evaluator pairwise-compares two workspaces and names the better one.
type Evaluator interface {
	Compare(ctx context.Context, task Task, a, b Workspace) (Preference, error)
	Name() string
}

var compareToolSchema = llm.ToolSchema{
	Name:        "compare_workspaces",
	Title:       "Compare workspaces",
	Description: "Judge which research workspace better solves the task. Pick A, B, or tie and explain why.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"winner":           map[string]any{"type": "string", "enum": []string{"A", "B", "tie"}},
			"confidence":       map[string]any{"type": "number"},
			"rationale":        map[string]any{"type": "string"},
			"failed_contracts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"required": []string{"winner", "rationale"},
	},
}

// ChatEvaluator is the strict-schema pairwise judge over an llm.Provider
// (the compare_workspaces synthetic-tool pattern).
type ChatEvaluator struct {
	Provider llm.Provider
	Model    string
	NameTag  string
}

func (e *ChatEvaluator) Name() string {
	if e.NameTag != "" {
		return e.NameTag
	}
	return "chat:" + e.Model
}

// Compare asks the model to pick the better workspace.
func (e *ChatEvaluator) Compare(ctx context.Context, task Task, a, b Workspace) (Preference, error) {
	if e.Provider == nil {
		return Preference{}, errors.New("mass: nil evaluator provider")
	}
	messages := []llm.Message{
		{Role: "system", Content: evaluatorSystem},
		{Role: "user", Content: renderComparison(task, a, b)},
	}
	msg, err := e.Provider.Chat(ctx, messages, []llm.ToolSchema{compareToolSchema}, e.Model)
	if err != nil {
		return Preference{}, err
	}
	return decodePreference(msg)
}

const evaluatorSystem = "You are a strict research-workspace evaluator. " +
	"Compare two workspaces on correctness, evidence quality, and completeness against the task. " +
	"Call compare_workspaces exactly once with your verdict."

func renderComparison(task Task, a, b Workspace) string {
	var bld strings.Builder
	fmt.Fprintf(&bld, "Task:\n%s\n\n=== Workspace A ===\n%s\n\n=== Workspace B ===\n%s\n",
		task.Prompt, renderWorkspace(a), renderWorkspace(b))
	return bld.String()
}

func renderWorkspace(ws Workspace) string {
	var b strings.Builder
	if ws.ReportPath != "" {
		fmt.Fprintf(&b, "Report file: %s\n", ws.ReportPath)
	}
	if ws.Report != "" {
		fmt.Fprintf(&b, "Report:\n%s\n", ws.Report)
	}
	if len(ws.Artifacts) > 0 {
		fmt.Fprintf(&b, "Artifacts: %s\n", strings.Join(ws.Artifacts, ", "))
	}
	if len(ws.Checks) > 0 {
		b.WriteString("Contract checks:\n")
		names := make([]string, 0, len(ws.Checks))
		for name := range ws.Checks {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			result := ws.Checks[name]
			status := "pass"
			if !result.Passed {
				status = "FAIL"
			}
			fmt.Fprintf(&b, "- %s: %s\n", name, status)
		}
	}
	return b.String()
}

var fencedJSON = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")

// decodePreference reads a preference from a tool call or fenced JSON.
func decodePreference(msg llm.Message) (Preference, error) {
	var raw []byte
	if len(msg.ToolCalls) > 0 {
		raw = msg.ToolCalls[0].Args
	} else if match := fencedJSON.FindStringSubmatch(msg.Content); match != nil {
		raw = []byte(match[1])
	} else {
		return Preference{}, fmt.Errorf("%w: no compare_workspaces call or fenced JSON", ErrMalformedJudgment)
	}
	var payload struct {
		Winner          string   `json:"winner"`
		Confidence      float64  `json:"confidence"`
		Rationale       string   `json:"rationale"`
		FailedContracts []string `json:"failed_contracts"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Preference{}, fmt.Errorf("%w: %v", ErrMalformedJudgment, err)
	}
	var winner Winner
	switch strings.ToLower(strings.TrimSpace(payload.Winner)) {
	case "a":
		winner = WinnerA
	case "b":
		winner = WinnerB
	case "tie":
		winner = WinnerTie
	default:
		return Preference{}, fmt.Errorf("%w: unknown winner %q", ErrMalformedJudgment, payload.Winner)
	}
	return Preference{
		Winner:          winner,
		Confidence:      payload.Confidence,
		Rationale:       payload.Rationale,
		FailedContracts: payload.FailedContracts,
	}, nil
}

// JevClient is the narrow seam onto internal/judgment.
type JevClient interface {
	Evaluate(ctx context.Context, state any, questions map[string]judgment.Question) (judgment.Response, error)
}

// JevEvaluator judges workspace pairs through Jev's typed Choice question.
type JevEvaluator struct {
	Client  JevClient
	NameTag string
}

func (e *JevEvaluator) Name() string {
	if e.NameTag != "" {
		return e.NameTag
	}
	return "jev"
}

// Compare submits a Choice question over the two workspaces.
func (e *JevEvaluator) Compare(ctx context.Context, task Task, a, b Workspace) (Preference, error) {
	if e.Client == nil {
		return Preference{}, errors.New("mass: nil judgment client")
	}
	state := map[string]any{
		"task":        task.Prompt,
		"workspace_a": renderWorkspace(a),
		"workspace_b": renderWorkspace(b),
	}
	question := judgment.Choice(
		"Which workspace better solves the task? Judge correctness, evidence, completeness.",
		map[string]string{
			"A":   "Workspace A is better",
			"B":   "Workspace B is better",
			"tie": "They are equivalent",
		},
	)
	response, err := e.Client.Evaluate(ctx, state, map[string]judgment.Question{"preference": question})
	if err != nil {
		return Preference{}, err
	}
	answer, ok := response.Answers["preference"]
	if !ok {
		return Preference{}, fmt.Errorf("%w: judgment response missing preference", ErrMalformedJudgment)
	}
	var winner Winner
	switch strings.ToLower(strings.TrimSpace(answer.Choice)) {
	case "a":
		winner = WinnerA
	case "b":
		winner = WinnerB
	case "tie":
		winner = WinnerTie
	default:
		return Preference{}, fmt.Errorf("%w: unknown choice %q", ErrMalformedJudgment, answer.Choice)
	}
	return Preference{Winner: winner, Confidence: answer.Confidence}, nil
}

// AuditSink receives every external-judge comparison for blind-spot telemetry.
type AuditSink interface {
	RecordJudgment(rec JudgmentRecord)
}

// ExternalJudgeEvaluator wraps a withheld judge model. The loop must never read
// its comparisons; they only feed agreement telemetry and promotion gates.
type ExternalJudgeEvaluator struct {
	Inner Evaluator
	Sink  AuditSink
	Study string
}

func (e *ExternalJudgeEvaluator) Name() string { return "external:" + e.Inner.Name() }

// Compare records the judgment and returns it without feeding the loop.
func (e *ExternalJudgeEvaluator) Compare(ctx context.Context, task Task, a, b Workspace) (Preference, error) {
	pref, err := e.Inner.Compare(ctx, task, a, b)
	if err != nil {
		return Preference{}, err
	}
	if e.Sink != nil {
		e.Sink.RecordJudgment(JudgmentRecord{
			StudyID:    e.Study,
			Kind:       "external_audit",
			Preference: pref,
			Judge:      "external",
		})
	}
	return pref, nil
}

// AgreementRate is the fraction of paired judgments where the self judge and
// the external judge agree (the paper's blind-spot metric, 73% -> 93%).
func AgreementRate(self, external []Preference) float64 {
	n := min(len(self), len(external))
	if n == 0 {
		return 0
	}
	agree := 0
	for i := 0; i < n; i++ {
		if self[i].Winner == external[i].Winner {
			agree++
		}
	}
	return float64(agree) / float64(n)
}
