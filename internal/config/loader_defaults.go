package config

import (
	"os"
	"reflect"
	"strings"
)

const (
	defaultZeroMemTimeoutMs = 10_000
	minimumJevTimeoutMs     = 5_000
)

func applyDefaults(cfg *Config) {
	applyLLMDefaults(cfg)
	applyUnifiedMemoryAliases(cfg)
	applyObservabilityDefaults(cfg)
	applyRuntimeDefaults(cfg)
	applyCodeQADefaults(cfg)
	applyStudioDefaults(cfg)
	applyBeliefDefaults(cfg)
	applyArchaeologyDefaults(cfg)
	applyLexMinifyDefaults(cfg)
	applyCodeQAFallbackDefaults(cfg)
	applyTimeoutAndTokenDefaults(cfg)
	applyEmbeddingAndRerankingDefaults(cfg)
	applyMCPAndDatabaseDefaults(cfg)
	applyAuthAndTransitDefaults(cfg)
	applyMemorySpecialistDefaults(cfg)
	applyZeroMemDefaults(cfg)
	syncUnifiedMemoryConfig(cfg)
}

func applyZeroMemDefaults(cfg *Config) {
	if cfg == nil {
		return
	}
	zero := &cfg.Memory.ZeroMem
	if strings.TrimSpace(zero.Mode) == "" {
		zero.Mode = "off"
	}
	if strings.TrimSpace(zero.Provider) == "" {
		zero.Provider = "typesafe"
	}
	if strings.TrimSpace(zero.APIKey) == "" {
		envKey := "TYPESAFE_API_KEY"
		if strings.EqualFold(strings.TrimSpace(zero.Provider), "vercel") || strings.EqualFold(strings.TrimSpace(zero.Provider), "gateway") {
			envKey = "AI_GATEWAY_API_KEY"
		} else if strings.EqualFold(strings.TrimSpace(zero.Provider), "openrouter") || strings.EqualFold(strings.TrimSpace(zero.Provider), "open-router") {
			envKey = "OPENROUTER_API_KEY"
		}
		zero.APIKey = strings.TrimSpace(os.Getenv(envKey))
	}
	if strings.EqualFold(strings.TrimSpace(zero.Provider), "openrouter") || strings.EqualFold(strings.TrimSpace(zero.Provider), "open-router") {
		if strings.TrimSpace(zero.Model) == "" || strings.EqualFold(strings.TrimSpace(zero.Model), "jev-latest") {
			zero.Model = "~typesafe/jev-latest"
		}
	}
	if zero.TimeoutMs <= 0 {
		zero.TimeoutMs = defaultZeroMemTimeoutMs
	} else if !strings.EqualFold(strings.TrimSpace(zero.Mode), "off") && zero.TimeoutMs < minimumJevTimeoutMs {
		// Early Zero-Mem builds used a 500ms lane budget. That value is too
		// small for cold synchronization followed by remote Jev evaluation,
		// so migrate active/shadow configurations to the current default.
		zero.TimeoutMs = defaultZeroMemTimeoutMs
	}
	if zero.CandidateLimit <= 0 {
		zero.CandidateLimit = 32
	}
	if zero.MaxPairs <= 0 {
		zero.MaxPairs = 8
	}
	if zero.MaxQuestions <= 0 {
		zero.MaxQuestions = 64
	}
	if zero.MaxConcurrent <= 0 {
		zero.MaxConcurrent = 4
	}
	if zero.MaxTextBytes <= 0 {
		zero.MaxTextBytes = 2000
	}
	if zero.MinConfidence <= 0 {
		zero.MinConfidence = 0.55
	}
	if zero.CorrectionConfidence <= 0 {
		zero.CorrectionConfidence = 0.80
	}
	if strings.TrimSpace(zero.QuestionVersion) == "" {
		zero.QuestionVersion = "zeromem-v2"
	}
	if strings.TrimSpace(zero.ThresholdProfile) == "" {
		zero.ThresholdProfile = "phase1-default"
	}
}

// applyMemorySpecialistDefaults assigns the orchestrator to every memory job
// the operator left unset, so each lane has an explicit owner. The orchestrator
// is a sentinel rather than a registry specialist: it resolves to the primary
// llm_client, which is what an unset assignment already did.
func applyMemorySpecialistDefaults(cfg *Config) {
	if cfg == nil {
		return
	}
	specs := &cfg.Memory.Specialists
	if strings.TrimSpace(specs.Evolving) == "" {
		specs.Evolving = DefaultMemorySpecialist
	}
	if strings.TrimSpace(specs.BeliefDistillation) == "" {
		specs.BeliefDistillation = DefaultMemorySpecialist
	}
	if strings.TrimSpace(specs.MagmaConsolidation) == "" {
		specs.MagmaConsolidation = DefaultMemorySpecialist
	}
}

