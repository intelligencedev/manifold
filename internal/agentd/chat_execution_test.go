package agentd

import (
	"context"
	"database/sql"
	mem "manifold/internal/agent/memory"
	"path/filepath"
	"testing"
	"time"

	"manifold/internal/agent"
	"manifold/internal/agent/memory/zeromem"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

type recordingChatEventWriter struct {
	payloads []any
}

func (w *recordingChatEventWriter) Write(payload any) { w.payloads = append(w.payloads, payload) }
func (w *recordingChatEventWriter) WriteText(string)  {}

func TestConfigureCommonStreamCallbacksEmitsDeltaRollback(t *testing.T) {
	t.Parallel()

	// count is what the UI passes to JavaScript string slicing, so it must be
	// the rejected text's length in UTF-16 code units.
	tests := []struct {
		name      string
		rejected  string
		wantCount int
	}{
		{name: "ascii", rejected: "too soon", wantCount: 8},
		{name: "cjk", rejected: "日本語x", wantCount: 4},
		{name: "astral emoji", rejected: "ok 👍", wantCount: 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eng := &agent.Engine{}
			writer := &recordingChatEventWriter{}
			configureCommonStreamCallbacks(eng, writer, false, false)

			if eng.OnStreamRollback == nil {
				t.Fatal("expected OnStreamRollback to be wired")
			}
			eng.OnStreamRollback(tt.rejected)

			if len(writer.payloads) != 1 {
				t.Fatalf("expected one payload, got %#v", writer.payloads)
			}
			payload, ok := writer.payloads[0].(map[string]any)
			if !ok {
				t.Fatalf("expected map payload, got %#v", writer.payloads[0])
			}
			if payload["type"] != "delta_rollback" {
				t.Fatalf("expected delta_rollback event, got %#v", payload)
			}
			if payload["count"] != tt.wantCount {
				t.Fatalf("expected count %d, got %#v", tt.wantCount, payload["count"])
			}
		})
	}
}

func TestBuildChatJSONPayloadIncludesImages(t *testing.T) {
	t.Parallel()

	images := []savedImage{{Name: "image-1.png", MIME: "image/png", URL: "/api/projects/p/files?path=images%2Fimage-1.png"}}
	payload := buildChatJSONPayload("done", images, nil)

	got, ok := payload["images"].([]savedImage)
	if !ok {
		t.Fatalf("expected images in payload, got %#v", payload["images"])
	}
	if len(got) != 1 || got[0].Name != "image-1.png" || got[0].MIME != "image/png" {
		t.Fatalf("unexpected images payload: %#v", got)
	}
}

func TestBuildChatStreamFinalPayloadIncludesDuration(t *testing.T) {
	t.Parallel()

	payload := buildChatStreamFinalPayload("done", 12437)

	if payload["durationMs"] != int64(12437) {
		t.Fatalf("expected durationMs in payload, got %#v", payload)
	}
}

func TestZeroMemAnswerVerificationIsExplicitlyAdvisory(t *testing.T) {
	t.Parallel()
	store := newPromptHandlerChatStore()
	svc := &zeroMemService{
		chat:     store,
		embedder: newZeroMemEmbedder(config.EmbeddingConfig{}),
		selector: answerVerifierSelector{},
		indexes:  map[int64]*zeromem.Index{},
		syncDone: map[int64]chan struct{}{},
	}
	a := &app{zeroMemSvc: svc}
	userID := int64(7)
	payload, ok := a.zeroMemAnswerVerification(context.Background(), true, &userID, "Where do I live?", "Jersey City", []mem.RenderedPassage{{ID: "source", Text: "Jersey City"}})
	if !ok {
		t.Fatal("expected verification payload")
	}
	if payload["type"] != "answer_verification" || payload["advisory"] != true || payload["status"] != "supported" {
		t.Fatalf("unexpected verification payload: %#v", payload)
	}
	a.cfg = &config.Config{}
	local, ok := a.zeroMemAnswerVerification(t.Context(), true, nil, "question", "answer", nil)
	if !ok || local["fallback_reason"] != "no_rendered_evidence" {
		t.Fatalf("desktop verification missing: %v", local)
	}
	if _, ok := a.zeroMemAnswerVerification(context.Background(), false, &userID, "query", "answer", nil); ok {
		t.Fatal("disabled Zero-Mem verification should not emit a payload")
	}
}

