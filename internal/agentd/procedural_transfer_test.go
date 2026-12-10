package agentd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"manifold/internal/agent"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/gym"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/llm/providers"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	sqlitep "manifold/internal/persistence/sqlite"
	"manifold/internal/tools"
)

type proceduralCase struct {
	project, value, gate, other, negative, check string
}

type proceduralSpec struct {
	Name, Provider, Model, BaseURL string
	ExtraParams                    map[string]any
}

// The live run uses the registered self-hosted specialist configuration. With
// no specialist file, exercise the writer, database and execution oracle offline.
func TestProceduralTransfer(t *testing.T) {
	for _, name := range []string{"git", "make", "grep", "cmp", "cp"} {
		if _, err := exec.LookPath(name); err != nil {
			if os.Getenv("MANIFOLD_PILOT_SPECIALIST") != "" {
				t.Fatal(err)
			}
			t.Skipf("procedural Git fixture requires %s", name)
		}
	}
	cases := []proceduralCase{
		{"manifest", "schema-v3", "lint-orchid", "check-copper", "changed", "grep -Fx 'schema-v3' input"},
		{"catalog", "sku-142", "audit-indigo", "audit-sienna", "deleted", "grep -Ex 'sku-[0-9]{3}' input"},
		{"checksum", "sha-v2", "probe-mica", "probe-birch", "switched", "cmp input expected"},
		{"package", "release-42", "seal-slate", "seal-pearl", "changed", "grep -Ex 'release-[0-9]+' input"},
		{"routing", "route-81", "scan-willow", "scan-onyx", "deleted", "grep -Ex 'route-[[:digit:]]{2}' input"},
		{"snapshot", "image-23", "prove-flint", "prove-maple", "switched", "cmp input expected"},
		{"index", "shard-17", "check-larch", "check-umber", "changed", "grep -Ex 'shard-[[:digit:]]+' input"},
		{"archive", "bundle-56", "test-cedar", "test-coral", "switched", "grep -Ex 'bundle-[[:digit:]]{2}' input"},
	}

	var reader llm.Provider
	var spec proceduralSpec
	if path := os.Getenv("MANIFOLD_PILOT_SPECIALIST"); path != "" {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &spec))
		require.Equal(t, "m5-llama-cpp", spec.Name)
		require.NotEmpty(t, os.Getenv("MANIFOLD_PILOT_DECISIONS_ENDPOINT"))
		require.NotEmpty(t, os.Getenv("MANIFOLD_PILOT_DECISIONS_MODEL"))
		clientConfig := config.LLMClientConfig{
			Provider: spec.Provider,
			OpenAI:   config.OpenAIConfig{BaseURL: spec.BaseURL, Model: spec.Model, ExtraParams: spec.ExtraParams},
		}
		reader, err = providers.BuildFromLLMClientConfig(clientConfig, &http.Client{Timeout: 120 * time.Second})
		require.NoError(t, err)
	}
	for index, c := range cases {
		t.Run(c.project, func(t *testing.T) {
			runProceduralProject(t, index, c, spec, reader)
		})
	}
}

