package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/policy"
)

type fakeBeliefRetriever struct {
	results []belief.SearchResult
}

func (f fakeBeliefRetriever) Retrieve(context.Context, belief.RetrievalRequest) ([]belief.SearchResult, error) {
	return f.results, nil
}

type fakePolicyProvider struct {
	records []policy.Record
}

func (f fakePolicyProvider) PromptContext(context.Context, policy.EvaluationRequest) ([]policy.Record, error) {
	return f.records, nil
}

type fakeMagmaRetriever struct {
	ctx MagmaContext
}

func (f fakeMagmaRetriever) RetrieveMagmaContext(context.Context, MagmaRequest) (MagmaContext, error) {
	return f.ctx, nil
}

type fakeZeroMemRetriever struct {
	ctx ZeroMemContext
}

func (f fakeZeroMemRetriever) RetrieveZeroMemEvidence(context.Context, ZeroMemRequest) (ZeroMemContext, error) {
	return f.ctx, nil
}

type deadlineZeroMemRetriever struct {
	deadlines chan time.Duration
}

func (r deadlineZeroMemRetriever) RetrieveZeroMemEvidence(ctx context.Context, _ ZeroMemRequest) (ZeroMemContext, error) {
	deadline, ok := ctx.Deadline()
	if ok {
		r.deadlines <- time.Until(deadline)
	}
	return ZeroMemContext{}, nil
}

func TestRuntimePrepareContextZeroMemLane(t *testing.T) {
	t.Parallel()

	runtime := &Runtime{
		Config: RuntimeConfig{Enabled: true, MaxTokensPerPrompt: 2200, Timeout: time.Second},
		ZeroMem: fakeZeroMemRetriever{ctx: ZeroMemContext{
			Text:  "## Retrieved Conversation Evidence (Zero-Mem)\n\n- [main] user: I moved on February 14, 2022.",
			Items: 1,
		}},
	}
	block, diag, err := runtime.PrepareContext(context.Background(), Request{
		UserInput: "When did I move?",
		UserID:    42,
		SessionID: "s1",
	})
	if err != nil {
		t.Fatalf("PrepareContext() error = %v", err)
	}
	if !strings.Contains(block.Text, "Retrieved Conversation Evidence (Zero-Mem)") {
		t.Fatalf("expected zeromem evidence section, got %q", block.Text)
	}
	lane := diag.Lanes["zeromem"]
	if !lane.Enabled || !lane.Returned || lane.Items != 1 {
		t.Fatalf("unexpected zeromem lane diagnostics %#v", lane)
	}
	for _, other := range []string{"policy", "belief", "magma", "evolving", "decision"} {
		if diag.Lanes[other].Enabled {
			t.Fatalf("expected lane %q to stay disabled in zeromem-only runtime", other)
		}
	}
}

func TestRuntimePrepareContextPassesPromptTextsToZeroMem(t *testing.T) {
	t.Parallel()

	requests := make(chan ZeroMemRequest, 1)
	runtime := &Runtime{
		Config:  RuntimeConfig{Enabled: true, MaxTokensPerPrompt: 2200, Timeout: time.Second},
		ZeroMem: recordingZeroMemRetriever{requests: requests},
	}
	promptTexts := []string{"When did I move?", "I moved on February 14, 2022."}
	if _, _, err := runtime.PrepareContext(context.Background(), Request{
		UserInput:   "When did I move?",
		UserID:      42,
		SessionID:   "s1",
		PromptTexts: promptTexts,
	}); err != nil {
		t.Fatalf("PrepareContext() error = %v", err)
	}
	req := <-requests
	if req.SessionID != "s1" || strings.Join(req.InPrompt, "|") != strings.Join(promptTexts, "|") {
		t.Fatalf("unexpected zeromem request %#v", req)
	}
}

func TestRuntimePrepareContextCarriesZeroMemDiagnostics(t *testing.T) {
	t.Parallel()

	runtime := &Runtime{
		Config: RuntimeConfig{Enabled: true, Timeout: time.Second},
		ZeroMem: fakeZeroMemRetriever{ctx: ZeroMemContext{
			Text:  "evidence",
			Items: 1,
			Diagnostics: ZeroMemDiagnostics{
				CandidateCount: 3,
				QuestionCount:  4,
				FallbackReason: "shadow",
			},
		}},
	}
	_, diag, err := runtime.PrepareContext(context.Background(), Request{UserInput: "query"})
	if err != nil {
		t.Fatalf("PrepareContext() error = %v", err)
	}
	if got := diag.Lanes["zeromem"].ZeroMem; got == nil || got.CandidateCount != 3 || got.QuestionCount != 4 || got.FallbackReason != "shadow" {
		t.Fatalf("structured zeromem diagnostics lost: %#v", got)
	}
}

