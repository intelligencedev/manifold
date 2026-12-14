package config

import "strings"

// DefaultOutputTruncateBytes is the default maximum size for captured tool
// output. 128 KiB preserves useful command and file results without allowing
// an accidental output flood to dominate a run.
const DefaultOutputTruncateBytes = 128 * 1024

// DefaultToolOutputTokenLimit is the default per-result token budget for tool
// output entering conversation history (~40 KB at 4 chars/token).
const DefaultToolOutputTokenLimit = 10_000

// Config is the top-level runtime configuration for the agent.
type Config struct {
	Browser BrowserConfig `yaml:"browser" json:"browser"`
	Workdir string        `yaml:"workdir" json:"workdir"`
	// ConfigPath is the resolved path of the loaded (or destination) config file.
	// It is not read from YAML; Load sets it when resolving candidates.
	ConfigPath string `yaml:"-" json:"-"`
	// ConfigDigest binds the desktop import preview to the bytes validated at launch.
	ConfigDigest [32]byte `yaml:"-" json:"-"`
	// Deprecated: systemPrompt is retained only to read older config files.
	// New orchestrator system instructions should be configured through the
	// persisted orchestrator specialist, and shared prompt blocks should be
	// customized through PromptOverrides.
	SystemPrompt string `yaml:"systemPrompt" json:"systemPrompt"`
	// PromptOverrides replaces selected built-in prompt blocks.
	PromptOverrides PromptOverridesConfig `yaml:"promptOverrides" json:"promptOverrides"`
	// Rolling summarization config: enable and tuning knobs (token-based only)
	SummaryEnabled bool `yaml:"summaryEnabled" json:"summaryEnabled"`
	// Summary configures rolling chat summaries independently from the primary LLM.
	Summary SummaryConfig `yaml:"summary" json:"summary"`
	// SummaryPlainTextContextWindowTokens optionally overrides the context window
	// budget used to trigger plain-text rolling summaries. When 0, runtime code
	// must derive an effective budget from the active target and summary model.
	SummaryPlainTextContextWindowTokens int `yaml:"summaryPlainTextContextWindowTokens" json:"summaryPlainTextContextWindowTokens"`
	// SummaryContextWindowTokens sets the context window size (in tokens) used for
	// chat-memory budgeting and summarization triggering.
	//
	// If 0, agentd will derive this from the configured summary model, but will
	// cap it to a moderate default to avoid sending very large raw chat histories
	// even when the underlying model supports huge context windows.
	SummaryContextWindowTokens int `yaml:"summaryContextWindowTokens" json:"summaryContextWindowTokens"`
	// SummaryReserveBufferTokens is the number of tokens to reserve for model output
	// (including reasoning tokens for reasoning models). OpenAI recommends ~25,000
	// when experimenting with reasoning models. Default: 25000.
	SummaryReserveBufferTokens int `yaml:"summaryReserveBufferTokens" json:"summaryReserveBufferTokens"`
	// SummaryMinKeepLastMessages is the minimum number of recent messages to preserve
	// in raw form, even if the token budget is small. Default: 4.
	SummaryMinKeepLastMessages int `yaml:"summaryMinKeepLastMessages" json:"summaryMinKeepLastMessages"`
	// SummaryMaxKeepLastMessages optionally limits the tail after compaction.
	// The latest user turn and tool dependencies may extend it.
	SummaryMaxKeepLastMessages int `yaml:"summaryMaxKeepLastMessages" json:"summaryMaxKeepLastMessages"`
	// SummaryMaxSummaryChunkTokens caps the size of the summary prompt in tokens.
	SummaryMaxSummaryChunkTokens int `yaml:"summaryMaxSummaryChunkTokens" json:"summaryMaxSummaryChunkTokens"`
	OutputTruncateByte           int `yaml:"outputTruncateBytes" json:"outputTruncateBytes"`
	// ToolOutputTokenLimit is the per-result token budget applied to every tool
	// output exactly once, when the tool message enters conversation history.
	// Oversized results keep their head and tail (see budget.ClipToolOutput).
	// 0 uses DefaultToolOutputTokenLimit; a negative value disables the clip.
	ToolOutputTokenLimit int `yaml:"toolOutputTokenLimit" json:"toolOutputTokenLimit"`
	// Maximum number of reasoning steps the agent can take
	MaxSteps int `yaml:"maxSteps" json:"maxSteps"`
	// MaxToolParallelism controls how many tool calls may run concurrently within a single step.
	// <= 0 means unbounded (run all tools in parallel); 1 forces sequential execution.
	MaxToolParallelism int           `yaml:"maxToolParallelism" json:"maxToolParallelism"`
	Harness            HarnessConfig `yaml:"harness" json:"harness"`
	// SkillState bounds the SKILL.state execution loop for skills that opt in.
	SkillState    SkillStateConfig `yaml:"skillState" json:"skillState"`
	LogPath       string           `yaml:"logPath" json:"logPath"`
	LogLevel      string           `yaml:"logLevel" json:"logLevel"`
	LogPayloads   bool             `yaml:"logPayloads" json:"logPayloads"`
	LogRawPrompts bool             `yaml:"logRawPrompts" json:"logRawPrompts"`
	Exec          ExecConfig       `yaml:"exec" json:"exec"`
	// LLMClient controls which LLM provider to use and holds provider-specific settings.
	LLMClient LLMClientConfig `yaml:"llm_client" json:"llmClient"`
	Obs       ObsConfig       `yaml:"obs" json:"obs"`
	Web       WebConfig       `yaml:"web" json:"web"`
	// Auth configures optional user authentication (OIDC/OAuth2) and RBAC.
	Auth AuthConfig
	// MCP defines Model Context Protocol client configuration. If configured,
	// the application will connect to the listed servers and expose their tools
	// in the agent tool registry.
	MCP MCPConfig
	// Specialists defines additional OpenAI-compatible endpoints/models
	// that can be targeted directly for inference-only requests.
	// Each specialist may have its own base URL, API key, model, optional
	// reasoning effort, and dedicated system instructions. Tools can be
	// disabled per specialist so the request contains no tool schema at all.
	Specialists      []SpecialistConfig `yaml:"specialists" json:"specialists"`
	SpecialistRoutes []SpecialistRoute  `yaml:"routes" json:"routes"`
	// Databases describes pluggable backends for search, vector embeddings,
	// and graph operations. Each backend can be configured independently via
	// YAML or environment variables.
	Databases DBConfig `yaml:"databases" json:"databases"`
	// EnableTools globally enables/disables tool exposure to the main agent.
	EnableTools bool `yaml:"enableTools" json:"enableTools"`
	// RequestInfoEnabled reports whether interactive agents may ask the user for
	// missing information through request_info.
	//
	// Deprecated as a control: Load always forces this on. request_info is
	// enabled globally and opted out per specialist via
	// SpecialistConfig.RequestInfoEnabled. The field remains so existing config
	// files keep parsing and so callers can read the effective state.
	RequestInfoEnabled *bool `yaml:"requestInfoEnabled" json:"requestInfoEnabled"`
	// Top-level allow list of tool names to expose to the main orchestrator agent.
	// If empty or omitted, all registered tools are exposed.
	ToolAllowList []string `yaml:"allowTools" json:"allowTools"`
	// AutoDiscover enables deferred tool discovery. When enabled, allowTools
	// becomes the initial bootstrap set and agents can load more tools mid-run.
	AutoDiscover bool `yaml:"autoDiscover" json:"autoDiscover"`
	// MaxDiscoveredTools caps how many non-bootstrap tools a single run can load
	// when auto-discovery is enabled.
	MaxDiscoveredTools int `yaml:"maxDiscoveredTools" json:"maxDiscoveredTools"`
	// Embedding configures the embedding service endpoint for text embeddings.
	Embedding EmbeddingConfig `yaml:"embedding" json:"embedding"`
	// Reranking configures the optional external reranking service for RAG retrieval.
	Reranking RerankingConfig `yaml:"reranking" json:"reranking"`
	// Magma configures optional multi-graph agentic memory support for RAG.
	Magma MagmaConfig `yaml:"magma" json:"magma"`
	// Archaeology configures decision lineage, artifact capture, and provenance.
	Archaeology ArchaeologyConfig `yaml:"archaeology" json:"archaeology"`
	// Memory coordinates evolving memory, belief memory, and MAGMA behind a
	// single runtime toggle. The legacy top-level memory blocks remain accepted
	// as aliases for compatibility.
	Memory MemoryConfig `yaml:"memory" json:"memory"`
	// MemoryConfigured is set when the YAML contains a top-level memory block.
	MemoryConfigured bool `yaml:"-" json:"-"`
	// EvolvingMemoryConfigured is set when the YAML contains the legacy
	// top-level evolvingMemory block.
	EvolvingMemoryConfigured bool `yaml:"-" json:"-"`
	// BeliefMemoryConfigured is set when the YAML contains the legacy
	// top-level beliefMemory block.
	BeliefMemoryConfigured bool `yaml:"-" json:"-"`
	// MagmaConfigured is set when the YAML contains the legacy top-level magma
	// block.
	MagmaConfigured bool `yaml:"-" json:"-"`
	// ImageTool configures defaults for the describe_image tool.
	ImageTool ImageToolConfig `yaml:"imageTool" json:"imageTool"`
	// EvolvingMemory configures the Search-Synthesis-Evolve memory system.
	EvolvingMemory EvolvingMemoryConfig `yaml:"evolvingMemory" json:"evolvingMemory"`
	// Transit configures the shared durable memory system.
	Transit TransitConfig `yaml:"transit" json:"transit"`
	// BeliefMemory configures shared belief-memory foundations.
	BeliefMemory BeliefMemoryConfig `yaml:"beliefMemory" json:"beliefMemory"`
	Decisions    DecisionsConfig    `yaml:"decisions" json:"decisions"`
	// TTS configures text-to-speech defaults and endpoint.
	TTS TTSConfig `yaml:"tts" json:"tts"`
	// STT configures speech-to-text defaults and endpoint.
	STT STTConfig `yaml:"stt" json:"stt"`
	// AgentRunTimeoutSeconds sets an upper wall-clock bound for a single agent
	// Run() invocation. 0 or negative disables the global timeout (recommended
	// for long-running, tool-bounded workflows where per-tool timeouts and
	// MaxSteps already provide safety).
	AgentRunTimeoutSeconds int `yaml:"agentRunTimeoutSeconds" json:"agentRunTimeoutSeconds"`
	// StreamRunTimeoutSeconds optionally bounds streaming /agent/run style
	// operations. 0 disables.
	StreamRunTimeoutSeconds int `yaml:"streamRunTimeoutSeconds" json:"streamRunTimeoutSeconds"`
	// WorkflowTimeoutSeconds bounds orchestrator workflow execution; 0 disables.
	WorkflowTimeoutSeconds int `yaml:"workflowTimeoutSeconds" json:"workflowTimeoutSeconds"`
	// LexMinify controls deterministic provider-bound lexical minification.
	// The entire feature is disabled by default (enabled: false).
	LexMinify LexMinifyConfig `yaml:"lexMinify" json:"lexMinify"`
	// Projects controls per-user projects service behavior.
	Projects ProjectsConfig `yaml:"projects" json:"projects"`
	// CodeQA configures deterministic and LLM-assisted code quality evaluation.
	CodeQA CodeQAConfig `yaml:"codeQA" json:"codeQA"`
	// Tokenization configures accurate token counting for summarization.
	Tokenization TokenizationConfig `yaml:"tokenization" json:"tokenization"`
	// Models describes model metadata that Manifold cannot infer reliably,
	// most importantly context window sizes for models missing from the
	// built-in table.
	Models ModelsConfig `yaml:"models" json:"models"`
}