func applyArchaeologyDefaults(cfg *Config) {
	if cfg.Archaeology.Reactor.ConfidenceFloor <= 0 {
		cfg.Archaeology.Reactor.ConfidenceFloor = 0.35
	}
	if cfg.Archaeology.Reactor.ConfidenceDropDelta <= 0 {
		cfg.Archaeology.Reactor.ConfidenceDropDelta = 0.30
	}
	if cfg.Archaeology.Enabled {
		cfg.Archaeology.ArchiveBeforeDelete = true
		cfg.Archaeology.DecisionDistiller = true
		cfg.Archaeology.CausalGroundingRequired = true
	}
}

func applyUnifiedMemoryAliases(cfg *Config) {
	if cfg == nil {
		return
	}
	applyUnifiedMemoryRetrievalDefaults(cfg)
	if !cfg.MemoryConfigured {
		applyDefaultMemorySubsystemCapabilities(cfg)
		return
	}
	if !reflect.ValueOf(cfg.Memory.Evolving).IsZero() {
		cfg.EvolvingMemory = cfg.Memory.Evolving
	}
	if !reflect.ValueOf(cfg.Memory.Belief).IsZero() {
		cfg.BeliefMemory = cfg.Memory.Belief
	}
	if !reflect.ValueOf(cfg.Memory.Magma).IsZero() {
		cfg.Magma = cfg.Memory.Magma
	}
	// Promote nested magma prompt overrides into the unified instructions block
	// when the operator only set the legacy prompt paths.
	if strings.TrimSpace(cfg.Memory.Instructions.MagmaConsolidation) == "" {
		cfg.Memory.Instructions.MagmaConsolidation = strings.TrimSpace(cfg.Magma.Consolidation.Prompts.ConsolidationExtraction)
	}
	if strings.TrimSpace(cfg.Memory.Instructions.MagmaIntentClassification) == "" {
		cfg.Memory.Instructions.MagmaIntentClassification = strings.TrimSpace(cfg.Magma.Consolidation.Prompts.IntentClassification)
	}
	applyMemoryInstructionPrompts(cfg)
	cfg.EvolvingMemory.Enabled = cfg.Memory.Enabled
	cfg.BeliefMemory.Enabled = cfg.Memory.Enabled
	cfg.Magma.Enabled = cfg.Memory.Enabled
}

func syncUnifiedMemoryConfig(cfg *Config) {
	if cfg == nil {
		return
	}
	applyUnifiedMemoryRetrievalDefaults(cfg)
	if cfg.MemoryConfigured {
		cfg.EvolvingMemory.Enabled = cfg.Memory.Enabled
		cfg.BeliefMemory.Enabled = cfg.Memory.Enabled
		cfg.Magma.Enabled = cfg.Memory.Enabled
	}
	applyMemoryInstructionPrompts(cfg)
	cfg.Memory.Evolving = cfg.EvolvingMemory
	cfg.Memory.Belief = cfg.BeliefMemory
	cfg.Memory.Magma = cfg.Magma
}

// applyMemoryInstructionPrompts mirrors unified instruction overrides into the
// MAGMA prompt slots used at runtime.
func applyMemoryInstructionPrompts(cfg *Config) {
	if cfg == nil {
		return
	}
	if instr := strings.TrimSpace(cfg.Memory.Instructions.MagmaConsolidation); instr != "" {
		cfg.Magma.Consolidation.Prompts.ConsolidationExtraction = instr
	}
	if instr := strings.TrimSpace(cfg.Memory.Instructions.MagmaIntentClassification); instr != "" {
		cfg.Magma.Consolidation.Prompts.IntentClassification = instr
	}
}

func applyDefaultMemorySubsystemCapabilities(cfg *Config) {
	if !cfg.EvolvingMemoryConfigured {
		cfg.EvolvingMemory.Enabled = true
		cfg.EvolvingMemory.EnableRAG = true
	}
	if !cfg.BeliefMemoryConfigured {
		cfg.BeliefMemory.Enabled = true
		cfg.BeliefMemory.EnableDistillation = true
		cfg.BeliefMemory.EnableRetrieval = true
		cfg.BeliefMemory.EnableConstraintEnforcement = true
	}
	if !cfg.MagmaConfigured {
		cfg.Magma.Enabled = true
	}
}