func TestRuntimePrepareContextUsesDedicatedZeroMemTimeout(t *testing.T) {
	t.Parallel()
	deadlines := make(chan time.Duration, 1)
	runtime := &Runtime{
		Config:         RuntimeConfig{Enabled: true, Timeout: 25 * time.Millisecond},
		ZeroMemTimeout: 200 * time.Millisecond,
		ZeroMem:        deadlineZeroMemRetriever{deadlines: deadlines},
	}
	_, _, err := runtime.PrepareContext(context.Background(), Request{UserInput: "query"})
	if err != nil {
		t.Fatalf("PrepareContext() error = %v", err)
	}
	select {
	case remaining := <-deadlines:
		if remaining < 100*time.Millisecond || remaining > 250*time.Millisecond {
			t.Fatalf("expected independent dedicated timeout near 200ms, got %s", remaining)
		}
	case <-time.After(time.Second):
		t.Fatal("Zero-Mem retriever did not receive a deadline")
	}
}

func TestRuntimePrepareContextDisabled(t *testing.T) {
	t.Parallel()

	runtime := &Runtime{Config: RuntimeConfig{Enabled: false}}
	block, diag, err := runtime.PrepareContext(context.Background(), Request{UserInput: "remember this"})
	if err != nil {
		t.Fatalf("PrepareContext() error = %v", err)
	}
	if block.Text != "" || diag.Enabled {
		t.Fatalf("expected no context when memory is disabled, block=%#v diag=%#v", block, diag)
	}
}

func TestRuntimePrepareContextFusesMemoryLanesInPromptOrder(t *testing.T) {
	t.Parallel()

	em := NewEvolvingMemory(EvolvingMemoryConfig{EnableRAG: true, TopK: 2, WindowSize: 2})
	em.entries = []*MemoryEntry{{
		ID:       "exp-1",
		Input:    "fix flaky migration test",
		Output:   "use deterministic clock",
		Feedback: "success",
	}}
	runtime := &Runtime{
		Config: RuntimeConfig{
			Enabled:            true,
			MaxTokensPerPrompt: 2200,
			Timeout:            time.Second,
			IncludeRecent:      true,
		},
		PolicyProvider: fakePolicyProvider{records: []policy.Record{{
			ID:            "policy-1",
			Scope:         policy.ScopeProject,
			Severity:      policy.SeveritySoft,
			Statement:     "Prefer deterministic tests.",
			ApprovalState: policy.ApprovalApproved,
		}}},
		Belief: fakeBeliefRetriever{results: []belief.SearchResult{{
			Belief: belief.Belief{
				ID:          "belief-1",
				Statement:   "The project uses Postgres migrations.",
				Confidence:  0.9,
				EvidenceFor: 2,
				Status:      belief.BeliefStatusActive,
			},
			Scope: belief.Scope{ID: "scope-1", Kind: belief.ScopeKindProject},
			Score: 0.8,
		}}},
		Magma:                   fakeMagmaRetriever{ctx: MagmaContext{Text: "causal edge: migration -> flaky test", Items: 1}},
		Evolving:                em,
		BeliefMaxBeliefs:        5,
		BeliefPromptTokenBudget: 700,
	}

	block, diag, err := runtime.PrepareContext(context.Background(), Request{
		UserInput: "fix flaky migration test",
		UserID:    42,
		ProjectID: "project-a",
		Role:      "orchestrator",
	})
	if err != nil {
		t.Fatalf("PrepareContext() error = %v", err)
	}
	if block.Text == "" {
		t.Fatal("expected fused memory context")
	}
	assertOrder(t, block.Text,
		"Runtime Policy Context",
		"Shared Belief Memory",
		"Graph Memory",
		"Past Relevant Experiences",
		"Recent Task History",
	)
	for _, lane := range []string{"policy", "belief", "magma", "evolving", "recent"} {
		if !diag.Lanes[lane].Returned {
			t.Fatalf("expected lane %q to return context, diagnostics=%#v", lane, diag.Lanes[lane])
		}
	}
}