// ModelsConfig carries operator-supplied model metadata. Without it, a model
// absent from the built-in table falls back to a conservative 32k window, which
// silently truncates history and can strand an agent in a tool-retry loop.
type ModelsConfig struct {
	// ContextWindows maps a model name to its context window in tokens.
	ContextWindows map[string]int `yaml:"contextWindows" json:"contextWindows"`
	// DefaultContextWindowTokens is the catch-all window for models that are
	// neither listed above nor known to Manifold. 0 keeps the built-in default.
	DefaultContextWindowTokens int `yaml:"defaultContextWindowTokens" json:"defaultContextWindowTokens"`
}

// MemoryConfig is the unified agent-memory configuration. The nested subsystem
// configs preserve their existing shapes while the Enabled flag controls whether
// all coordinated memory lanes are active for new runs.
type MemoryConfig struct {
	Enabled   bool                  `yaml:"enabled" json:"enabled"`
	Retrieval MemoryRetrievalConfig `yaml:"retrieval" json:"retrieval"`
	// ZeroMem configures optional Jev-assisted selection over the independent
	// Zero-Mem evidence lane. Its mode defaults to off.
	ZeroMem ZeroMemConfig `yaml:"zeroMem" json:"zeroMem"`
	// Specialists assigns a named specialist to each memory LLM job. Empty
	// falls back to the primary llm_client. The specialist supplies provider,
	// model, credentials, and (unless overridden below) system instructions.
	Specialists MemorySpecialistsConfig `yaml:"specialists" json:"specialists"`
	// Instructions override the assigned specialist's system instructions for
	// that memory job. Non-empty values always win over specialist.System and
	// over built-in job defaults.
	Instructions MemoryInstructionsConfig `yaml:"instructions" json:"instructions"`
	Evolving     EvolvingMemoryConfig     `yaml:"evolving" json:"evolving"`
	Belief       BeliefMemoryConfig       `yaml:"belief" json:"belief"`
	Magma        MagmaConfig              `yaml:"magma" json:"magma"`
}

