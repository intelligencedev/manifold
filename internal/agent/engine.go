package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"manifold/internal/agent/harness"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/artifact"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
	"manifold/internal/agent/prompts"
	"manifold/internal/agent/skillstate"
	"manifold/internal/browser"
	"manifold/internal/llm"
	"manifold/internal/policy"
	"manifold/internal/tools"
)

// DefaultLexMinifyLevel is the recommended progressive strength when the feature
// is enabled without a custom level (maps to lexminify.L5Aggressive).
// Product engines read config.LexMinify.EngineSettings(); bare Engine{} stays off (0).
const DefaultLexMinifyLevel = 6

type BeliefMagmaSink interface {
	IngestBelief(ctx context.Context, episode belief.Episode, item belief.Belief) (string, error)
}

type RunCheckpointer interface {
	Load(ctx context.Context, key string, target any) (bool, error)
	Save(ctx context.Context, key string, value any) error
}

type Engine struct {
	ChromeBrowser  *browser.Chrome
	SafariSessions *browser.SafariSessions
	OutcomeSource  memory.OutcomeSource
	// ToolSourceMessageID resolves the persisted chat message for a unique call in this run.
	ToolSourceMessageID func(callID string) string
	memoryCandidates    []memory.RenderedPassage
	evidenceMessage     string
	SummaryInstructions prompts.SummaryInstructions
	LLM                 llm.Provider
	Tools               tools.Registry
	MaxSteps            int
	System              string
	// UserPromptContext is inserted into the current user request as dynamic
	// runtime context.
	UserPromptContext string
	Model             string // default model name to pass to provider (used for metrics)
	SessionID         string
	ProjectID         string
	ObjectiveID       string
	UserID            int64
	AgentRole         string
	BeliefStore       belief.Store
	BeliefDistiller   belief.Distiller
	BeliefRetriever   belief.Retriever
	BeliefGraph       belief.Graph
	// BeliefMaxBeliefsPerPrompt bounds belief-memory prompt injection.
	BeliefMaxBeliefsPerPrompt int
	// BeliefPromptTokenBudget bounds the prompt section generated from belief memory.
	BeliefPromptTokenBudget      int
	BeliefRetrievalMinConfidence float64
	BeliefIncludeContradictions  bool
	BeliefPromotionThreshold     float64
	BeliefLifecyclePolicy        belief.PromotionPolicy
	BeliefPolicySink             belief.PolicySink
	BeliefMagmaSink              BeliefMagmaSink
	DecisionStore                decision.Store
	DecisionDistiller            decision.Distiller
	// DecisionService applies decision lifecycle invariants and the
	// deterministic confidence-gated auto-activation policy for distilled
	// candidates. Lifecycle reviews remain deliberate via decision tools.
	DecisionService         *decision.Service
	ArtifactCapture         *artifact.CaptureManager
	BeliefEnforcementPolicy belief.EnforcementPolicy
	PolicyEnforcer          policy.Enforcer
	// MaxToolParallelism controls how many tool calls may run concurrently within a single step.
	// <= 0 means unbounded (default to len(toolCalls)); 1 preserves sequential behavior.
	MaxToolParallelism int
	// ToolOutputTokenLimit bounds each tool result once, when the tool message
	// is created, keeping the head and tail of oversized output. 0 uses
	// budget.DefaultToolOutputTokenLimit; a negative value disables the clip.
	// This is the only place tool results are truncated; downstream budget and
	// provider adapters must not clip them again.
	ToolOutputTokenLimit int
	// MaxRepeatedToolErrors caps consecutive error results for a single tool
	// signature (name+args) within a run before the run aborts. 0 uses the
	// package default; a negative value disables the guard.
	MaxRepeatedToolErrors int
	// HarnessEnabled routes non-streaming runs through the Forge-style guarded loop.
	// It is disabled by default so existing Manifold behavior is preserved.
	HarnessEnabled bool
	// HarnessConfig controls guarded chat/workflow validation when HarnessEnabled is true.
	HarnessConfig harness.RunConfig
	// SkillStateEnabled routes the run through the SKILL.state loop, which
	// replaces the growing transcript with an explicit execution state. It is
	// disabled by default so existing Manifold behavior is preserved.
	SkillStateEnabled bool
	// SkillStateConfig bounds the state-mode loop when SkillStateEnabled is true.
	SkillStateConfig skillstate.RunConfig
	// SkillStateSpec is the immutable skill specification driving state mode.
	// An empty Instructions falls back to System, and empty Actions fall back to
	// the tool registry's schemas.
	SkillStateSpec skillstate.Spec
	// Delegator, when set, is used to execute nested agent calls (e.g., specialists)
	// without routing through tool implementations. This makes agent-to-agent
	// collaboration a core engine capability and enables rich tracing.
	Delegator Delegator
	// TeamDelegator, when set, is used to execute nested team calls without
	// routing through the HTTP delegate_to_team tool.
	TeamDelegator TeamDelegator
	// AgentTracer receives trace events emitted during delegated agent runs.
	AgentTracer AgentTracer
	// AgentDepth tracks nesting depth for trace events (0 for top-level orchestrator).
	AgentDepth int
	// ContextWindowTokens is the approximate context window for Model in tokens.
	// If not set, will be derived using llm.ContextSize.
	ContextWindowTokens int
	// LexMinifyLevel enables deterministic character/word minification of
	// provider-visible message copies just before the LLM call.
	// 0 = off. 1..6 map to progressive levels L0..L5.
	// Product construction sites copy config.LexMinify.EngineSettings()
	// (feature default is fully disabled / level 0).
	// Minification does not mutate permanent conversation history.
	LexMinifyLevel int
	// LexMinifyZones is a bitmask of lexminify.Zone values. Zero means the
	// package default (runtime context + history + tool + assistant + system prompt).
	LexMinifyZones int
	// LexMinifyCurrentMax caps compression strength on [CURRENT REQUEST]
	// when that zone is enabled. Zero uses the package default (L0 only when
	// ZoneCurrentRequest is set, otherwise untouched).
	LexMinifyCurrentMax int
	// Rolling summarization configuration (token-based only)
	SummaryEnabled bool
	// A one-shot skip is shared by copies of the prepared template.
	skipSummary *atomic.Bool
	// SummaryReserveBufferTokens is the number of tokens to reserve for model output
	// (including reasoning tokens). OpenAI recommends ~25,000 for reasoning models.
	// Default: 25000.
	SummaryReserveBufferTokens int
	// MinKeepLastMessages is the minimum number of tail messages to always try to
	// keep in raw form, even if the token budget is small.
	SummaryMinKeepLastMessages int
	// MaxSummaryChunkTokens caps the size of the summary prompt (older
	// conversation) in tokens.
	SummaryMaxSummaryChunkTokens int
	SummaryInputTokenCeiling     int
	SummaryPostCompactionPercent int
	// SummaryCallTimeout bounds best-effort summarization passes. When unset,
	// the engine falls back to the summary runtime default.
	SummaryCallTimeout time.Duration
	// Evolving memory configuration (Search → Synthesis → Evolve)
	Memory                *memory.Runtime         // unified memory coordinator; nil = legacy memory wiring
	DisableMemory         bool                    // per-run override for all coordinated memory lanes
	EvolvingMemory        *memory.EvolvingMemory  // nil = disabled
	ReMemEnabled          bool                    // enable Think-Act-Refine mode
	ReMemController       *memory.ReMemController // nil unless ReMemEnabled
	DisableEvolvingMemory bool                    // per-run override; also disables ReMem
	DisableBeliefMemory   bool                    // per-run override for belief retrieval, distillation, and policy context
	// OnAssistant, if set, is called with each assistant message the provider
	// returns (including those containing tool calls and the final answer).
	OnAssistant func(llm.Message)
	// OnDelta, if set, is called for streaming content deltas (for partial responses)
	OnDelta func(string)
	// OnThoughtSummary, if set, is called for streamed reasoning summaries.
	OnThoughtSummary func(string)
	// OnStreamRollback, if set, is called when the guarded harness rejects an
	// attempt whose delta output was already streamed live. The argument is the
	// trailing text previously sent via OnDelta that must be discarded before
	// the retried (or final) attempt streams; callers measure it in whatever
	// unit their consumer counts in.
	OnStreamRollback func(rejected string)
	// OnTool, if set, is called after each tool execution with tool name, args, result, and tool ID.
	OnTool               func(toolName string, args []byte, result []byte, toolID string)
	OnToolWithTitle      func(toolName string, toolTitle string, args []byte, result []byte, toolID string)
	OnToolStart          func(toolName string, args []byte, toolID string)
	OnToolStartWithTitle func(toolName string, toolTitle string, args []byte, toolID string)
	OnTurnMessage        func(llm.Message)
	OnSummaryTriggered   func(inputTokens, tokenBudget, messageCount, summarizedCount int)
	// OnSkillState, if set, receives the execution state after each accepted
	// state-mode transition, along with the patch that produced it.
	OnSkillState func(SkillStateTransition)
	// OnLLMRequest, if set, receives the exact normalized prompt and tool schemas
	// immediately before a provider call.
	OnLLMRequest func(LLMRequestSnapshot)
	// OnContextMetrics, if set, receives token budget snapshots at key prompt
	// assembly and compaction boundaries.
	OnContextMetrics func(ContextMetrics)
	// OnRenderedEvidence receives only passages retained in each model request.
	OnRenderedEvidence func([]memory.RenderedPassage)
	// OnMemoryContext, if set, is called when memory context is added to the
	// current user prompt.
	OnMemoryContext func(memory.ContextBlock, memory.Diagnostics)
	// OnMemoryEvent, if set, is invoked when the evolving memory system emits
	// Search/Synthesis/Evolve events. Useful for debugging and observability.
	OnMemoryEvent func(*memory.MemoryEvent)
	// Tokenizer provides accurate token counting when available. If nil, the engine
	// falls back to heuristic estimation (chars/4).
	Tokenizer llm.Tokenizer
	// TokenizationFallbackToHeuristic allows falling back to heuristic on tokenization errors.
	TokenizationFallbackToHeuristic bool
	// Checkpointer persists completed model/tool boundaries for resumable runs.
	Checkpointer RunCheckpointer
	// OnInferenceStatus observes what the current model step is doing:
	// waiting, generating, recovering from an output limit, or exhausted.
	OnInferenceStatus func(InferenceStatus)
	// ledgers holds recovery state when the checkpointer cannot overwrite.
	ledgers     map[int]*stepLedger
	toolCallSeq uint64

	toolErrorStreaks  map[string]int
	toolRepeatStreaks map[string]int
	toolArgStreaks    map[string]int
	// toolErrorMu is a pointer (not a value) so Engine remains copyable by
	// value; internal/agentd.cloneEngine shallow-copies *Engine per run, and
	// an embedded sync.Mutex value would trip go vet's copylocks check there.
	toolErrorMu *sync.Mutex
}

// AttachTokenizer wires an accurate tokenizer into the engine when the provider exposes one.
// Providers that support the OpenAI Responses or Anthropic count_tokens endpoints accept an