func TestChatTurnCollectorResultTextAppendsImageSummary(t *testing.T) {
	t.Parallel()

	collector := &chatTurnCollector{
		savedImages: []savedImage{{Name: "image-1", URL: "/audio/image-1"}},
	}

	result := collector.resultText("base output")
	if result == "base output" {
		t.Fatalf("expected image summary to be appended")
	}
	if want := "Generated images:"; !contains(result, want) {
		t.Fatalf("expected %q in result %q", want, result)
	}
	if want := "/audio/image-1"; !contains(result, want) {
		t.Fatalf("expected %q in result %q", want, result)
	}
}

func TestApplyChatImagePromptPrefersInheritedContext(t *testing.T) {
	t.Parallel()

	runCtx := llm.WithImagePrompt(context.Background(), llm.ImagePromptOptions{Size: "2K"})
	ctx := applyChatImagePrompt(context.Background(), runCtx, chatRunRequest{Image: true, ImageSize: "1K"}, true)

	opts, ok := llm.ImagePromptFromContext(ctx)
	if !ok {
		t.Fatal("expected image prompt options in context")
	}
	if opts.Size != "2K" {
		t.Fatalf("expected inherited image size, got %q", opts.Size)
	}
}

func TestChatStoreModelPrefersOverride(t *testing.T) {
	t.Parallel()

	if got := chatStoreModel(nil, "team:gpt-4.1"); got != "team:gpt-4.1" {
		t.Fatalf("expected override model label, got %q", got)
	}
}

func TestStoreChatTurnWithHistoryKeepsAssistantAfterPrePersistedUser(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := databases.NewSQLiteChatStore(openAgentdTestSQLite(t))
	sessionID := "session-turn-order"
	if _, err := store.EnsureSession(ctx, nil, sessionID, "Turn Order"); err != nil {
		t.Fatalf("EnsureSession: %v", err)
	}

	startedAt := time.Now().UTC().Add(-2 * time.Hour)
	if err := store.AppendMessagesOnce(ctx, nil, sessionID, []persistence.ChatMessage{
		{ID: "user-1", SessionID: sessionID, Role: "user", Content: "first prompt", CreatedAt: startedAt},
	}, "first prompt", ""); err != nil {
		t.Fatalf("AppendMessagesOnce user-1: %v", err)
	}
	if err := store.AppendMessagesOnce(ctx, nil, sessionID, []persistence.ChatMessage{
		{ID: "user-2", SessionID: sessionID, Role: "user", Content: "second prompt", CreatedAt: startedAt.Add(time.Second)},
	}, "second prompt", ""); err != nil {
		t.Fatalf("AppendMessagesOnce user-2: %v", err)
	}

	durationMs := int64(500)
	if err := storeChatTurnWithHistory(ctx, store, chatTurnHistoryRecord{
		SessionID:          sessionID,
		UserMessageID:      "user-1",
		UserContent:        "first prompt",
		TurnMessages:       []llm.Message{{Role: "assistant", Content: "first response"}},
		FinalContent:       "first response",
		AssistantMessageID: "assistant-1",
		DurationMs:         &durationMs,
	}); err != nil {
		t.Fatalf("storeChatTurnWithHistory: %v", err)
	}

	messages, err := store.ListMessages(ctx, nil, sessionID, 0)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	got := make([]string, 0, len(messages))
	for _, message := range messages {
		got = append(got, message.ID)
	}
	want := []string{"user-1", "assistant-1", "user-2"}
	if len(got) != len(want) {
		t.Fatalf("message order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("message order = %v, want %v", got, want)
		}
	}
}

func openAgentdTestSQLite(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlitep.Open(context.Background(), sqlitep.Config{
		Path:          filepath.Join(t.TempDir(), "manifold.db"),
		BusyTimeoutMs: 10000,
		WAL:           true,
		MaxOpenConns:  1,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})())
}

func TestSpeechAudioLinksThroughTheProjectFilesAPI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, project, path string
		want                any
	}{
		{"project", "proj 1", "tmp/tts_a.wav", "/api/projects/proj%201/files?path=tmp%2Ftts_a.wav"},
		{"leading dot", "p", "./tmp/tts_b.wav", "/api/projects/p/files?path=tmp%2Ftts_b.wav"},
		{"no project", "", "tmp/tts_c.wav", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			eng := &agent.Engine{}
			eng.OutcomeSource.ProjectID = tc.project
			writer := &recordingChatEventWriter{}
			configureCommonStreamCallbacks(eng, writer, false, false)
			eng.OnToolWithTitle("text_to_speech", "", nil, []byte(`{"ok":true,"file_path":"`+tc.path+`"}`), "call-1")
			require.Len(t, writer.payloads, 2)
			event := writer.payloads[1].(map[string]any)
			require.Equal(t, "tts_audio", event["type"])
			require.Equal(t, tc.path, event["file_path"])
			require.Equal(t, tc.want, event["url"])
		})
	}
}