// ZeroMemConfig configures the query-time semantic selector. APIKey is never
// returned in configuration JSON; deployments should prefer an environment
// expansion or secret-backed configuration.
type ZeroMemConfig struct {
	RetrievalPolicy      string  `yaml:"retrievalPolicy,omitempty" json:"retrievalPolicy,omitempty"`
	InheritDecisions     bool    `yaml:"-" json:"-"`
	Mode                 string  `yaml:"mode" json:"mode"`
	Provider             string  `yaml:"provider" json:"provider"`
	APIKey               string  `yaml:"apiKey" json:"-"`
	APIKeySecret         string  `yaml:"apiKeySecret" json:"apiKeySecret"`
	BaseURL              string  `yaml:"baseURL" json:"baseURL"`
	Model                string  `yaml:"model" json:"model"`
	TimeoutMs            int     `yaml:"timeoutMs" json:"timeoutMs"`
	MaxRetries           int     `yaml:"maxRetries" json:"maxRetries"`
	CandidateLimit       int     `yaml:"candidateLimit" json:"candidateLimit"`
	MaxPairs             int     `yaml:"maxPairs" json:"maxPairs"`
	MaxQuestions         int     `yaml:"maxQuestions" json:"maxQuestions"`
	MaxConcurrent        int     `yaml:"maxConcurrent" json:"maxConcurrent"`
	MaxTextBytes         int     `yaml:"maxTextBytes" json:"maxTextBytes"`
	MinConfidence        float64 `yaml:"minConfidence" json:"minConfidence"`
	CorrectionConfidence float64 `yaml:"correctionConfidence" json:"correctionConfidence"`
	QuestionVersion      string  `yaml:"questionVersion" json:"questionVersion"`
	ThresholdProfile     string  `yaml:"thresholdProfile" json:"thresholdProfile"`
}

type MemoryRetrievalConfig struct {
	ExcludeUserGraph   bool `yaml:"excludeUserGraph" json:"excludeUserGraph"`
	MaxTokensPerPrompt int  `yaml:"maxTokensPerPrompt" json:"maxTokensPerPrompt"`
	TimeoutMs          int  `yaml:"timeoutMs" json:"timeoutMs"`
	IncludeRecent      bool `yaml:"includeRecent" json:"includeRecent"`
}

// OrchestratorSpecialistName is the reserved name of the main orchestrator
// agent. It is not a registry-backed specialist: jobs assigned to it use the
// orchestrator's own llm_client rather than a dedicated specialist runtime.
const OrchestratorSpecialistName = "orchestrator"

// DefaultMemorySpecialist is the specialist every memory job is assigned when
// the operator has not picked a dedicated one.
const DefaultMemorySpecialist = OrchestratorSpecialistName

// MemorySpecialistsConfig maps each memory LLM job to a specialist name.
// Every field defaults to DefaultMemorySpecialist.
type MemorySpecialistsConfig struct {
	Evolving           string `yaml:"evolving" json:"evolving"`
	BeliefDistillation string `yaml:"beliefDistillation" json:"beliefDistillation"`
	MagmaConsolidation string `yaml:"magmaConsolidation" json:"magmaConsolidation"`
}

// IsOrchestratorSpecialist reports whether name refers to the orchestrator.
func IsOrchestratorSpecialist(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), OrchestratorSpecialistName)
}

// DedicatedMemorySpecialist returns the assigned specialist name only when it
// names a dedicated specialist. The orchestrator (and an unset value) yields
// "", meaning the job runs on the primary llm_client.
func DedicatedMemorySpecialist(name string) string {
	name = strings.TrimSpace(name)
	if IsOrchestratorSpecialist(name) {
		return ""
	}
	return name
}

// MemoryInstructionsConfig holds per-job system instruction overrides.
// When set, these replace the assigned specialist's configured system text
// for that job (by design).
type MemoryInstructionsConfig struct {
	Evolving                  string `yaml:"evolving" json:"evolving"`
	BeliefDistillation        string `yaml:"beliefDistillation" json:"beliefDistillation"`
	MagmaConsolidation        string `yaml:"magmaConsolidation" json:"magmaConsolidation"`
	MagmaIntentClassification string `yaml:"magmaIntentClassification" json:"magmaIntentClassification"`
}

// ArchaeologyConfig controls context-archaeology memory features.
type ArchaeologyConfig struct {
	Enabled                 bool                          `yaml:"enabled" json:"enabled"`
	ArchiveBeforeDelete     bool                          `yaml:"archive_before_delete" json:"archiveBeforeDelete"`
	DecisionDistiller       bool                          `yaml:"decision_distiller" json:"decisionDistiller"`
	CausalGroundingRequired bool                          `yaml:"causal_grounding_required" json:"causalGroundingRequired"`
	Reactor                 ArchaeologyReactorConfig      `yaml:"reactor" json:"reactor"`
	Retrieval               ArchaeologyRetrievalConfig    `yaml:"retrieval" json:"retrieval"`
	AutoActivate            ArchaeologyAutoActivateConfig `yaml:"auto_activate" json:"autoActivate"`
}

// ArchaeologyReactorConfig tunes belief-to-decision stale detection.
type ArchaeologyReactorConfig struct {
	ConfidenceFloor     float64 `yaml:"confidence_floor" json:"confidenceFloor"`
	ConfidenceDropDelta float64 `yaml:"confidence_drop_delta" json:"confidenceDropDelta"`
}

// ArchaeologyRetrievalConfig bounds the deterministic decision lane injected
// into the unified memory prompt context. The lane only activates when
// archaeology is enabled and the session memory toggle is on.
type ArchaeologyRetrievalConfig struct {
	// MaxDecisionsPerPrompt bounds how many decisions are rendered (default 5).
	MaxDecisionsPerPrompt int `yaml:"max_decisions_per_prompt" json:"maxDecisionsPerPrompt"`
	// MaxTokensPerPrompt bounds the rendered decision lane (default 600).
	MaxTokensPerPrompt int `yaml:"max_tokens_per_prompt" json:"maxTokensPerPrompt"`
	// TimeoutMs optionally tightens the decision lane below the shared memory
	// lane timeout. 0 means the shared timeout applies.
	TimeoutMs int `yaml:"timeout_ms" json:"timeoutMs"`
}

// ArchaeologyAutoActivateConfig gates deterministic candidate auto-activation.
// Lifecycle actions (reaffirm, revoke, supersede, stale->active) always stay
// deliberate operator/agent actions via decision_review.
type ArchaeologyAutoActivateConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	// MinConfidence is the auto-activation floor (default 0.85; the LLM
	// distiller caps candidate confidence at 0.90).
	MinConfidence float64 `yaml:"min_confidence" json:"minConfidence"`
	// ConflictSimilarityFloor is the token-overlap similarity at which an
	// active in-scope decision is treated as conflicting (default 0.50).
	ConflictSimilarityFloor float64 `yaml:"conflict_similarity_floor" json:"conflictSimilarityFloor"`
}

// PromptOverridesConfig customizes built-in prompt blocks.
//
// Empty fields use the hard-coded defaults from internal/agent/prompts.
type PromptOverridesConfig struct {
	BaseSystem                string `yaml:"baseSystem" json:"baseSystem"`
	MemoryInstructions        string `yaml:"memoryInstructions" json:"memoryInstructions"`
	ToolDiscoveryInstructions string `yaml:"toolDiscoveryInstructions" json:"toolDiscoveryInstructions"`
	// ToolDiscoveryDirective overrides the per-turn tool-discovery directive
	// appended to the user message when deferred discovery is active.
	ToolDiscoveryDirective     string `yaml:"toolDiscoveryDirective" json:"toolDiscoveryDirective"`
	SkillDiscoveryInstructions string `yaml:"skillDiscoveryInstructions" json:"skillDiscoveryInstructions"`
}