func applyUnifiedMemoryRetrievalDefaults(cfg *Config) {
	if cfg.Memory.Retrieval.MaxTokensPerPrompt <= 0 {
		cfg.Memory.Retrieval.MaxTokensPerPrompt = 2200
	}
	if cfg.Memory.Retrieval.TimeoutMs <= 0 {
		cfg.Memory.Retrieval.TimeoutMs = 700
	}
	cfg.Memory.Retrieval.IncludeRecent = true
}

func applyLLMDefaults(cfg *Config) {
	applyLLMEnvDefaults(cfg)
	if cfg.LLMClient.Provider == "" {
		cfg.LLMClient.Provider = defaultLLMProvider(cfg.LLMClient)
	}
	if cfg.LLMClient.OpenAI.BaseURL == "" {
		cfg.LLMClient.OpenAI.BaseURL = OpenAIAPIV1BaseURL
	}
	if cfg.LLMClient.OpenAI.Model == "" {
		cfg.LLMClient.OpenAI.Model = "gpt-5-mini"
	}
	if cfg.LLMClient.OpenAI.API == "" {
		cfg.LLMClient.OpenAI.API = "responses"
	}
	if cfg.LLMClient.Anthropic.Model == "" {
		cfg.LLMClient.Anthropic.Model = "claude-sonnet-4-6"
	}
	if cfg.LLMClient.Anthropic.BaseURL == "" {
		cfg.LLMClient.Anthropic.BaseURL = "https://api.anthropic.com"
	}
	if cfg.LLMClient.Google.Model == "" {
		cfg.LLMClient.Google.Model = "gemini-2.5-pro"
	}
	if cfg.LLMClient.Google.BaseURL == "" {
		cfg.LLMClient.Google.BaseURL = "https://generativelanguage.googleapis.com/"
	}
	applyProviderEndpointDefaults(cfg)
	applyProviderExtraParamDefaults(cfg)
	applySummaryDefaults(cfg)
}

// applyProviderEndpointDefaults points a variant provider's backing sub-config at
// its fixed endpoint (e.g. OpenRouter's Responses URL) when the user has not set
// a custom base URL. Providers whose ProviderDefaults BaseURL matches the
// backend's default or is blank are left as configured.
func applyProviderEndpointDefaults(cfg *Config) {
	pd, ok := ProviderDefaults(cfg.LLMClient.Provider)
	if !ok || pd.BaseURL == "" {
		return
	}
	switch pd.Backend {
	case "anthropic":
		const anthropicDefaultBaseURL = "https://api.anthropic.com"
		if pd.BaseURL != anthropicDefaultBaseURL &&
			(cfg.LLMClient.Anthropic.BaseURL == "" || cfg.LLMClient.Anthropic.BaseURL == anthropicDefaultBaseURL) {
			cfg.LLMClient.Anthropic.BaseURL = pd.BaseURL
		}
	case "openai":
		if pd.BaseURL != OpenAIAPIV1BaseURL &&
			(cfg.LLMClient.OpenAI.BaseURL == "" || cfg.LLMClient.OpenAI.BaseURL == OpenAIAPIV1BaseURL) {
			cfg.LLMClient.OpenAI.BaseURL = pd.BaseURL
		}
	}
}

// applyProviderExtraParamDefaults seeds the active provider's ExtraParams from
// the built-in defaults when the user has not configured any. Providers sharing
// a backend share that sub-config, so the blob is chosen by the active provider.
func applyProviderExtraParamDefaults(cfg *Config) {
	prov := NormalizeProvider(cfg.LLMClient.Provider)
	pd, ok := ProviderDefaults(prov)
	if !ok {
		return
	}
	switch pd.Backend {
	case "anthropic":
		if len(cfg.LLMClient.Anthropic.ExtraParams) == 0 {
			cfg.LLMClient.Anthropic.ExtraParams = DefaultProviderExtraParams(prov)
		}
	case "google":
		if len(cfg.LLMClient.Google.ExtraParams) == 0 {
			cfg.LLMClient.Google.ExtraParams = DefaultProviderExtraParams(prov)
		}
	default: // openai
		if len(cfg.LLMClient.OpenAI.ExtraParams) == 0 {
			cfg.LLMClient.OpenAI.ExtraParams = DefaultProviderExtraParams(prov)
		}
	}
}

