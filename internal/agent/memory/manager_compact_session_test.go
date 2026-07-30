package memory

import (
	"context"
	"testing"
	"time"

	"manifold/internal/llm"
	"manifold/internal/persistence"
)

func TestCompactSessionPlainAndNative(t *testing.T) {
	ctx := context.Background()
	store := newStubChatStore()
	if _, err := store.EnsureSession(ctx, nil, "sess", "Chat"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}
	now := time.Now().UTC()
	if err := store.AppendMessages(ctx, nil, "sess", []persistence.ChatMessage{
		{Role: "user", Content: "hello world enough content here for compaction", CreatedAt: now},
		{Role: "assistant", Content: "assistant reply with enough text content", CreatedAt: now.Add(time.Second)},
	}, "a", "model"); err != nil {
		t.Fatalf("AppendMessages: %v", err)
	}

	t.Run("plain only", func(t *testing.T) {
		manager := NewManager(store, &stubLLM{response: "plain summary"}, Config{
			Enabled:             true,
			SummaryModel:        "stub",
			ReserveBufferTokens: 5,
			ContextWindowTokens: 10_000,
		})
		result, err := manager.CompactSession(ctx, nil, "sess", &stubLLM{response: "unused"}, "stub", SummaryPolicy{})
		if err != nil {
			t.Fatalf("CompactSession: %v", err)
		}
		if result == nil || !result.Triggered {
			t.Fatalf("expected triggered compact result, got %#v", result)
		}
		if result.Mode != "plain" {
			t.Fatalf("expected plain mode, got %q", result.Mode)
		}
		if result.CompactionSupported {
			t.Fatalf("expected compactionSupported=false")
		}
		if result.SummarizedCount != 2 {
			t.Fatalf("expected summarizedCount=2, got %d", result.SummarizedCount)
		}
		if result.SummaryPreview != "plain summary" {
			t.Fatalf("unexpected summary preview %q", result.SummaryPreview)
		}
	})

	// Reset summarized cursor for native path by updating summary empty state.
	if err := store.UpdateSummary(ctx, nil, "sess", "", 0); err != nil {
		t.Fatalf("UpdateSummary reset: %v", err)
	}

	t.Run("native plus plain", func(t *testing.T) {
		compactor := &stubCompactor{item: llm.CompactionItem{EncryptedContent: "enc-native"}}
		// Dual path requires summary LLM for plainSummarize and CompactionProvider for compact.
		// Use a dual provider that implements both Chat and Compact.
		dual := &dualStubProvider{
			chat:      &stubLLM{response: "plain from dual"},
			compactor: compactor,
		}
		manager := NewManager(store, dual, Config{
			Enabled:             true,
			SummaryModel:        "stub",
			ReserveBufferTokens: 5,
			ContextWindowTokens: 10_000,
		})
		result, err := manager.CompactSession(ctx, nil, "sess", dual, "stub", SummaryPolicy{})
		if err != nil {
			t.Fatalf("CompactSession: %v", err)
		}
		if result == nil || !result.Triggered {
			t.Fatalf("expected triggered compact result, got %#v", result)
		}
		if result.Mode != "native+plain" {
			t.Fatalf("expected native+plain mode, got %q", result.Mode)
		}
		if !result.CompactionSupported {
			t.Fatalf("expected compactionSupported=true")
		}
		if compactor.calls == 0 {
			t.Fatalf("expected native Compact call")
		}
		if result.SummaryPreview != "plain from dual" {
			t.Fatalf("expected dual plain preview, got %q", result.SummaryPreview)
		}
	})

	t.Run("nothing left", func(t *testing.T) {
		manager := NewManager(store, &stubLLM{response: "noop"}, Config{
			Enabled:      true,
			SummaryModel: "stub",
		})
		result, err := manager.CompactSession(ctx, nil, "sess", &stubLLM{}, "stub", SummaryPolicy{})
		if err != nil {
			t.Fatalf("CompactSession: %v", err)
		}
		if result.Triggered || !result.NothingToCompact {
			t.Fatalf("expected nothingToCompact, got %#v", result)
		}
	})
}

// dualStubProvider supports both plain summary Chat and native Compaction.
type dualStubProvider struct {
	chat      *stubLLM
	compactor *stubCompactor
}

func (d *dualStubProvider) Chat(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string) (llm.Message, error) {
	return d.chat.Chat(ctx, msgs, tools, model)
}

func (d *dualStubProvider) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string, h llm.StreamHandler) error {
	return d.chat.ChatStream(ctx, msgs, tools, model, h)
}

func (d *dualStubProvider) Compact(ctx context.Context, msgs []llm.Message, model string, previous *llm.CompactionItem) (*llm.CompactionItem, error) {
	return d.compactor.Compact(ctx, msgs, model, previous)
}

func (d *dualStubProvider) SupportsCompaction() bool { return true }