// LexMinifyConfig controls deterministic character/word minification of
// provider-visible LLM message copies. Permanent conversation history is never
// mutated. Zero value disables the feature.
type LexMinifyConfig struct {
	// Enabled master switch. When false, Level/Zones are ignored.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Level is progressive strength 1..6 when enabled (L0Whitespace..L5Aggressive).
	// Loader fills RecommendedLexMinifyLevel when Enabled is true and Level is 0.
	Level int `yaml:"level" json:"level"`
	// Zones is a lexminify.Zone bitmask. 0 means package DefaultZones when active.
	Zones int `yaml:"zones" json:"zones"`
	// CurrentRequestMaxLevel caps compression for [CURRENT REQUEST] when that zone is on.
	// 0 means package default (whitespace-only if ZoneCurrentRequest is enabled).
	CurrentRequestMaxLevel int `yaml:"currentRequestMaxLevel" json:"currentRequestMaxLevel"`
}

// MaxLexMinifyLevel is the highest progressive minification level (L5Aggressive).
const MaxLexMinifyLevel = 6

// RecommendedLexMinifyLevel is applied when the feature is enabled without an explicit level.
const RecommendedLexMinifyLevel = MaxLexMinifyLevel

// EffectiveLevel returns the engine LexMinifyLevel (0 when the feature is disabled).
func (c LexMinifyConfig) EffectiveLevel() int {
	if !c.Enabled {
		return 0
	}
	lvl := c.Level
	if lvl <= 0 {
		return 0
	}
	if lvl > MaxLexMinifyLevel {
		return MaxLexMinifyLevel
	}
	return lvl
}

// EngineSettings returns level/zones/current-max for agent.Engine construction.
func (c LexMinifyConfig) EngineSettings() (level, zones, currentMax int) {
	level = c.EffectiveLevel()
	if level == 0 {
		return 0, 0, 0
	}
	return level, c.Zones, c.CurrentRequestMaxLevel
}

// HarnessConfig controls the optional Forge-style guarded agent loop.
type HarnessConfig struct {
	Enabled           bool                             `yaml:"enabled" json:"enabled"`
	Mode              string                           `yaml:"mode" json:"mode"`
	RescueEnabled     bool                             `yaml:"rescueEnabled" json:"rescueEnabled"`
	MaxRetriesPerStep int                              `yaml:"maxRetriesPerStep" json:"maxRetriesPerStep"`
	MaxToolErrors     int                              `yaml:"maxToolErrors" json:"maxToolErrors"`
	TerminalTools     []string                         `yaml:"terminalTools" json:"terminalTools"`
	RequiredSteps     []string                         `yaml:"requiredSteps" json:"requiredSteps"`
	ToolPrerequisites map[string][]HarnessPrerequisite `yaml:"toolPrerequisites" json:"toolPrerequisites"`
	Compact           HarnessCompactConfig             `yaml:"compact" json:"compact"`
}

// SkillStateConfig controls the SKILL.state execution loop, where an explicit
// mutable execution state replaces the conversation transcript. Skills opt in
// individually via their `execution:` frontmatter; this bounds them at runtime.
type SkillStateConfig struct {
	// Enabled allows skills that declare state mode to use it. When false,
	// such skills fall back to the normal transcript loop.
	Enabled             bool `yaml:"enabled" json:"enabled"`
	MaxSteps            int  `yaml:"maxSteps" json:"maxSteps"`
	MaxRetriesPerStep   int  `yaml:"maxRetriesPerStep" json:"maxRetriesPerStep"`
	MaxStateBytes       int  `yaml:"maxStateBytes" json:"maxStateBytes"`
	MaxPatchBytes       int  `yaml:"maxPatchBytes" json:"maxPatchBytes"`
	MaxObservationBytes int  `yaml:"maxObservationBytes" json:"maxObservationBytes"`
	// Strict promotes advisory patch diagnostics to errors, forcing a retry.
	Strict bool `yaml:"strict" json:"strict"`
}

// HarnessPrerequisite requires one successful tool call before another tool can run.
type HarnessPrerequisite struct {
	Tool     string `yaml:"tool" json:"tool"`
	MatchArg string `yaml:"matchArg" json:"matchArg"`
}

// HarnessCompactConfig reserves config shape for later metadata-aware compaction.
type HarnessCompactConfig struct {
	Enabled         bool      `yaml:"enabled" json:"enabled"`
	KeepRecentSteps int       `yaml:"keepRecentSteps" json:"keepRecentSteps"`
	PhaseThresholds []float64 `yaml:"phaseThresholds" json:"phaseThresholds"`
}

// CodeQAConfig controls the code-quality judge pipeline.
type CodeQAConfig struct {
	Enabled                bool     `yaml:"enabled" json:"enabled"`
	ArtifactDir            string   `yaml:"artifactDir" json:"artifactDir"`
	MaxConcurrentRuns      int      `yaml:"maxConcurrentRuns" json:"maxConcurrentRuns"`
	MaxGateParallelism     int      `yaml:"maxGateParallelism" json:"maxGateParallelism"`
	MaxJudgeParallelism    int      `yaml:"maxJudgeParallelism" json:"maxJudgeParallelism"`
	DefaultMaxDiffBytes    int      `yaml:"defaultMaxDiffBytes" json:"defaultMaxDiffBytes"`
	DefaultMaxChangedFiles int      `yaml:"defaultMaxChangedFiles" json:"defaultMaxChangedFiles"`
	AcceptThreshold        float64  `yaml:"acceptThreshold" json:"acceptThreshold"`
	MinConfidence          float64  `yaml:"minConfidence" json:"minConfidence"`
	JudgeModel             string   `yaml:"judgeModel" json:"judgeModel"`
	ProposerModel          string   `yaml:"proposerModel" json:"proposerModel"`
	AllowedCommands        []string `yaml:"allowedCommands" json:"allowedCommands"`
	HighRiskGlobs          []string `yaml:"highRiskGlobs" json:"highRiskGlobs"`
	ForbiddenGlobs         []string `yaml:"forbiddenGlobs" json:"forbiddenGlobs"`
	AllowAutoApply         bool     `yaml:"allowAutoApply" json:"allowAutoApply"`
	AllowCommitAccepted    bool     `yaml:"allowCommitAccepted" json:"allowCommitAccepted"`
}