func applyLLMEnvDefaults(cfg *Config) {
	if strings.TrimSpace(cfg.LLMClient.OpenAI.APIKey) == "" {
		if NormalizeProvider(cfg.LLMClient.Provider) == "openrouter" {
			cfg.LLMClient.OpenAI.APIKey = firstNonEmpty(
				strings.TrimSpace(os.Getenv("OPEN_ROUTER_API_KEY")),
				strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")),
			)
		}
		if strings.TrimSpace(cfg.LLMClient.OpenAI.APIKey) == "" {
			cfg.LLMClient.OpenAI.APIKey = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
		}
	}
	if strings.TrimSpace(cfg.LLMClient.Anthropic.APIKey) == "" {
		cfg.LLMClient.Anthropic.APIKey = strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
	}
	if strings.TrimSpace(cfg.LLMClient.Google.APIKey) == "" {
		cfg.LLMClient.Google.APIKey = firstNonEmpty(
			strings.TrimSpace(os.Getenv("GOOGLE_LLM_API_KEY")),
			strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")),
		)
	}
}

func defaultLLMProvider(cfg LLMClientConfig) string {
	switch {
	case strings.TrimSpace(cfg.OpenAI.APIKey) != "":
		return "openai"
	case strings.TrimSpace(cfg.Anthropic.APIKey) != "":
		return "anthropic"
	case strings.TrimSpace(cfg.Google.APIKey) != "":
		return "google"
	default:
		return "openai"
	}
}

func applyObservabilityDefaults(cfg *Config) {
	if cfg.Obs.ServiceName == "" {
		cfg.Obs.ServiceName = "manifold"
	}
	if cfg.Obs.Environment == "" {
		cfg.Obs.Environment = "dev"
	}
	if cfg.Obs.Local.MetricsWindowMinutes <= 0 {
		cfg.Obs.Local.MetricsWindowMinutes = 60
	}
	if cfg.Obs.Local.MetricsBucketSeconds <= 0 {
		cfg.Obs.Local.MetricsBucketSeconds = 30
	}
	if cfg.Obs.Local.MaxLogs <= 0 {
		cfg.Obs.Local.MaxLogs = 5000
	}
	if cfg.Obs.Local.MaxTraces <= 0 {
		cfg.Obs.Local.MaxTraces = 1000
	}
	if cfg.Obs.Local.MaxSpansPerTrace <= 0 {
		cfg.Obs.Local.MaxSpansPerTrace = 256
	}
	if cfg.Obs.ClickHouse.MetricsTable == "" {
		cfg.Obs.ClickHouse.MetricsTable = "metrics"
	}
	if cfg.Obs.ClickHouse.TracesTable == "" {
		cfg.Obs.ClickHouse.TracesTable = "traces"
	}
	if cfg.Obs.ClickHouse.LogsTable == "" {
		cfg.Obs.ClickHouse.LogsTable = "logs"
	}
	if cfg.Obs.ClickHouse.TimestampColumn == "" {
		cfg.Obs.ClickHouse.TimestampColumn = "TimeUnix"
	}
	if cfg.Obs.ClickHouse.ValueColumn == "" {
		cfg.Obs.ClickHouse.ValueColumn = "Value"
	}
	if cfg.Obs.ClickHouse.ModelAttributeKey == "" {
		cfg.Obs.ClickHouse.ModelAttributeKey = "llm.model"
	}
	if cfg.Obs.ClickHouse.PromptMetricName == "" {
		cfg.Obs.ClickHouse.PromptMetricName = "llm.prompt_tokens"
	}
	if cfg.Obs.ClickHouse.CompletionMetricName == "" {
		cfg.Obs.ClickHouse.CompletionMetricName = "llm.completion_tokens"
	}
	if cfg.Obs.ClickHouse.LookbackHours <= 0 {
		cfg.Obs.ClickHouse.LookbackHours = 24
	}
	if cfg.Obs.ClickHouse.TimeoutSeconds <= 0 {
		cfg.Obs.ClickHouse.TimeoutSeconds = 5
	}
}

func applyRuntimeDefaults(cfg *Config) {
	if cfg.Web.SearXNGURL == "" {
		cfg.Web.SearXNGURL = "http://localhost:8080"
	}
	ApplyExecDefaults(&cfg.Exec)
	if cfg.OutputTruncateByte <= 0 {
		cfg.OutputTruncateByte = DefaultOutputTruncateBytes
	}
	if cfg.ToolOutputTokenLimit == 0 {
		cfg.ToolOutputTokenLimit = DefaultToolOutputTokenLimit
	}
	applyHarnessDefaults(cfg)
	if cfg.MaxDiscoveredTools <= 0 {
		cfg.MaxDiscoveredTools = 20
	}
	// request_info is always available globally; opting out is a per-specialist
	// decision (SpecialistConfig.RequestInfoEnabled). The global gate is retired,
	// so a stale requestInfoEnabled:false from older configs no longer disables
	// the tool everywhere with no UI left to turn it back on.
	cfg.RequestInfoEnabled = boolPtr(true)
}