func TestRuntimePrepareContextTruncatesAtBudget(t *testing.T) {
	t.Parallel()

	runtime := &Runtime{
		Config: RuntimeConfig{Enabled: true, MaxTokensPerPrompt: 10, Timeout: time.Second},
		Magma:  fakeMagmaRetriever{ctx: MagmaContext{Text: strings.Repeat("large memory context ", 80), Items: 1}},
	}
	block, diag, err := runtime.PrepareContext(context.Background(), Request{UserInput: "query", UserID: 1, SessionID: "fixture-session"})
	if err != nil {
		t.Fatalf("PrepareContext() error = %v", err)
	}
	if !block.Truncated || !diag.Truncated {
		t.Fatalf("expected truncation, block=%#v diag=%#v", block, diag)
	}
}

func TestMemoryQualityEvalFixtures(t *testing.T) {
	t.Parallel()

	type fixture struct {
		Name     string `json:"name"`
		Query    string `json:"query"`
		Belief   string `json:"belief"`
		Evolving string `json:"evolving"`
		Magma    string `json:"magma"`
		Expected string `json:"expected"`
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "evals", "unified_memory_quality.json"))
	if err != nil {
		t.Fatalf("read eval fixtures: %v", err)
	}
	var fixtures []fixture
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatalf("decode eval fixtures: %v", err)
	}
	if len(fixtures) < 5 {
		t.Fatalf("expected core memory eval coverage, got %d fixtures", len(fixtures))
	}

	for _, fx := range fixtures {
		fx := fx
		t.Run(fx.Name, func(t *testing.T) {
			t.Parallel()
			runtime := &Runtime{Config: RuntimeConfig{Enabled: true, MaxTokensPerPrompt: 2200, Timeout: time.Second, IncludeRecent: true}}
			if fx.Belief != "" {
				runtime.Belief = fakeBeliefRetriever{results: []belief.SearchResult{{
					Belief: belief.Belief{ID: fx.Name, Statement: fx.Belief, Confidence: 0.9, EvidenceFor: 2, Status: belief.BeliefStatusActive},
					Scope:  belief.Scope{ID: "scope", Kind: belief.ScopeKindProject},
					Score:  0.9,
				}}}
			}
			if fx.Evolving != "" {
				em := NewEvolvingMemory(EvolvingMemoryConfig{EnableRAG: true, TopK: 2, WindowSize: 2})
				em.entries = []*MemoryEntry{{ID: fx.Name, Input: fx.Query, Output: fx.Evolving, Feedback: "failure"}}
				runtime.Evolving = em
			}
			if fx.Magma != "" {
				runtime.Magma = fakeMagmaRetriever{ctx: MagmaContext{Text: fx.Magma, Items: 1}}
			}

			block, _, err := runtime.PrepareContext(context.Background(), Request{UserInput: fx.Query, UserID: 1, ProjectID: "project"})
			if err != nil {
				t.Fatalf("PrepareContext() error = %v", err)
			}
			if !strings.Contains(block.Text, fx.Expected) {
				t.Fatalf("expected %q in context:\n%s", fx.Expected, block.Text)
			}
		})
	}
}

func BenchmarkMemoryPrepareContext(b *testing.B) {
	runtime := &Runtime{
		Config: RuntimeConfig{Enabled: true, MaxTokensPerPrompt: 2200, Timeout: time.Second},
		Belief: fakeBeliefRetriever{results: []belief.SearchResult{{
			Belief: belief.Belief{ID: "belief", Statement: "Use bounded queues for background memory work.", Confidence: 0.9, EvidenceFor: 2, Status: belief.BeliefStatusActive},
			Scope:  belief.Scope{ID: "scope", Kind: belief.ScopeKindProject},
			Score:  0.9,
		}}},
		Magma: fakeMagmaRetriever{ctx: MagmaContext{Text: "semantic node: bounded queues", Items: 1}},
	}
	req := Request{UserInput: "how should memory workers run?", UserID: 1, ProjectID: "project"}
	for b.Loop() {
		if _, _, err := runtime.PrepareContext(context.Background(), req); err != nil {
			b.Fatal(err)
		}
	}
}

func assertOrder(t *testing.T, text string, needles ...string) {
	t.Helper()
	last := -1
	for _, needle := range needles {
		idx := strings.Index(text, needle)
		if idx < 0 {
			t.Fatalf("missing %q in context:\n%s", needle, text)
		}
		if idx <= last {
			t.Fatalf("expected %q after previous section in context:\n%s", needle, text)
		}
		last = idx
	}
}

// stuckZeroMemRetriever ignores its context, like a lane blocked on a lock.
type stuckZeroMemRetriever struct {
	release <-chan struct{}
}