// BeliefMemoryConfig controls the shared belief-memory subsystem.
type BeliefMemoryConfig struct {
	Enabled                     bool                           `yaml:"enabled" json:"enabled"`
	EnableDistillation          bool                           `yaml:"enableDistillation" json:"enableDistillation"`
	EnableRetrieval             bool                           `yaml:"enableRetrieval" json:"enableRetrieval"`
	EnableConstraintEnforcement bool                           `yaml:"enableConstraintEnforcement" json:"enableConstraintEnforcement"`
	MaxBeliefsPerPrompt         int                            `yaml:"maxBeliefsPerPrompt" json:"maxBeliefsPerPrompt"`
	MaxEvidencePerBelief        int                            `yaml:"maxEvidencePerBelief" json:"maxEvidencePerBelief"`
	DefaultConfidence           float64                        `yaml:"defaultConfidence" json:"defaultConfidence"`
	PromotionThreshold          float64                        `yaml:"promotionThreshold" json:"promotionThreshold"`
	Distillation                BeliefMemoryDistillationConfig `yaml:"distillation" json:"distillation"`
	Retrieval                   BeliefMemoryRetrievalConfig    `yaml:"retrieval" json:"retrieval"`
	Lifecycle                   BeliefMemoryLifecycleConfig    `yaml:"lifecycle" json:"lifecycle"`
	Enforcement                 BeliefMemoryEnforcementConfig  `yaml:"enforcement" json:"enforcement"`
	// EnableRAGEvidence blends RAG retrieval results into the belief router as a
	// dedicated evidence lane. Hard/soft constraints, approved policies, and
	// scoped beliefs continue to take precedence; RAG hits are surfaced as a
	// clearly delimited untrusted-evidence block in the prompt.
	EnableRAGEvidence       bool    `yaml:"enableRAGEvidence" json:"enableRAGEvidence"`
	MaxRAGEvidencePerPrompt int     `yaml:"maxRAGEvidencePerPrompt" json:"maxRAGEvidencePerPrompt"`
	RAGRetrievalK           int     `yaml:"ragRetrievalK" json:"ragRetrievalK"`
	RAGMinScore             float64 `yaml:"ragMinScore" json:"ragMinScore"`
}

type BeliefMemoryDistillationConfig struct {
	Mode                    string  `yaml:"mode" json:"mode"`
	MaxCandidatesPerEpisode int     `yaml:"maxCandidatesPerEpisode" json:"maxCandidatesPerEpisode"`
	MinCandidateConfidence  float64 `yaml:"minCandidateConfidence" json:"minCandidateConfidence"`
	AutoApplyMinConfidence  float64 `yaml:"autoApplyMinConfidence" json:"autoApplyMinConfidence"`
}

type BeliefMemoryRetrievalConfig struct {
	MinConfidence         float64 `yaml:"minConfidence" json:"minConfidence"`
	MaxTokensPerPrompt    int     `yaml:"maxTokensPerPrompt" json:"maxTokensPerPrompt"`
	IncludeContradictions bool    `yaml:"includeContradictions" json:"includeContradictions"`
}

type BeliefMemoryLifecycleConfig struct {
	MinEvidenceForPromotion     int     `yaml:"minEvidenceForPromotion" json:"minEvidenceForPromotion"`
	MaxEvidenceAgainstPromotion int     `yaml:"maxEvidenceAgainstPromotion" json:"maxEvidenceAgainstPromotion"`
	StaleAfterDays              int     `yaml:"staleAfterDays" json:"staleAfterDays"`
	StaleConfidenceDecay        float64 `yaml:"staleConfidenceDecay" json:"staleConfidenceDecay"`
	AllowOrgPromotion           bool    `yaml:"allowOrgPromotion" json:"allowOrgPromotion"`
}

type BeliefMemoryEnforcementConfig struct {
	AutoEnable                   bool    `yaml:"autoEnable" json:"autoEnable"`
	SoftPolicyThreshold          float64 `yaml:"softPolicyThreshold" json:"softPolicyThreshold"`
	HardConstraintThreshold      float64 `yaml:"hardConstraintThreshold" json:"hardConstraintThreshold"`
	HardConstraintMinEvidenceFor int     `yaml:"hardConstraintMinEvidenceFor" json:"hardConstraintMinEvidenceFor"`
}

// TokenizationConfig controls how tokens are counted for summarization decisions.
type TokenizationConfig struct {
	// Enabled activates accurate token counting using provider APIs when available.
	// When false, falls back to heuristic (chars/4).
	Enabled bool `yaml:"enabled" json:"enabled"`
	// CacheSize is the maximum number of token counts to cache. Default: 1000.
	CacheSize int `yaml:"cacheSize" json:"cacheSize"`
	// CacheTTLSeconds is how long cached token counts remain valid. Default: 3600 (1 hour).
	CacheTTLSeconds int `yaml:"cacheTTLSeconds" json:"cacheTTLSeconds"`
	// FallbackToHeuristic allows falling back to heuristic on tokenization errors.
	// Default: true.
	FallbackToHeuristic bool `yaml:"fallbackToHeuristic" json:"fallbackToHeuristic"`
}

// ProjectsConfig controls project storage and workspace behavior.
type ProjectsConfig struct {
}

// DecisionsConfig selects the default decision model. The endpoint path identifies its protocol.
type DecisionsConfig struct {
	Endpoint string `yaml:"endpoint" json:"endpoint"`
	Model    string `yaml:"model" json:"model"`
}

// TTSConfig holds text-to-speech specific configuration.
type TTSConfig struct {
	// Engine selects the TTS backend for the /tts route: "openai" (default),
	// "supertonic" (a host-side Supertonic sidecar that streams raw PCM16), or
	// "born" (in-process pure-Go Supertonic inference; requires ModelDir).
	Engine string `yaml:"engine" json:"engine"`
	// ModelDir is the local Supertonic model directory (onnx/ + voice_styles/)
	// used by the "born" engine.
	ModelDir string `yaml:"modelDir" json:"modelDir"`
	// BaseURL is the HTTP base for TTS requests. Requests will be POSTed to
	// ${BaseURL}/audio/speech if set, so it should include the provider's
	// version segment (e.g. https://openrouter.ai/api/v1).
	BaseURL string `yaml:"baseURL" json:"baseURL"`
	// APIKeySecret names a NamedSecret holding the Bearer token for BaseURL.
	// The credential is referenced, never inlined, so it stays encrypted at rest
	// instead of sitting in config.yaml. Local sidecars need none; a hosted
	// provider rejects the call without one, and when this is empty a BaseURL on
	// the same host as the orchestrator's provider borrows that provider's key.
	APIKeySecret string `yaml:"apiKeySecret" json:"apiKeySecret"`
	// Model is the default TTS model to use when creating speech.
	Model string `yaml:"model" json:"model"`
	// Voice is the voice name requested from the TTS endpoint. Preset ids
	// (M1-M5, F1-F5) for supertonic/born; whatever roster the backend exposes
	// for openai (e.g. "alloy", or "serena" on a self-hosted server).
	Voice string `yaml:"voice" json:"voice"`
	// Lang is the language code sent with each request (e.g. "en", "ko").
	Lang string `yaml:"lang" json:"lang"`
	// TotalSteps is the diffusion step count, 1-20. Higher is slower and
	// cleaner. Read only by the born engine; OpenAI-compatible backends have no
	// equivalent parameter and ignore it.
	TotalSteps int `yaml:"totalSteps" json:"totalSteps"`
	// Speed is the playback rate multiplier, 0.7-1.6. Born engine only, same as
	// TotalSteps.
	Speed float64 `yaml:"speed" json:"speed"`
	// DefaultEnabled turns voice output on for new chat conversations. Clients
	// read it from GET /tts/settings; each conversation can still be toggled
	// individually.
	DefaultEnabled bool `yaml:"defaultEnabled" json:"defaultEnabled"`
	// StreamChunking selects how a client splits assistant text into speech
	// requests: "sentence" (default) speaks each sentence as it arrives, for the
	// lowest latency; "message" waits for the complete reply and sends it as one
	// request.
	//
	// It exists because backends that generate voice characteristics per request
	// — LM + codec models such as Breeze — drift audibly between sentences under
	// "sentence" chunking, since every request re-derives the voice. A fixed
	// seed does not pin this: such a server may reseed per request regardless.
	// Backends with a fixed voice embedding (supertonic, born) sound identical
	// either way and keep the lower latency.
	StreamChunking string `yaml:"streamChunking" json:"streamChunking"`
	// ExtraParams are merged into the /audio/speech request body on the proxy
	// path. OpenAI's own API takes only input/model/voice/response_format/speed/
	// instructions, but self-hosted OpenAI-compatible servers add their own
	// sampling controls — cfg (classifier-free guidance), seed, temperature,
	// exaggeration. Names and types vary per server, so this is a pass-through
	// map rather than a fixed set of fields. The born engine ignores it: its
	// only knobs are TotalSteps and Speed, and it exposes no seed.
	ExtraParams map[string]any `yaml:"extraParams" json:"extraParams"`
}