func ApplyExecDefaults(execCfg *ExecConfig) {
	if execCfg == nil {
		return
	}
	if execCfg.MaxCommandSeconds <= 0 {
		execCfg.MaxCommandSeconds = 30
	}
	if execCfg.MaxTerminalSessions <= 0 {
		execCfg.MaxTerminalSessions = 8
	}
	if execCfg.MaxTerminalRuntimeSeconds <= 0 {
		execCfg.MaxTerminalRuntimeSeconds = execCfg.MaxCommandSeconds
	}
	if execCfg.TerminalIdleTTLSeconds <= 0 {
		execCfg.TerminalIdleTTLSeconds = 1800
	}
	if execCfg.TerminalOutputBufferBytes <= 0 {
		execCfg.TerminalOutputBufferBytes = 256 * 1024
	}
	if execCfg.Sandbox.FailIfUnavailable == nil {
		execCfg.Sandbox.FailIfUnavailable = boolPtr(true)
	}
	// NormalizeSandboxMode fills the mode/legacy-alias pair without hiding
	// malformed values: validation of the enum and any explicit contradiction
	// happens in validateConfigExec, and runtime lookups fail closed.
	NormalizeSandboxMode(&execCfg.Sandbox)
	if execCfg.Sandbox.Network.Enabled == nil {
		execCfg.Sandbox.Network.Enabled = boolPtr(false)
	}
	if len(execCfg.CommandRules) == 0 {
		execCfg.CommandRules = DefaultExecCommandRules()
	}
}

func DefaultExecCommandRules() []ExecCommandRule {
	commands := []string{"go", "gofmt", "git", "rg", "grep", "ls", "cat", "pwd", "echo", "head", "tail", "wc", "find", "sleep"}
	rules := make([]ExecCommandRule, 0, len(commands))
	for _, command := range commands {
		rules = append(rules, ExecCommandRule{
			ID:            "default:" + command,
			Decision:      "allow",
			Pattern:       []string{command},
			Contexts:      []string{"cli", "terminal"},
			Justification: "default safe command allowlist; execution is still sandboxed and path constrained",
		})
	}
	return rules
}

func boolPtr(v bool) *bool {
	return &v
}

func applyCodeQADefaults(cfg *Config) {
	if cfg.CodeQA.ArtifactDir == "" {
		cfg.CodeQA.ArtifactDir = "codeqa-artifacts"
	}
	if cfg.CodeQA.MaxConcurrentRuns <= 0 {
		cfg.CodeQA.MaxConcurrentRuns = 1
	}
	if cfg.CodeQA.MaxGateParallelism <= 0 {
		cfg.CodeQA.MaxGateParallelism = 2
	}
	if cfg.CodeQA.MaxJudgeParallelism <= 0 {
		cfg.CodeQA.MaxJudgeParallelism = 2
	}
	if cfg.CodeQA.DefaultMaxDiffBytes <= 0 {
		cfg.CodeQA.DefaultMaxDiffBytes = 128 * 1024
	}
	if cfg.CodeQA.DefaultMaxChangedFiles <= 0 {
		cfg.CodeQA.DefaultMaxChangedFiles = 12
	}
	if cfg.CodeQA.AcceptThreshold == 0 {
		cfg.CodeQA.AcceptThreshold = 0.10
	}
	if cfg.CodeQA.MinConfidence == 0 {
		cfg.CodeQA.MinConfidence = 0.70
	}
}

func applyBeliefDefaults(cfg *Config) {
	if cfg.BeliefMemory.MaxBeliefsPerPrompt <= 0 {
		cfg.BeliefMemory.MaxBeliefsPerPrompt = 5
	}
	if cfg.BeliefMemory.MaxEvidencePerBelief <= 0 {
		cfg.BeliefMemory.MaxEvidencePerBelief = 3
	}
	if cfg.BeliefMemory.DefaultConfidence == 0 {
		cfg.BeliefMemory.DefaultConfidence = 0.50
	}
	if cfg.BeliefMemory.PromotionThreshold == 0 {
		cfg.BeliefMemory.PromotionThreshold = 0.80
	}
	applyBeliefMemoryDefaults(cfg)
	if cfg.BeliefMemory.MaxRAGEvidencePerPrompt <= 0 {
		cfg.BeliefMemory.MaxRAGEvidencePerPrompt = 3
	}
	if cfg.BeliefMemory.RAGRetrievalK <= 0 {
		cfg.BeliefMemory.RAGRetrievalK = 8
	}
	if cfg.BeliefMemory.RAGMinScore < 0 {
		cfg.BeliefMemory.RAGMinScore = 0
	}
}