func (r stuckZeroMemRetriever) RetrieveZeroMemEvidence(context.Context, ZeroMemRequest) (ZeroMemContext, error) {
	<-r.release
	return ZeroMemContext{Text: "late evidence", Items: 1}, nil
}

type recordingZeroMemRetriever struct {
	requests chan ZeroMemRequest
}

func (r recordingZeroMemRetriever) RetrieveZeroMemEvidence(_ context.Context, req ZeroMemRequest) (ZeroMemContext, error) {
	r.requests <- req
	return ZeroMemContext{}, nil
}

func TestRuntimePrepareContextAbandonsLanesThatIgnoreTheirTimeout(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		ctx     func() (context.Context, context.CancelFunc)
		wantErr string
	}{
		{name: "lane deadline", ctx: func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }, wantErr: "did not return within its timeout"},
		{name: "caller cancels", ctx: func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 20*time.Millisecond)
		}, wantErr: "context deadline exceeded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			release := make(chan struct{})
			defer close(release)
			runtime := &Runtime{
				Config:  RuntimeConfig{Enabled: true, MaxTokensPerPrompt: 2200, Timeout: 50 * time.Millisecond},
				ZeroMem: stuckZeroMemRetriever{release: release},
				Magma:   fakeMagmaRetriever{ctx: MagmaContext{Text: "## Graph Memory\n- Carrie lives in Jersey City."}},
			}
			ctx, cancel := tt.ctx()
			defer cancel()

			started := time.Now()
			block, diag, err := runtime.PrepareContext(ctx, Request{UserInput: "where does Carrie live?", SessionID: "fixture-session"})

			if err != nil {
				t.Fatalf("PrepareContext() error = %v", err)
			}
			if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
				t.Fatalf("PrepareContext waited %s for a stuck lane", elapsed)
			}
			lane := diag.Lanes["zeromem"]
			if !lane.TimedOut || !strings.Contains(lane.Error, tt.wantErr) {
				t.Fatalf("expected zeromem lane abandoned with %q, got %+v", tt.wantErr, lane)
			}
			if tt.name == "lane deadline" && !strings.Contains(block.Text, "Jersey City") {
				t.Fatalf("expected the magma lane to still contribute, got %q", block.Text)
			}
			if strings.Contains(block.Text, "late evidence") {
				t.Fatalf("abandoned lane output leaked into the block: %q", block.Text)
			}
		})
	}
}

func TestRuntimePassesZeroMemTokenBudget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		runtime   Runtime
		wantLimit int
	}{
		{name: "half of the default prompt budget", wantLimit: 1100},
		{name: "half of a configured prompt budget", runtime: Runtime{Config: RuntimeConfig{MaxTokensPerPrompt: 4000}}, wantLimit: 2000},
		{name: "explicit lane budget", runtime: Runtime{ZeroMemPromptTokenBudget: 600}, wantLimit: 600},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			requests := make(chan ZeroMemRequest, 1)
			runtime := tt.runtime
			runtime.Config.Enabled = true
			runtime.Config.Timeout = time.Second
			runtime.ZeroMem = recordingZeroMemRetriever{requests: requests}
			if _, _, err := runtime.PrepareContext(context.Background(), Request{UserInput: "q"}); err != nil {
				t.Fatalf("PrepareContext() error = %v", err)
			}
			if got := (<-requests).MaxTokens; got != tt.wantLimit {
				t.Fatalf("MaxTokens = %d, want %d", got, tt.wantLimit)
			}
		})
	}
}

func TestZeroMemVerifierExcludesPartiallyRenderedPassage(t *testing.T) {
	first := "first passage"
	second := strings.Repeat("long second passage ", 80)
	section := first + "\n" + second
	r := Runtime{Config: RuntimeConfig{Enabled: true, MaxTokensPerPrompt: 20}, ZeroMem: fakeZeroMemRetriever{ctx: ZeroMemContext{Text: section, Diagnostics: ZeroMemDiagnostics{Passages: []RenderedPassage{{ID: "a", Text: first, End: len(first)}, {ID: "b", Text: second, End: len(section)}}}}}}
	block, diag, err := r.PrepareContext(t.Context(), Request{UserInput: "question", SessionID: "pilot"})
	if err != nil || !block.Truncated || !strings.Contains(block.Text, "long second passage") {
		t.Fatalf("fixture did not clip second passage: %+v, %v", block, err)
	}
	got := diag.Lanes["zeromem"].ZeroMem.Passages
	if len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("expected just a, got %+v", got)
	}
}