// STTConfig holds speech-to-text specific configuration.
type STTConfig struct {
	// APIKeySecret names the credential for an explicitly chosen transcriber.
	APIKeySecret string `yaml:"apiKeySecret" json:"apiKeySecret"`
	// Engine selects the STT backend for /stt: "openai" (default, proxy to an
	// OpenAI-compatible /v1/audio/transcriptions) or "moonshine" (in-process
	// pure-Go Moonshine inference; requires ModelDir).
	Engine string `yaml:"engine" json:"engine"`
	// ModelDir is the local Moonshine model directory (onnx/ + tokenizer.json)
	// used by the "moonshine" engine.
	ModelDir string `yaml:"modelDir" json:"modelDir"`
	// BaseURL is the HTTP base for STT requests. Requests will be POSTed to
	// ${BaseURL}/v1/audio/transcriptions if set.
	BaseURL string `yaml:"baseURL" json:"baseURL"`
	// Model is the default STT model to use when transcribing audio.
	Model string `yaml:"model" json:"model"`
}

type ExecConfig struct {
	BlockBinaries             []string          `yaml:"blockBinaries" json:"blockBinaries"`
	CommandRules              []ExecCommandRule `yaml:"commandRules" json:"commandRules"`
	Sandbox                   ExecSandboxConfig `yaml:"sandbox" json:"sandbox"`
	MaxCommandSeconds         int               `yaml:"maxCommandSeconds" json:"maxCommandSeconds"`
	MaxTerminalSessions       int               `yaml:"maxTerminalSessions" json:"maxTerminalSessions"`
	MaxTerminalRuntimeSeconds int               `yaml:"maxTerminalRuntimeSeconds" json:"maxTerminalRuntimeSeconds"`
	TerminalIdleTTLSeconds    int               `yaml:"terminalIdleTTLSeconds" json:"terminalIdleTTLSeconds"`
	TerminalOutputBufferBytes int               `yaml:"terminalOutputBufferBytes" json:"terminalOutputBufferBytes"`
}

type ExecCommandRule struct {
	ID            string   `yaml:"id,omitempty" json:"id,omitempty"`
	Decision      string   `yaml:"decision" json:"decision"`
	Pattern       []string `yaml:"pattern" json:"pattern"`
	Contexts      []string `yaml:"contexts,omitempty" json:"contexts,omitempty"`
	Justification string   `yaml:"justification,omitempty" json:"justification,omitempty"`
}

type ExecSandboxConfig struct {
	// Mode is the canonical sandbox mode: enforced | permissive | off. It is
	// resolved once at process launch (flag > env > YAML) and is immutable for
	// the process lifetime; changing it requires a restart.
	Mode SandboxMode `yaml:"mode,omitempty" json:"mode,omitempty"`
	// Resolution records the effective mode and where it came from. It is not
	// serialized to YAML; launch code sets it and runtime status reads it.
	Resolution SandboxResolution `yaml:"-" json:"-"`
	// Enabled is the deprecated compatibility alias for Mode. Omitted/true
	// maps to enforced, false maps to permissive. Explicit mode always wins.
	//
	// Deprecated: use Mode.
	Enabled           *bool                    `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	FailIfUnavailable *bool                    `yaml:"failIfUnavailable,omitempty" json:"failIfUnavailable,omitempty"`
	ReadPaths         []string                 `yaml:"readPaths,omitempty" json:"readPaths,omitempty"`
	Network           ExecSandboxNetworkConfig `yaml:"network" json:"network"`
}

type ExecSandboxNetworkConfig struct {
	Enabled        *bool    `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	AllowedDomains []string `yaml:"allowedDomains,omitempty" json:"allowedDomains,omitempty"`
}

// SummaryConfig controls rolling chat summaries and their dedicated LLM client.
type SummaryConfig struct {
	Instructions                 string `yaml:"instructions,omitempty" json:"instructions,omitempty"`
	Enabled                      bool   `yaml:"enabled" json:"enabled"`
	CallTimeoutSeconds           int    `yaml:"callTimeoutSeconds" json:"callTimeoutSeconds"`
	ContextWindowTokens          int    `yaml:"contextWindowTokens" json:"contextWindowTokens"`
	PlainTextContextWindowTokens int    `yaml:"plainTextContextWindowTokens" json:"plainTextContextWindowTokens"`
	ReserveBufferTokens          int    `yaml:"reserveBufferTokens" json:"reserveBufferTokens"`
	MinKeepLastMessages          int    `yaml:"minKeepLastMessages" json:"minKeepLastMessages"`
	MaxKeepLastMessages          int    `yaml:"maxKeepLastMessages" json:"maxKeepLastMessages"`
	MaxSummaryChunkTokens        int    `yaml:"maxSummaryChunkTokens" json:"maxSummaryChunkTokens"`
	InputTokenCeiling            int    `yaml:"inputTokenCeiling,omitempty" json:"inputTokenCeiling,omitempty"`
	PostCompactionPercent        int    `yaml:"postCompactionPercent,omitempty" json:"postCompactionPercent,omitempty"`
	// APIKeySecret names a NamedSecret holding the summary provider's key. When
	// set it is resolved into the active sub-config of LLMClient, so the summary
	// endpoint can use a different provider and credential than chat.
	APIKeySecret string          `yaml:"apiKeySecret" json:"apiKeySecret"`
	LLMClient    LLMClientConfig `yaml:"llm_client" json:"llmClient"`
}

// LLMClientConfig selects the LLM provider and holds provider-specific configs.
type LLMClientConfig struct {
	// Disconnected is set only by the verified desktop profile.
	Disconnected bool            `yaml:"-" json:"-"`
	Provider     string          `yaml:"provider" json:"provider"`
	OpenAI       OpenAIConfig    `yaml:"openai" json:"openai"`
	Anthropic    AnthropicConfig `yaml:"anthropic" json:"anthropic"`
	Google       GoogleConfig    `yaml:"google" json:"google"`
}