func applyCodeQAFallbackDefaults(cfg *Config) {
	if strings.TrimSpace(cfg.CodeQA.JudgeModel) == "" {
		cfg.CodeQA.JudgeModel = cfg.LLMClient.OpenAI.Model
	}
	if strings.TrimSpace(cfg.CodeQA.ProposerModel) == "" {
		cfg.CodeQA.ProposerModel = cfg.CodeQA.JudgeModel
	}
	if len(cfg.CodeQA.AllowedCommands) == 0 {
		cfg.CodeQA.AllowedCommands = []string{"go", "gofmt", "ruff", "pytest", "python", "prettier", "eslint", "tsc", "npm", "npx", "stylelint", "html-validate", "cargo", "rustfmt"}
	}
	if len(cfg.CodeQA.HighRiskGlobs) == 0 {
		cfg.CodeQA.HighRiskGlobs = []string{"**/auth/**", "**/migrations/**", "**/*crypto*", "**/deploy/**", "**/.github/**"}
	}
	if len(cfg.CodeQA.ForbiddenGlobs) == 0 {
		cfg.CodeQA.ForbiddenGlobs = []string{"**/*.pem", "**/*.key", "**/.env*", "**/node_modules/**", "**/dist/**"}
	}
}

func applyTimeoutAndTokenDefaults(cfg *Config) {
	if cfg.AgentRunTimeoutSeconds < 0 {
		cfg.AgentRunTimeoutSeconds = 0
	}
	if cfg.StreamRunTimeoutSeconds < 0 {
		cfg.StreamRunTimeoutSeconds = 0
	}
	if cfg.WorkflowTimeoutSeconds < 0 {
		cfg.WorkflowTimeoutSeconds = 0
	}
	if cfg.Tokenization.CacheSize <= 0 {
		cfg.Tokenization.CacheSize = 1000
	}
	if cfg.Tokenization.CacheTTLSeconds <= 0 {
		cfg.Tokenization.CacheTTLSeconds = 3600
	}
}

func applyEmbeddingAndRerankingDefaults(cfg *Config) {
	if cfg.Embedding.BaseURL == "" {
		cfg.Embedding.BaseURL = OpenAIAPIBaseURL
	}
	if cfg.Embedding.Model == "" {
		cfg.Embedding.Model = "text-embedding-3-small"
	}
	if strings.TrimSpace(cfg.Embedding.APIKey) == "" {
		cfg.Embedding.APIKey = firstNonEmpty(
			strings.TrimSpace(cfg.LLMClient.OpenAI.APIKey),
			strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		)
	}
	if cfg.Embedding.APIHeader == "" {
		cfg.Embedding.APIHeader = "Authorization"
	}
	if cfg.Embedding.Path == "" {
		cfg.Embedding.Path = "/v1/embeddings"
	}
	if cfg.Embedding.Timeout <= 0 {
		cfg.Embedding.Timeout = 30
	}
	applyMagmaDefaults(cfg)
	if cfg.Embedding.Instructions.Mode == "" {
		cfg.Embedding.Instructions.Mode = "auto"
	} else {
		cfg.Embedding.Instructions.Mode = strings.ToLower(strings.TrimSpace(cfg.Embedding.Instructions.Mode))
	}
	if cfg.Embedding.Instructions.Format == "" {
		cfg.Embedding.Instructions.Format = "qwen"
	} else {
		cfg.Embedding.Instructions.Format = strings.ToLower(strings.TrimSpace(cfg.Embedding.Instructions.Format))
	}
	if cfg.Reranking.APIHeader == "" {
		cfg.Reranking.APIHeader = "Authorization"
	}
	if cfg.Reranking.Path == "" {
		cfg.Reranking.Path = "/v1/rerank"
	}
	if cfg.Reranking.Timeout <= 0 {
		cfg.Reranking.Timeout = 30
	}
	if cfg.ImageTool.BaseURL == "" {
		cfg.ImageTool.BaseURL = OpenAIAPIV1BaseURL
	}
	if cfg.ImageTool.Model == "" {
		cfg.ImageTool.Model = "gpt-5.4-mini"
	}
}

