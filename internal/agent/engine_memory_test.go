package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/tools"
)

type memoryTestProvider struct {
	chatResponse   string
	streamResponse string
}

func (p *memoryTestProvider) Chat(context.Context, []llm.Message, []llm.ToolSchema, string) (llm.Message, error) {
	return llm.Message{Role: "assistant", Content: p.chatResponse}, nil
}

func (p *memoryTestProvider) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolSchema, _ string, handler llm.StreamHandler) error {
	handler.OnDelta(p.streamResponse)
	return nil
}

type recordingMemoryStore struct {
	saveCh chan []*memory.MemoryEntry
}

func (s *recordingMemoryStore) Load(context.Context, int64, string) ([]*memory.MemoryEntry, error) {
	return nil, nil
}

func (s *recordingMemoryStore) Save(_ context.Context, _ int64, _ string, entries []*memory.MemoryEntry) error {
	snapshot := make([]*memory.MemoryEntry, 0, len(entries))
	for _, entry := range entries {
		if entry == nil {
			snapshot = append(snapshot, nil)
			continue
		}
		copyEntry := *entry
		snapshot = append(snapshot, &copyEntry)
	}
	s.saveCh <- snapshot
	return nil
}

func engineTestEmbedFn(_ context.Context, _ config.EmbeddingConfig, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, s := range texts {
		vec := make([]float32, 4)
		for j := 0; j < len(s); j++ {
			vec[j%len(vec)] += float32(s[j]) / 255.0
		}
		out[i] = vec
	}
	return out, nil
}

type memoryContextTestMagma struct {
	ctx memory.MagmaContext
}

func (m memoryContextTestMagma) RetrieveMagmaContext(context.Context, memory.MagmaRequest) (memory.MagmaContext, error) {
	return m.ctx, nil
}

func TestRunStreamEmitsUnifiedMemoryContext(t *testing.T) {
	t.Parallel()

	provider := &memoryTestProvider{streamResponse: "streamed final"}
	var gotBlock memory.ContextBlock
	var gotDiag memory.Diagnostics
	eng := &Engine{SessionID: "fixture-session",
		LLM:      provider,
		MaxSteps: 1,
		Memory: &memory.Runtime{
			Config: memory.RuntimeConfig{
				Enabled:            true,
				MaxTokensPerPrompt: 2200,
				Timeout:            time.Second,
			},
			Magma: memoryContextTestMagma{ctx: memory.MagmaContext{
				Text:  "semantic node: user prefers concise summaries",
				Items: 1,
			}},
		},
		Tools: tools.NewRegistry(),
		OnMemoryContext: func(block memory.ContextBlock, diag memory.Diagnostics) {
			gotBlock = block
			gotDiag = diag
		},
	}

	final, err := eng.RunStream(context.Background(), "summarize the plan", nil)
	if err != nil {
		t.Fatalf("RunStream failed: %v", err)
	}
	if final != "streamed final" {
		t.Fatalf("expected streamed final response, got %q", final)
	}
	if !strings.Contains(gotBlock.Text, "user prefers concise summaries") {
		t.Fatalf("expected emitted memory context, got %q", gotBlock.Text)
	}
	if !gotDiag.Lanes["magma"].Returned {
		t.Fatalf("expected magma lane diagnostics to be returned, got %#v", gotDiag.Lanes["magma"])
	}
}