type OpenAIConfig struct {
	APIKey         string `yaml:"apiKey" json:"apiKey"`
	Model          string `yaml:"model" json:"model"`
	BaseURL        string `yaml:"baseURL" json:"baseURL"`
	SummaryModel   string `yaml:"summaryModel" json:"summaryModel"`
	SummaryBaseURL string `yaml:"summaryBaseURL" json:"summaryBaseURL"`
	// API selects which OpenAI-compatible API surface to use for chat: "completions" or "responses".
	// Defaults to "responses" if empty.
	API string `yaml:"api" json:"api"`
	// ExtraHeaders are added to every main agent HTTP request.
	ExtraHeaders map[string]string `yaml:"extraHeaders" json:"extraHeaders"`
	// ExtraParams are merged into the chat completions request for the main agent.
	ExtraParams map[string]any `yaml:"extraParams" json:"extraParams"`
	// LogPayloads enables verbose logging of request/response bodies with redaction.
	LogPayloads bool `yaml:"logPayloads" json:"logPayloads"`
	// CodexAccount is an in-memory factory flag for ChatGPT subscription accounts.
	// It enables the Codex backend wire format and is never persisted.
	CodexAccount bool `yaml:"-" json:"-"`
}

// AnthropicConfig holds Anthropic provider settings.
type AnthropicConfig struct {
	APIKey  string `yaml:"apiKey" json:"apiKey"`
	Model   string `yaml:"model" json:"model"`
	BaseURL string `yaml:"baseURL" json:"baseURL"`
	// MaxTokens overrides the per-request max output tokens for Anthropic.
	// When unset (0), Manifold uses a conservative default.
	MaxTokens int64 `yaml:"maxTokens" json:"maxTokens"`
	// ExtraParams are merged into the Anthropic request body.
	ExtraParams map[string]any `yaml:"extraParams" json:"extraParams"`
	// PromptCache enables Anthropic prompt caching via cache_control on supported blocks.
	// When enabled, Manifold will attach ephemeral cache_control directives to
	// selected request parts (system prompt, tool schema, and/or message blocks).
	PromptCache AnthropicPromptCacheConfig `yaml:"promptCache" json:"promptCache"`
	// OAuthMode is an in-memory factory flag for Claude subscription accounts.
	// It is deliberately excluded from persisted user configuration.
	OAuthMode bool `yaml:"-" json:"-"`
}

// AnthropicPromptCacheConfig controls Anthropic prompt caching (cache_control).
//
// Anthropic currently supports ephemeral prompt caching with a fixed TTL value.
// We expose knobs for where Manifold should apply cache_control.
type AnthropicPromptCacheConfig struct {
	// Enabled turns on prompt caching directives in outgoing requests.
	Enabled bool `yaml:"enabled" json:"enabled"`
	// CacheSystem applies cache_control to the final system prompt block.
	CacheSystem bool `yaml:"cacheSystem" json:"cacheSystem"`
	// CacheTools applies cache_control to the final tool definition.
	CacheTools bool `yaml:"cacheTools" json:"cacheTools"`
	// CacheMessages applies cache_control to the latest eligible message text block.
	// This is usually only useful when sending large, stable context content.
	CacheMessages bool `yaml:"cacheMessages" json:"cacheMessages"`
}

// GoogleConfig holds Google Gemini provider settings.
type GoogleConfig struct {
	APIKey       string                   `yaml:"apiKey" json:"apiKey"`
	Model        string                   `yaml:"model" json:"model"`
	BaseURL      string                   `yaml:"baseURL" json:"baseURL"`
	Timeout      int                      `yaml:"timeoutSeconds" json:"timeoutSeconds"`
	ContextCache GoogleContextCacheConfig `yaml:"contextCache" json:"contextCache"`
	ExtraParams  map[string]any           `yaml:"extraParams" json:"extraParams"`
}

// GoogleContextCacheConfig controls Gemini explicit context caching.
type GoogleContextCacheConfig struct {
	Enabled       bool   `yaml:"enabled" json:"enabled"`
	CachedContent string `yaml:"cachedContent" json:"cachedContent"`
	AutoCreate    bool   `yaml:"autoCreate" json:"autoCreate"`
	TTLSeconds    int    `yaml:"ttlSeconds" json:"ttlSeconds"`
	CacheSystem   bool   `yaml:"cacheSystem" json:"cacheSystem"`
	CacheTools    bool   `yaml:"cacheTools" json:"cacheTools"`
	DisplayName   string `yaml:"displayName" json:"displayName"`
}

// SpecialistConfig describes a single specialist agent bound to a specific
// OpenAI-compatible endpoint and model. It can optionally specify a different
// API key and base URL than the default OpenAI config.
type SpecialistConfig struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description" json:"description"`
	Provider    string `yaml:"provider" json:"provider"`
	BaseURL     string `yaml:"baseURL" json:"baseURL"`
	APIKey      string `yaml:"apiKey" json:"apiKey"`
	Model       string `yaml:"model" json:"model"`
	// SummaryContextWindowTokens overrides the summary context window size (in tokens)
	// for this specialist. Zero means use the global fallback.
	SummaryContextWindowTokens int `yaml:"summaryContextWindowTokens" json:"summaryContextWindowTokens"`
	// API, when set, overrides which API surface to use for this specialist: "completions" or "responses".
	API                string `yaml:"api" json:"api"`
	EnableTools        bool   `yaml:"enableTools" json:"enableTools"`
	RequestInfoEnabled *bool  `yaml:"requestInfoEnabled" json:"requestInfoEnabled"`
	// ImageGeneration routes specialist chat requests through provider image generation.
	ImageGeneration bool `yaml:"imageGeneration" json:"imageGeneration"`
	// VideoGeneration routes specialist chat requests through provider video generation.
	VideoGeneration bool `yaml:"videoGeneration" json:"videoGeneration"`
	// AutoDiscover overrides the global auto-discovery setting for this specialist.
	// Nil means inherit the global default.
	AutoDiscover *bool `yaml:"autoDiscover" json:"autoDiscover"`
	// Paused specialists are ignored by the orchestrator and not exposed to tools.
	Paused bool `yaml:"paused" json:"paused"`
	// AllowTools is an optional allow-list of tool names exposed to this specialist.
	// If empty, all tools are exposed (subject to EnableTools). If non-empty, only
	// listed tools will be included in the tool schema and available for dispatch.
	AllowTools      []string          `yaml:"allowTools" json:"allowTools"`
	ReasoningEffort string            `yaml:"reasoningEffort" json:"reasoningEffort"`
	System          string            `yaml:"system" json:"system"`
	ExtraHeaders    map[string]string `yaml:"extraHeaders" json:"extraHeaders"`
	ExtraParams     map[string]any    `yaml:"extraParams" json:"extraParams"`
	// Harness optionally overrides the top-level Forge harness settings for this specialist.
	Harness *HarnessConfig `yaml:"harness,omitempty" json:"harness,omitempty"`
	// SkillState optionally overrides the top-level SKILL.state settings for this specialist.
	SkillState *SkillStateConfig `yaml:"skillState,omitempty" json:"skillState,omitempty"`
}