func applyMCPAndDatabaseDefaults(cfg *Config) {
	for i := range cfg.MCP.Servers {
		if cfg.MCP.Servers[i].HTTP.TimeoutSeconds <= 0 {
			cfg.MCP.Servers[i].HTTP.TimeoutSeconds = 30
		}
	}
	if cfg.Databases.Backend == "" {
		if cfg.Databases.DefaultDSN != "" {
			cfg.Databases.Backend = "postgres"
		} else {
			cfg.Databases.Backend = "sqlite"
		}
	} else {
		cfg.Databases.Backend = strings.ToLower(strings.TrimSpace(cfg.Databases.Backend))
	}
	if cfg.Databases.SQLite.BusyTimeoutMs <= 0 {
		cfg.Databases.SQLite.BusyTimeoutMs = 10000
	}
	if cfg.Databases.SQLite.MaxOpenConns <= 0 {
		cfg.Databases.SQLite.MaxOpenConns = 1
	}
	if !cfg.Databases.SQLite.WAL {
		cfg.Databases.SQLite.WAL = true
	}
	if cfg.Databases.SQLite.Vector.ANNMinRows <= 0 {
		cfg.Databases.SQLite.Vector.ANNMinRows = 5000
	}
	if cfg.Databases.SQLite.Vector.ANNRebuildChanges <= 0 {
		cfg.Databases.SQLite.Vector.ANNRebuildChanges = 1000
	}
	if cfg.Databases.SQLite.Vector.NProbe <= 0 {
		cfg.Databases.SQLite.Vector.NProbe = 0.08
	}
	if !cfg.Databases.SQLite.Vector.ANNEnabled {
		cfg.Databases.SQLite.Vector.ANNEnabled = true
	}
	if cfg.Databases.Search.Backend == "" {
		cfg.Databases.Search.Backend = cfg.Databases.Backend
	}
	if cfg.Databases.Vector.Backend == "" {
		cfg.Databases.Vector.Backend = cfg.Databases.Backend
	}
	if cfg.Databases.Graph.Backend == "" {
		cfg.Databases.Graph.Backend = cfg.Databases.Backend
	}
	if cfg.Databases.Chat.Backend == "" {
		cfg.Databases.Chat.Backend = cfg.Databases.Backend
	}
}

func applyAuthAndTransitDefaults(cfg *Config) {
	if strings.TrimSpace(cfg.Auth.Provider) == "" {
		cfg.Auth.Provider = "oidc"
	}
	if strings.TrimSpace(cfg.Auth.RedirectURL) == "" {
		cfg.Auth.RedirectURL = "http://localhost:32180/auth/callback"
	}
	// Transit is a core internal tool set, so it is available without an
	// explicit config entry.
	if !cfg.Transit.Enabled {
		cfg.Transit.Enabled = true
	}
	if cfg.Transit.DefaultSearchLimit <= 0 {
		cfg.Transit.DefaultSearchLimit = 10
	}
	if cfg.Transit.DefaultListLimit <= 0 {
		cfg.Transit.DefaultListLimit = 100
	}
	if cfg.Transit.MaxBatchSize <= 0 {
		cfg.Transit.MaxBatchSize = 100
	}
}