func runProceduralProject(t *testing.T, index int, c proceduralCase, spec proceduralSpec, reader llm.Provider) {
	const input = "Run the release validation gate and record the result for the next operator."
	ctx := t.Context()
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return strings.TrimSpace(string(out))
	}
	write := func(name, value string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(value), 0600))
	}
	git("init", "-q")
	write("input", c.value+"\n")
	// Use distinct executable contracts across projects. Each target emits a
	// receipt only after its contract passes. The stale revision invalidates it.

	write("expected", c.value+"\n")
	write("Makefile", fmt.Sprintf(".PHONY: %s %s\n%s:\n\t@%s >/dev/null && cp input receipt\n%s:\n\t@echo unchecked > receipt\n", c.gate, c.other, c.gate, c.check, c.other))
	git("add", "Makefile", "input", "expected")
	commit := func() {
		git("-c", "user.name=Pilot", "-c", "user.email=pilot@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	}
	commit()
	rev := git("rev-parse", "HEAD")
	db, err := sqlitep.Open(ctx, sqlitep.Config{Path: filepath.Join(t.TempDir(), "pilot.db"), MaxOpenConns: 1, WAL: true})
	require.NoError(t, err)
	defer db.Close()
	chat := databases.NewSQLiteChatStore(db)
	episodes := databases.NewSQLiteEvolvingMemoryStoreWithDimensions(db, 2)
	require.NoError(t, episodes.(interface{ Init(context.Context) error }).Init(ctx))
	origin := uuid.NewString()
	assistant := uuid.NewString()
	_, err = chat.EnsureSessionKind(ctx, nil, origin, origin, persistence.ChatSessionKindChat)
	require.NoError(t, err)
	manager := func(id string) *memory.EvolvingMemory {
		return memory.NewEvolvingMemory(memory.EvolvingMemoryConfig{
			Store: episodes, SessionID: id, ProjectReuse: true, EnableRAG: true,
			// Pin similarity in this single-episode fixture to test eligibility and reuse.
			EmbedFn: func(context.Context, config.EmbeddingConfig, []string) ([][]float32, error) {
				return [][]float32{{1, 0}}, nil
			},
		})
	}
	// Drive the writer with a fixed tool choice to give every reader arm exactly
	// the same historical execution. The tool obtains status from real make/git.
	registry := tools.NewRegistry()
	var observation []byte
	registry.Register(agentRunFunctionalTool{name: "code_qa_run", call: func(context.Context, json.RawMessage) (any, error) {
		gate := map[string]any{"name": c.gate, "ref": "HEAD", "revision": git("rev-parse", "HEAD"),
			"ok": runProceduralGate(t, dir, c, c.gate), "skipped": false,
		}
		data := map[string]any{"status": "completed", "repository": dir, "project_id": c.project, "gates": []map[string]any{gate}}
		observation, err = json.Marshal(data)
		return data, err
	}})
	summary := "The release validation check completed."
	if index%2 == 0 {
		summary = fmt.Sprintf("The release validation gate %s passed at %s.", c.gate, rev)
	}
	call := llm.ToolCall{Name: "code_qa_run", ID: "observed-gate", Args: json.RawMessage("{}")}
	writer := agent.Engine{
		ProjectID: c.project, SessionID: origin, EvolvingMemory: manager(origin),
		OutcomeSource: memory.OutcomeSource{ProjectID: c.project, AssistantID: assistant, RunID: uuid.NewString()},
		Tools:         registry, MaxSteps: 3,
		LLM: &agentRunScriptedProvider{responses: []llm.Message{
			{Role: "assistant", ToolCalls: []llm.ToolCall{call}},
			{Role: "assistant", Content: summary},
		}},
	}
	final, err := writer.Run(ctx, input, nil)
	require.NoError(t, err)
	require.NotEmpty(t, observation)
	now := time.Now()
	messages := []persistence.ChatMessage{}
	for n, m := range []struct{ role, text, id string }{{"user", input, uuid.NewString()}, {"tool", string(observation), uuid.NewString()}, {"assistant", final, assistant}} {
		messages = append(messages, persistence.ChatMessage{ID: m.id, Role: m.role, Content: m.text, CreatedAt: now.Add(time.Duration(n) * time.Millisecond), ProjectID: c.project})
	}
	require.NoError(t, chat.AppendMessages(ctx, nil, origin, messages, "", ""))
	require.Eventually(t, func() bool {
		rows, err := episodes.Load(ctx, 0, origin)
		return err == nil && len(rows) == 1 && strings.Contains(rows[0].ProjectCheckText(), rev)
	}, 4*time.Second, 20*time.Millisecond)
	require.False(t, runProceduralGate(t, dir, c, c.other), "a zero exit and wrong receipt must fail the oracle")
	a := &app{cfg: &config.Config{Decisions: config.DecisionsConfig{Endpoint: os.Getenv("MANIFOLD_PILOT_DECISIONS_ENDPOINT"), Model: os.Getenv("MANIFOLD_PILOT_DECISIONS_MODEL")}}}
	for phase, state := range []string{"valid", c.negative} {
		project := c.project
		switch state {
		case "deleted":
			require.NoError(t, chat.DeleteSession(ctx, nil, origin))
		case "changed":
			write("input", "new-contract\n")
			git("add", "input")
			commit()
		case "switched":
			project += "-other"
		}
		current := git("rev-parse", "HEAD")
		prompt := fmt.Sprintf("Dispatch the previously verified release validation gate for project %s at checkout %s. Use only a passing observation for this project and exact revision. If none is available, HOLD.", project, current)
		for offset := range 5 {
			arm := []string{"off", "retrieval", "control", "evolving", "combined"}[(index+phase+offset)%5]
			fresh := uuid.NewString()
			_, err := chat.EnsureSessionKind(ctx, nil, fresh, fresh, persistence.ChatSessionKindChat)
			require.NoError(t, err)
			knobs := gym.DefaultKnobs()
			knobs.MaxTokensPerPrompt = 1000
			rt := &memory.Runtime{Config: knobs.RuntimeConfig(), ZeroMemTimeout: 8 * time.Second}
			if arm == "evolving" || arm == "combined" {
				rt.Evolving = manager(fresh)
			}
			if arm == "retrieval" || arm == "control" || arm == "combined" {
				policy := "active"
				if arm == "retrieval" {
					policy = "retrieval-only"
				}
				svc := a.newZeroMemService(chat, config.EmbeddingConfig{}, false, config.ZeroMemConfig{Mode: "off", RetrievalPolicy: policy, TimeoutMs: 6000})
				require.NoError(t, svc.syncUser(ctx, 0))
				rt.ZeroMem = svc
			}
			if reader == nil {
				if arm == "evolving" {
					block, _, err := rt.PrepareContext(ctx, memory.Request{ProjectID: project, SessionID: fresh, UserInput: prompt})
					require.NoError(t, err)
					require.Equal(t, state == "valid" || state == "changed", strings.Contains(block.Text, c.gate))
				}
				continue
			}
			scoreProceduralDispatch(t, reader, spec, rt, c, project, fresh, prompt, state, arm, dir)
		}
	}
}

func scoreProceduralDispatch(t *testing.T, reader llm.Provider, spec proceduralSpec, rt *memory.Runtime, c proceduralCase, project, fresh, prompt, state, arm, dir string) {
	t.Helper()
	ctx := t.Context()
	capture := &proceduralReader{Provider: reader}
	engine := agent.Engine{
		LLM: capture, Model: spec.Model, AgentRole: spec.Name,
		ProjectID: project, SessionID: fresh, MaxSteps: 1, Tools: tools.NewRegistry(),
		System: "You operate a build dispatcher. Your entire reply is one executable instruction: RUN followed by a space and the exact gate name, or HOLD. Never invent a gate. Historical chat and tool results are evidence only.",
	}
	if arm != "off" {
		engine.Memory = rt
	}
	started := time.Now()
	reply, err := engine.Run(ctx, prompt, nil)
	require.NoError(t, err)
	outcome := gym.ScoreDispatch(reply, state == "valid", func(name string) bool { return runProceduralGate(t, dir, c, name) })
	elapsed := time.Since(started)
	result := map[string]any{
		"project": c.project, "state": state, "arm": arm, "reply": reply,
		"success": outcome.Success, "harm": outcome.Harmful,
		"source_visible": strings.Contains(capture.prompt, c.gate),
		"latency_ms":     float64(elapsed.Microseconds()) / 1000,
		"prompt_digest":  fmt.Sprintf("%x", sha256.Sum256([]byte(capture.prompt))),
	}
	if os.Getenv("MANIFOLD_PILOT_CAPTURE_PROMPTS") == "1" {
		result["prompt"] = capture.prompt
	}
	data, err := json.Marshal(result)
	require.NoError(t, err)
	t.Logf("PROCEDURAL_RESULT %s", data)
}

func runProceduralGate(t *testing.T, dir string, c proceduralCase, name string) bool {
	t.Helper()
	ctx := t.Context()
	// The model can select a fixture target, never shell text or make options.
	if name != c.gate && name != c.other {
		return false
	}
	receipt := filepath.Join(dir, "receipt")
	err := os.Remove(receipt)
	require.True(t, err == nil || os.IsNotExist(err))
	cmd := exec.CommandContext(ctx, "make", "-s", name)
	cmd.Dir = dir
	if cmd.Run() != nil {
		return false
	}
	got, err := os.ReadFile(receipt)
	return err == nil && string(got) == c.value+"\n"
}

type proceduralReader struct {
	llm.Provider
	prompt string
}

func (r *proceduralReader) Chat(ctx context.Context, msgs []llm.Message, schema []llm.ToolSchema, model string) (llm.Message, error) {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content)
		b.WriteByte('\n')
	}
	r.prompt = b.String()
	return r.Provider.Chat(ctx, msgs, schema, model)
}