// SpecialistRoute defines simple pre-dispatch rules. If the user's prompt
// matches any of the contains substrings or regex patterns, the router will
type SpecialistRoute struct {
	Name     string   `yaml:"name" json:"name"`
	Contains []string `yaml:"contains" json:"contains"`
	Regex    []string `yaml:"regex" json:"regex"`
}

func RequestInfoEnabled(enabled *bool) bool {
	return enabled == nil || *enabled
}

type ClickHouseConfig struct {
	DSN                  string `yaml:"dsn" json:"dsn"`
	Database             string `yaml:"database" json:"database"`
	MetricsTable         string `yaml:"metricsTable" json:"metricsTable"`
	TracesTable          string `yaml:"tracesTable" json:"tracesTable"`
	LogsTable            string `yaml:"logsTable" json:"logsTable"`
	TimestampColumn      string `yaml:"timestampColumn" json:"timestampColumn"`
	ValueColumn          string `yaml:"valueColumn" json:"valueColumn"`
	ModelAttributeKey    string `yaml:"modelAttributeKey" json:"modelAttributeKey"`
	PromptMetricName     string `yaml:"promptMetricName" json:"promptMetricName"`
	CompletionMetricName string `yaml:"completionMetricName" json:"completionMetricName"`
	LookbackHours        int    `yaml:"lookbackHours" json:"lookbackHours"`
	TimeoutSeconds       int    `yaml:"timeoutSeconds" json:"timeoutSeconds"`
}

type ObsConfig struct {
	ServiceName    string           `yaml:"serviceName" json:"serviceName"`
	ServiceVersion string           `yaml:"serviceVersion" json:"serviceVersion"`
	Environment    string           `yaml:"environment" json:"environment"`
	OTLP           string           `yaml:"otlp" json:"otlp"`
	Local          LocalObsConfig   `yaml:"local" json:"local"`
	ClickHouse     ClickHouseConfig `yaml:"clickhouse" json:"clickhouse"`
}

type LocalObsConfig struct {
	Enabled              *bool `yaml:"enabled" json:"enabled"`
	MetricsWindowMinutes int   `yaml:"metricsWindowMinutes" json:"metricsWindowMinutes"`
	MetricsBucketSeconds int   `yaml:"metricsBucketSeconds" json:"metricsBucketSeconds"`
	MaxLogs              int   `yaml:"maxLogs" json:"maxLogs"`
	MaxTraces            int   `yaml:"maxTraces" json:"maxTraces"`
	MaxSpansPerTrace     int   `yaml:"maxSpansPerTrace" json:"maxSpansPerTrace"`
}

func (c LocalObsConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

type WebConfig struct {
	SearXNGURL string `yaml:"searXNGURL" json:"searXNGURL"`
}

// AuthConfig holds OAuth2/OIDC and session cookie settings. If Enabled is true,
// the HTTP server will require authentication for protected endpoints.
type AuthConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Provider supports "oidc" (default) and "oauth2".
	Provider string `yaml:"provider" json:"provider"`
	// IssuerURL is the OIDC issuer discovery URL, e.g. https://accounts.google.com
	IssuerURL    string `yaml:"issuerURL" json:"issuerURL"`
	ClientID     string `yaml:"clientID" json:"clientID"`
	ClientSecret string `yaml:"clientSecret" json:"clientSecret"`
	RedirectURL  string `yaml:"redirectURL" json:"redirectURL"`
	// AllowedDomains restricts sign-in to specific email domains; empty allows any.
	AllowedDomains []string `yaml:"allowedDomains" json:"allowedDomains"`
	// CookieName is the name of the auth session cookie; default "sio_session".
	CookieName string `yaml:"cookieName" json:"cookieName"`
	// CookieSecure sets the Secure attribute on cookies. Set true in production (HTTPS).
	CookieSecure bool `yaml:"cookieSecure" json:"cookieSecure"`
	// CookieDomain optionally scopes the cookie domain; empty leaves default host-only.
	CookieDomain string `yaml:"cookieDomain" json:"cookieDomain"`
	// StateTTLSeconds bounds the lifetime of the OAuth state/PKCE cookies.
	StateTTLSeconds int `yaml:"stateTTLSeconds" json:"stateTTLSeconds"`
	// SessionTTLHours controls how long a server-side session remains valid.
	SessionTTLHours int `yaml:"sessionTTLHours" json:"sessionTTLHours"`
	// OAuth2 provides additional configuration when Provider=="oauth2".
	OAuth2 OAuth2Config `yaml:"oauth2" json:"oauth2"`
	// OIDC provides additional configuration when Provider=="oidc".
	OIDC OIDCConfig `yaml:"oidc" json:"oidc"`
}

// OAuth2Config contains the endpoints and mapping hints required for plain OAuth2 providers.
type OAuth2Config struct {
	AuthURL             string   `yaml:"authURL" json:"authURL"`
	TokenURL            string   `yaml:"tokenURL" json:"tokenURL"`
	UserInfoURL         string   `yaml:"userInfoURL" json:"userInfoURL"`
	LogoutURL           string   `yaml:"logoutURL" json:"logoutURL"`
	LogoutRedirectParam string   `yaml:"logoutRedirectParam" json:"logoutRedirectParam"`
	Scopes              []string `yaml:"scopes" json:"scopes"`
	ProviderName        string   `yaml:"providerName" json:"providerName"`
	DefaultRoles        []string `yaml:"defaultRoles" json:"defaultRoles"`
	EmailField          string   `yaml:"emailField" json:"emailField"`
	NameField           string   `yaml:"nameField" json:"nameField"`
	PictureField        string   `yaml:"pictureField" json:"pictureField"`
	SubjectField        string   `yaml:"subjectField" json:"subjectField"`
	RolesField          string   `yaml:"rolesField" json:"rolesField"`
	DisablePKCE         bool     `yaml:"disablePKCE" json:"disablePKCE"` // Disable PKCE for providers that don't support it well
}

// OIDCConfig contains optional provider-specific controls for OIDC providers.
type OIDCConfig struct {
	Scopes              []string        `yaml:"scopes" json:"scopes"`
	ResponseMode        string          `yaml:"responseMode" json:"responseMode"`
	TokenAuthStyle      string          `yaml:"tokenAuthStyle" json:"tokenAuthStyle"`
	ProviderName        string          `yaml:"providerName" json:"providerName"`
	LogoutURL           string          `yaml:"logoutURL" json:"logoutURL"`
	LogoutRedirectParam string          `yaml:"logoutRedirectParam" json:"logoutRedirectParam"`
	Apple               AppleOIDCConfig `yaml:"apple" json:"apple"`
}

// AppleOIDCConfig configures Sign in with Apple client-secret JWT generation.
type AppleOIDCConfig struct {
	TeamID               string `yaml:"teamID" json:"teamID"`
	KeyID                string `yaml:"keyID" json:"keyID"`
	PrivateKeyPath       string `yaml:"privateKeyPath" json:"privateKeyPath"`
	PrivateKey           string `yaml:"privateKey" json:"privateKey"`
	ClientSecretTTLHours int    `yaml:"clientSecretTTLHours" json:"clientSecretTTLHours"`
}

// DBConfig contains sub-config for each pluggable database backend.