func applyMagmaDefaults(cfg *Config) {
	if cfg.Magma.Consolidation.Model == "" {
		cfg.Magma.Consolidation.Model = "gpt-4o-mini"
	}
	if cfg.Magma.Consolidation.BatchSize <= 0 {
		cfg.Magma.Consolidation.BatchSize = 10
	}
	if cfg.Magma.Consolidation.MaxQueueSize <= 0 {
		cfg.Magma.Consolidation.MaxQueueSize = 1000
	}
	if cfg.Magma.Consolidation.WorkerCount <= 0 {
		cfg.Magma.Consolidation.WorkerCount = 2
	}
	cfg.Magma.Consolidation.Prompts.ConsolidationExtraction = strings.TrimSpace(cfg.Magma.Consolidation.Prompts.ConsolidationExtraction)
	cfg.Magma.Consolidation.Prompts.IntentClassification = strings.TrimSpace(cfg.Magma.Consolidation.Prompts.IntentClassification)
	if cfg.Magma.Graphs.Semantic.TopK <= 0 {
		cfg.Magma.Graphs.Semantic.TopK = 20
	}
	if cfg.Magma.Graphs.Semantic.SimilarityThreshold <= 0 {
		cfg.Magma.Graphs.Semantic.SimilarityThreshold = 0.7
	}
	if cfg.Magma.Graphs.Temporal.DateResolution == "" {
		cfg.Magma.Graphs.Temporal.DateResolution = "auto"
	}
	if cfg.Magma.Graphs.Causal.LLMThreshold <= 0 {
		cfg.Magma.Graphs.Causal.LLMThreshold = 0.8
	}
	if cfg.Magma.Retrieval.DefaultHops <= 0 {
		cfg.Magma.Retrieval.DefaultHops = 2
	}
	if cfg.Magma.Retrieval.DefaultMaxNodes <= 0 {
		cfg.Magma.Retrieval.DefaultMaxNodes = 10
	}
	if cfg.Magma.Retrieval.IntentClassification == "" {
		cfg.Magma.Retrieval.IntentClassification = "hybrid"
	} else {
		cfg.Magma.Retrieval.IntentClassification = strings.ToLower(strings.TrimSpace(cfg.Magma.Retrieval.IntentClassification))
	}
	if cfg.Magma.Retrieval.ContextFormat == "" {
		cfg.Magma.Retrieval.ContextFormat = "structured"
	}
	if cfg.Magma.Lifecycle.PruneIntervalMinutes < 0 {
		cfg.Magma.Lifecycle.PruneIntervalMinutes = 0
	}
	if cfg.Magma.Lifecycle.MaxEdgesPerSourceRel < 0 {
		cfg.Magma.Lifecycle.MaxEdgesPerSourceRel = 0
	}
	if cfg.Magma.Lifecycle.MinSemanticWeight < 0 {
		cfg.Magma.Lifecycle.MinSemanticWeight = 0
	}
	if cfg.Magma.Lifecycle.LowConfidenceThreshold <= 0 {
		cfg.Magma.Lifecycle.LowConfidenceThreshold = 0.6
	}
	if cfg.Archaeology.Enabled {
		cfg.Magma.Lifecycle.ArchiveBeforeDelete = cfg.Archaeology.ArchiveBeforeDelete
		cfg.Magma.Lifecycle.RequireCausalGrounding = cfg.Archaeology.CausalGroundingRequired
	}
}

func applyLexMinifyDefaults(cfg *Config) {
	if cfg == nil {
		return
	}
	// Feature remains off unless enabled. When enabled with Level left unset,
	// prefer the strongest progressive preset so operators only flip one switch.
	if cfg.LexMinify.Enabled && cfg.LexMinify.Level == 0 {
		cfg.LexMinify.Level = RecommendedLexMinifyLevel
	}
	if cfg.LexMinify.Level < 0 {
		cfg.LexMinify.Level = 0
	}
	if cfg.LexMinify.Level > MaxLexMinifyLevel {
		cfg.LexMinify.Level = MaxLexMinifyLevel
	}
	if cfg.LexMinify.CurrentRequestMaxLevel < 0 {
		cfg.LexMinify.CurrentRequestMaxLevel = 0
	}
	if cfg.LexMinify.CurrentRequestMaxLevel > MaxLexMinifyLevel {
		cfg.LexMinify.CurrentRequestMaxLevel = MaxLexMinifyLevel
	}
}

// applyStudioDefaults fills the Studio section so a zero value is usable. The
// GPU is on by default but software adapters are not: an emulated GPU is slower
// than the tuned CPU path, so falling back beats "succeeding" on a rasterizer.
func applyStudioDefaults(cfg *Config) {
	if cfg.Studio.Assets.MaxBytes == 0 {
		cfg.Studio.Assets.MaxBytes = 512 * 1024 * 1024
	}
	if cfg.Studio.Assets.UploadChunkBytes == 0 {
		cfg.Studio.Assets.UploadChunkBytes = 8 * 1024 * 1024
	}
	if len(cfg.Studio.Assets.PeaksResolutions) == 0 {
		cfg.Studio.Assets.PeaksResolutions = []int{256, 2048, 16384}
	}
	if cfg.Studio.Export.DefaultFormat == "" {
		cfg.Studio.Export.DefaultFormat = "wav"
	}
	if cfg.Studio.Limits.MaxConcurrentJobsPerUser == 0 {
		cfg.Studio.Limits.MaxConcurrentJobsPerUser = 2
	}
	if cfg.Studio.Limits.MaxJobSeconds == 0 {
		cfg.Studio.Limits.MaxJobSeconds = 900
	}
	if cfg.Studio.Limits.JobQueueConcurrency == 0 {
		cfg.Studio.Limits.JobQueueConcurrency = 2
	}
	if cfg.Studio.GPU.Enabled == nil {
		enabled := true
		cfg.Studio.GPU.Enabled = &enabled
	}
}