func TestRunStreamStoresEvolvingMemory(t *testing.T) {
	t.Parallel()

	provider := &memoryTestProvider{
		chatResponse:   "summary",
		streamResponse: "streamed final",
	}
	store := &recordingMemoryStore{saveCh: make(chan []*memory.MemoryEntry, 1)}
	em := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{
		EmbedFn:   engineTestEmbedFn,
		LLM:       provider,
		Model:     "test-model",
		Store:     store,
		UserID:    7,
		SessionID: "session-1",
	})

	eng := &Engine{
		LLM:            provider,
		MaxSteps:       1,
		EvolvingMemory: em,
		Tools:          tools.NewRegistry(),
	}

	final, err := eng.RunStream(context.Background(), "please remember this important detail", nil)
	if err != nil {
		t.Fatalf("RunStream failed: %v", err)
	}
	if final != "streamed final" {
		t.Fatalf("expected streamed final response, got %q", final)
	}

	select {
	case saved := <-store.saveCh:
		if len(saved) != 1 {
			t.Fatalf("expected one saved memory, got %d", len(saved))
		}
		if saved[0] == nil {
			t.Fatalf("expected saved memory entry")
		}
		if saved[0].Input != "please remember this important detail" {
			t.Fatalf("expected saved input to match prompt, got %q", saved[0].Input)
		}
		if saved[0].Output != "streamed final" {
			t.Fatalf("expected saved output to match final response, got %q", saved[0].Output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for evolving memory save after RunStream")
	}
}

func TestRunWithReMemStoresStructuredFeedback(t *testing.T) {
	t.Parallel()

	provider := &memoryTestProvider{
		chatResponse:   `{"action":"ACT","content":"ready"}`,
		streamResponse: "remem final",
	}
	store := &recordingMemoryStore{saveCh: make(chan []*memory.MemoryEntry, 1)}
	em := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{
		EmbedFn:   engineTestEmbedFn,
		LLM:       provider,
		Store:     store,
		UserID:    7,
		SessionID: "session-remem",
	})

	eng := &Engine{
		LLM:            provider,
		MaxSteps:       1,
		EvolvingMemory: em,
		Tools:          tools.NewRegistry(),
		ReMemEnabled:   true,
		ReMemController: memory.NewReMemController(memory.ReMemConfig{
			LLM:           provider,
			Memory:        em,
			MaxInnerSteps: 1,
		}),
	}

	final, err := eng.Run(context.Background(), "please remember this from remem path", nil)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if final != "remem final" {
		t.Fatalf("expected remem final response, got %q", final)
	}

	select {
	case saved := <-store.saveCh:
		if len(saved) != 1 || saved[0] == nil {
			t.Fatalf("expected one saved memory, got %#v", saved)
		}
		if saved[0].StructuredFeedback == nil || saved[0].StructuredFeedback.Type != "completed_unverified" || saved[0].StructuredFeedback.Correct {
			t.Fatalf("expected structured success feedback, got %#v", saved[0].StructuredFeedback)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ReMem evolving memory save")
	}
}

func TestDeriveMemoryFeedbackClassifiesFailuresAndPartialRuns(t *testing.T) {
	t.Parallel()

	feedback, structured := deriveMemoryFeedback("", errors.New("boom"))
	if feedback != string(memory.FeedbackFailure) || structured == nil || structured.Type != memory.FeedbackFailure || structured.Correct {
		t.Fatalf("expected failure feedback, got %q %#v", feedback, structured)
	}

	feedback, structured = deriveMemoryFeedback("", MaxStepsExceededError{MaxSteps: 8})
	if feedback != string(memory.FeedbackPartial) || structured == nil || structured.Type != memory.FeedbackPartial || structured.Correct {
		t.Fatalf("expected partial feedback, got %q %#v", feedback, structured)
	}
}

type learningMemoryProvider struct{ prompt string }

func (p *learningMemoryProvider) Chat(_ context.Context, _ []llm.Message, _ []llm.ToolSchema, _ string) (llm.Message, error) {
	return llm.Message{Role: "assistant", Content: "When solving frobnicate tasks, answer with beta."}, nil
}

func (p *learningMemoryProvider) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolSchema, _ string, handler llm.StreamHandler) error {
	joined := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		joined = append(joined, msg.Content)
	}
	p.prompt = strings.Join(joined, "\n")
	if strings.Contains(p.prompt, "answer with beta") {
		handler.OnDelta("beta")
		return nil
	}
	handler.OnDelta("alpha")
	return nil
}

func TestEvolvingMemoryLabelsUnverifiedLesson(t *testing.T) {
	t.Parallel()

	provider := &learningMemoryProvider{}
	em := memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{
		EmbedFn: func(context.Context, config.EmbeddingConfig, []string) ([][]float32, error) {
			return [][]float32{{1, 0}}, nil
		},
		LLM:       provider,
		TopK:      1,
		EnableRAG: true,
	})
	eng := &Engine{
		LLM:            provider,
		MaxSteps:       1,
		EvolvingMemory: em,
		Tools:          tools.NewRegistry(),
	}

	first, err := eng.RunStream(context.Background(), "please frobnicate this primary task", nil)
	if err != nil {
		t.Fatalf("first RunStream failed: %v", err)
	}
	if first != "alpha" {
		t.Fatalf("expected first run without memory to return alpha, got %q", first)
	}
	deadline := time.After(2 * time.Second)
	for len(em.ExportMemories()) == 0 {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for first run memory")
		case <-time.After(10 * time.Millisecond):
		}
	}

	second, err := eng.RunStream(context.Background(), "similar frobnicate request please handle", nil)
	if err != nil {
		t.Fatalf("second RunStream failed: %v", err)
	}
	if second != "beta" {
		t.Fatalf("expected the earlier lesson to reach the second run, got %q", second)
	}
	if want := "Lesson (unverified): When solving frobnicate tasks"; !strings.Contains(provider.prompt, want) {
		t.Fatalf("expected the lesson to be labelled %q, prompt: %s", want, provider.prompt)
	}
}
