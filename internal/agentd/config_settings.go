package agentd

import (
	"errors"
	"fmt"
	"manifold/internal/llm/budget"
	"manifold/internal/persistence/databases"
	"path/filepath"
	"strings"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/magma"
	"manifold/internal/agent/prompts"
	"manifold/internal/config"
)

func currentAgentdSettings(cfg *config.Config) agentdSettings {
	settings := currentSummaryAgentdSettings(cfg)
	projectPrimaryLLMAgentdSettings(&settings, cfg)
	projectPromptAgentdSettings(&settings, cfg, cfg.Exec.Sandbox.EffectiveMode())
	projectEmbeddingAgentdSettings(&settings, cfg)
	projectRerankAgentdSettings(&settings, cfg)
	projectRuntimeAgentdSettings(&settings, cfg)
	projectOpsAgentdSettings(&settings, cfg)
	projectDatabaseAgentdSettings(&settings, cfg)
	return settings
}

func projectPrimaryLLMAgentdSettings(settings *agentdSettings, cfg *config.Config) {
	settings.LLMProvider = strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider))
	settings.LLMModel = resolveLLMClientModel(cfg.LLMClient)
	settings.LLMAPIKey = cfg.LLMClient.ActiveAPIKey()
	settings.LLMBaseURL = cfg.LLMClient.ActiveBaseURL()
	settings.MemoryEnabled = cfg.Memory.Enabled
	projectLexMinify(settings, cfg)
}
func projectLexMinify(settings *agentdSettings, cfg *config.Config) {
	settings.LexMinifyEnabled = cfg.LexMinify.Enabled
	settings.LexMinifyLevel = cfg.LexMinify.Level
	settings.LexMinifyZones = cfg.LexMinify.Zones
	settings.LexMinifyCurrentRequestMaxLevel = cfg.LexMinify.CurrentRequestMaxLevel
}

func currentSummaryAgentdSettings(cfg *config.Config) agentdSettings {
	contextWindow := firstPositiveInt(cfg.Summary.ContextWindowTokens, cfg.SummaryContextWindowTokens)
	reserveTokens := firstPositiveInt(cfg.Summary.ReserveBufferTokens, cfg.SummaryReserveBufferTokens)
	return agentdSettings{
		OpenAISummaryModel:                  cfg.Summary.LLMClient.OpenAI.Model,
		OpenAISummaryURL:                    cfg.Summary.LLMClient.OpenAI.BaseURL,
		SummaryProvider:                     cfg.Summary.LLMClient.Provider,
		SummaryModel:                        resolveLLMClientModel(cfg.Summary.LLMClient),
		SummaryURL:                          cfg.Summary.LLMClient.ActiveBaseURL(),
		SummaryAPIKeySecret:                 cfg.Summary.APIKeySecret,
		SummaryEnabled:                      cfg.Summary.Enabled || cfg.SummaryEnabled,
		SummaryContextWindowTokens:          contextWindow,
		SummaryPlainTextContextWindowTokens: firstPositiveInt(cfg.Summary.PlainTextContextWindowTokens, cfg.SummaryPlainTextContextWindowTokens),
		SummaryReserveBufferTokens:          reserveTokens,
		SummaryMinKeepLastMessages:          firstPositiveInt(cfg.Summary.MinKeepLastMessages, cfg.SummaryMinKeepLastMessages),
		SummaryMaxKeepLastMessages:          firstPositiveInt(cfg.Summary.MaxKeepLastMessages, cfg.SummaryMaxKeepLastMessages),
		SummaryMaxSummaryChunkTokens:        firstPositiveInt(cfg.Summary.MaxSummaryChunkTokens, cfg.SummaryMaxSummaryChunkTokens),
		SummaryCallTimeoutSeconds:           cfg.Summary.CallTimeoutSeconds,
		SummaryTokenBudget:                  effectiveSummaryTokenBudget(contextWindow, reserveTokens, cfg.Summary.InputTokenCeiling),
		SummaryInputTokenCeiling:            cfg.Summary.InputTokenCeiling,
		SummaryPostCompactionPercent:        cfg.Summary.PostCompactionPercent,
		RequestInfoEnabled:                  config.RequestInfoEnabled(cfg.RequestInfoEnabled),
	}
}

func projectPromptAgentdSettings(settings *agentdSettings, cfg *config.Config, mode config.SandboxMode) {
	settings.PromptBaseSystem = prompts.BasePromptForMode(cfg.PromptOverrides.BaseSystem, mode)
	settings.SummaryInstructions = cfg.Summary.Instructions
	settings.PromptMemoryInstructions = cfg.PromptOverrides.MemoryInstructions
	settings.PromptToolDiscoveryInstructions = cfg.PromptOverrides.ToolDiscoveryInstructions
	settings.PromptToolDiscoveryDirective = cfg.PromptOverrides.ToolDiscoveryDirective
	settings.PromptSkillDiscoveryInstructions = cfg.PromptOverrides.SkillDiscoveryInstructions

	builtin := prompts.DefaultInstructionBlocks()
	settings.PromptDefaults = promptDefaults{
		SummaryInstructions:        prompts.DefaultSummaryInstructions,
		BaseSystem:                 prompts.BasePromptForMode(builtin.BaseSystem, mode),
		MemoryInstructions:         builtin.MemoryInstructions,
		ToolDiscoveryInstructions:  builtin.ToolDiscoveryInstructions,
		ToolDiscoveryDirective:     builtin.ToolDiscoveryDirective,
		SkillDiscoveryInstructions: builtin.SkillDiscoveryInstructions,
	}
	settings.MemoryPromptDefaults = memoryPromptDefaults{
		Evolving: memory.DefaultReMemSystemPrompt(),
		// Rendered with the configured cap so the shown text matches what runs.
		BeliefDistillation:        belief.DefaultSystemPrompt(cfg.BeliefMemory.Distillation.MaxCandidatesPerEpisode),
		MagmaConsolidation:        magma.DefaultConsolidationSystemPrompt(),
		MagmaIntentClassification: magma.DefaultIntentSystemPrompt(),
	}
}

func projectEmbeddingAgentdSettings(settings *agentdSettings, cfg *config.Config) {
	settings.EmbedBaseURL = cfg.Embedding.BaseURL
	settings.EmbedModel = cfg.Embedding.Model
	settings.EmbedAPIKey = cfg.Embedding.APIKey
	settings.EmbedAPIKeySecret = cfg.Embedding.APIKeySecret
	settings.EmbedAPIHeader = cfg.Embedding.APIHeader
	settings.EmbedAPIHeaders = cfg.Embedding.Headers
	settings.EmbedPath = cfg.Embedding.Path
	settings.EmbedInstructionMode = cfg.Embedding.Instructions.Mode
	settings.EmbedInstructionFormat = cfg.Embedding.Instructions.Format
	settings.EmbedDefaultQueryInstruction = cfg.Embedding.Instructions.DefaultQuery
	settings.EmbedRAGQueryInstruction = cfg.Embedding.Instructions.RAGQuery
	settings.EmbedEvolvingMemoryQueryInstruction = cfg.Embedding.Instructions.EvolvingMemoryQuery
	settings.EmbedTransitQueryInstruction = cfg.Embedding.Instructions.TransitQuery
}

func projectRerankAgentdSettings(settings *agentdSettings, cfg *config.Config) {
	settings.RerankEnabled = cfg.Reranking.Enabled
	settings.RerankBaseURL = cfg.Reranking.BaseURL
	settings.RerankModel = cfg.Reranking.Model
	settings.RerankInstruction = cfg.Reranking.Instruction
	settings.RerankAPIKey = cfg.Reranking.APIKey
	settings.RerankAPIHeader = cfg.Reranking.APIHeader
	settings.RerankAPIHeaders = cfg.Reranking.Headers
	settings.RerankPath = cfg.Reranking.Path
}

func projectRuntimeAgentdSettings(settings *agentdSettings, cfg *config.Config) {
	settings.AgentRunTimeoutSeconds = cfg.AgentRunTimeoutSeconds
	settings.StreamRunTimeoutSeconds = cfg.StreamRunTimeoutSeconds
	settings.WorkflowTimeoutSeconds = cfg.WorkflowTimeoutSeconds
	settings.BlockBinaries = strings.Join(cfg.Exec.BlockBinaries, ",")
	settings.CommandRules = append([]config.ExecCommandRule(nil), cfg.Exec.CommandRules...)
	// SandboxMode is the resolved launch mode: read-only status. The deprecated
	// SandboxEnabled alias is derived from it so old UIs show a consistent pair.
	settings.SandboxMode = string(cfg.Exec.Sandbox.EffectiveMode())
	settings.SandboxModeEffective = string(cfg.Exec.Sandbox.EffectiveMode())
	settings.SandboxModeSource = string(cfg.Exec.Sandbox.Resolution.Source)
	settings.SandboxEnabled = cfg.Exec.Sandbox.EffectiveMode().LegacyEnabled()
	settings.SandboxFailIfUnavailable = cfg.Exec.Sandbox.FailIfUnavailable
	settings.SandboxReadPaths = append([]string{}, cfg.Exec.Sandbox.ReadPaths...)
	settings.SandboxNetworkEnabled = cfg.Exec.Sandbox.Network.Enabled
	settings.SandboxNetworkAllowedDomains = append([]string{}, cfg.Exec.Sandbox.Network.AllowedDomains...)
	settings.MaxCommandSeconds = cfg.Exec.MaxCommandSeconds
	settings.OutputTruncateBytes = cfg.OutputTruncateByte
	settings.ToolOutputTokenLimit = cfg.ToolOutputTokenLimit
	settings.MaxTerminalSessions = cfg.Exec.MaxTerminalSessions
	settings.MaxTerminalRuntimeSeconds = cfg.Exec.MaxTerminalRuntimeSeconds
	settings.TerminalIdleTTLSeconds = cfg.Exec.TerminalIdleTTLSeconds
	settings.TerminalOutputBufferBytes = cfg.Exec.TerminalOutputBufferBytes
}
func projectOpsAgentdSettings(settings *agentdSettings, cfg *config.Config) {
	settings.OTELServiceName = cfg.Obs.ServiceName
	settings.ServiceVersion = cfg.Obs.ServiceVersion
	settings.Environment = cfg.Obs.Environment
	settings.OTLPEndpoint = cfg.Obs.OTLP
	settings.LogPath = cfg.LogPath
	settings.LogLevel = cfg.LogLevel
	settings.WebSearXNGURL = cfg.Web.SearXNGURL
}

func projectDatabaseAgentdSettings(settings *agentdSettings, cfg *config.Config) {
	settings.DatabaseURL = cfg.Databases.DefaultDSN
	settings.SearchBackend = cfg.Databases.Search.Backend
	settings.SearchDSN = cfg.Databases.Search.DSN
	settings.SearchIndex = cfg.Databases.Search.Index
	settings.VectorBackend = cfg.Databases.Vector.Backend
	settings.VectorDSN = cfg.Databases.Vector.DSN
	settings.VectorIndex = cfg.Databases.Vector.Index
	settings.VectorDims = cfg.Databases.Vector.Dimensions
	settings.VectorMetric = cfg.Databases.Vector.Metric
	settings.GraphBackend = cfg.Databases.Graph.Backend
	settings.GraphDSN = cfg.Databases.Graph.DSN
}

func firstPositiveInt(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func effectiveSummaryTokenBudget(contextWindow, reserveTokens, ceiling int) int {
	if contextWindow <= 0 {
		contextWindow = 32_000
	}
	if reserveTokens <= 0 {
		reserveTokens = 25_000
	}
	return budget.UsableInput(contextWindow, reserveTokens, ceiling)
}

func normalizeAgentdSettings(settings agentdSettings) agentdSettings {
	settings.WebSearXNGURL = strings.TrimSpace(settings.WebSearXNGURL)
	settings.DatabaseURL = strings.TrimSpace(settings.DatabaseURL)

	settings.BlockBinaries = strings.TrimSpace(settings.BlockBinaries)
	if settings.SummaryPostCompactionPercent < 0 || settings.SummaryPostCompactionPercent >= 100 {
		settings.SummaryPostCompactionPercent = 0
	}
	if strings.TrimSpace(settings.EmbedInstructionMode) == "" {
		settings.EmbedInstructionMode = "auto"
	} else {
		settings.EmbedInstructionMode = strings.ToLower(strings.TrimSpace(settings.EmbedInstructionMode))
	}
	if strings.TrimSpace(settings.EmbedInstructionFormat) == "" {
		settings.EmbedInstructionFormat = "qwen"
	} else {
		settings.EmbedInstructionFormat = strings.ToLower(strings.TrimSpace(settings.EmbedInstructionFormat))
	}
	if strings.TrimSpace(settings.RerankAPIHeader) == "" {
		settings.RerankAPIHeader = "Authorization"
	}
	if strings.TrimSpace(settings.RerankPath) == "" {
		settings.RerankPath = "/v1/rerank"
	}

	return settings
}

func applySummaryModel(cfg *config.Config, model string) {
	cfg.Summary.LLMClient.SetActiveModel(model)
}

func applyAgentdSettings(cfg *config.Config, settings agentdSettings) error {
	settings = normalizeAgentdSettings(settings)
	if err := validateEmbeddingInstructionSettings(settings); err != nil {
		return err
	}
	if err := validateSandboxModeSettings(settings); err != nil {
		return err
	}
	if settings.RerankEnabled && strings.TrimSpace(settings.RerankBaseURL) == "" {
		return fmt.Errorf("rerankBaseUrl is required when rerankEnabled is true")
	}

	if err := validateDatabaseSettings(cfg, settings); err != nil {
		return err
	}

	if err := applyPrimaryLLMSettings(cfg, settings); err != nil {
		return err
	}
	applySummarySettings(cfg, settings)
	applyLexMinifySettings(cfg, settings)
	applyPromptOverrideSettings(cfg, settings)
	applyEmbeddingSettings(cfg, settings)
	applyRerankSettings(cfg, settings)
	applyTimeoutSettings(cfg, settings)
	if err := applyExecSettings(cfg, settings); err != nil {
		return err
	}
	applyObservabilitySettings(cfg, settings)
	applyLogSettings(cfg, settings)
	applyWebSettings(cfg, settings)
	applyDatabaseSettings(cfg, settings)
	return nil
}

func applyPromptOverrideSettings(cfg *config.Config, settings agentdSettings) {
	builtin := prompts.DefaultInstructionBlocks()
	cfg.PromptOverrides.BaseSystem = prompts.BasePromptOverride(settings.PromptBaseSystem)
	cfg.PromptOverrides.MemoryInstructions = discardRedundantPromptOverride(settings.PromptMemoryInstructions, builtin.MemoryInstructions)
	cfg.PromptOverrides.ToolDiscoveryInstructions = discardRedundantPromptOverride(settings.PromptToolDiscoveryInstructions, builtin.ToolDiscoveryInstructions)
	cfg.PromptOverrides.ToolDiscoveryDirective = discardRedundantPromptOverride(settings.PromptToolDiscoveryDirective, builtin.ToolDiscoveryDirective)
	cfg.PromptOverrides.SkillDiscoveryInstructions = discardRedundantPromptOverride(settings.PromptSkillDiscoveryInstructions, builtin.SkillDiscoveryInstructions)
}

// discardRedundantPromptOverride stores an override only when it actually
// differs from the built-in block. The settings UI seeds each textarea with the
// default so operators can read it, and saving an untouched form must not pin
// that text: a pinned copy would stop tracking prompt improvements shipped in
// later Manifold releases.
func discardRedundantPromptOverride(submitted, builtin string) string {
	if strings.TrimSpace(submitted) == strings.TrimSpace(builtin) {
		return ""
	}
	return submitted
}

func applySummarySettings(cfg *config.Config, settings agentdSettings) {
	if settings.SummaryProvider != "" {
		cfg.Summary.LLMClient.Provider = settings.SummaryProvider
	}
	if settings.SummaryModel != "" {
		applySummaryModel(cfg, settings.SummaryModel)
	} else if settings.OpenAISummaryModel != "" {
		applySummaryModel(cfg, settings.OpenAISummaryModel)
	}
	if settings.SummaryURL != "" {
		cfg.Summary.LLMClient.SetActiveBaseURL(settings.SummaryURL)
	} else if settings.OpenAISummaryURL != "" {
		cfg.Summary.LLMClient.OpenAI.BaseURL = settings.OpenAISummaryURL
	}
	// The picker is authoritative, including "None", which falls back to the
	// credential inherited from the primary provider. The caller resolves the
	// secret into the live client config.
	cfg.Summary.APIKeySecret = strings.TrimSpace(settings.SummaryAPIKeySecret)
	cfg.SummaryEnabled = settings.SummaryEnabled
	cfg.Summary.Enabled = settings.SummaryEnabled
	cfg.SummaryContextWindowTokens = settings.SummaryContextWindowTokens
	cfg.Summary.ContextWindowTokens = settings.SummaryContextWindowTokens
	cfg.Summary.InputTokenCeiling = max(0, settings.SummaryInputTokenCeiling)
	cfg.Summary.PostCompactionPercent = settings.SummaryPostCompactionPercent
	cfg.SummaryPlainTextContextWindowTokens = settings.SummaryPlainTextContextWindowTokens
	cfg.Summary.PlainTextContextWindowTokens = settings.SummaryPlainTextContextWindowTokens
	cfg.SummaryReserveBufferTokens = settings.SummaryReserveBufferTokens
	cfg.Summary.ReserveBufferTokens = settings.SummaryReserveBufferTokens
	cfg.SummaryMinKeepLastMessages = settings.SummaryMinKeepLastMessages
	cfg.Summary.MinKeepLastMessages = settings.SummaryMinKeepLastMessages
	cfg.SummaryMaxKeepLastMessages = settings.SummaryMaxKeepLastMessages
	cfg.Summary.MaxKeepLastMessages = settings.SummaryMaxKeepLastMessages
	cfg.SummaryMaxSummaryChunkTokens = settings.SummaryMaxSummaryChunkTokens
	cfg.Summary.MaxSummaryChunkTokens = settings.SummaryMaxSummaryChunkTokens
	cfg.Summary.CallTimeoutSeconds = settings.SummaryCallTimeoutSeconds
}

func applyEmbeddingSettings(cfg *config.Config, settings agentdSettings) {
	if settings.EmbedBaseURL != "" {
		cfg.Embedding.BaseURL = settings.EmbedBaseURL
	}
	if settings.EmbedModel != "" {
		cfg.Embedding.Model = settings.EmbedModel
	}
	// The picker is authoritative, including its "None" option, so an empty
	// value clears the reference rather than being ignored like a blank text
	// field. The caller re-resolves the secret so the running config keeps a
	// usable key; the inline value is only cleared on the persisted side.
	cfg.Embedding.APIKeySecret = strings.TrimSpace(settings.EmbedAPIKeySecret)
	if settings.EmbedAPIKey != "" && cfg.Embedding.APIKeySecret == "" {
		cfg.Embedding.APIKey = settings.EmbedAPIKey
	}
	if settings.EmbedAPIHeader != "" {
		cfg.Embedding.APIHeader = settings.EmbedAPIHeader
	}
	if settings.EmbedAPIHeaders != nil {
		cfg.Embedding.Headers = settings.EmbedAPIHeaders
	}
	if settings.EmbedPath != "" {
		cfg.Embedding.Path = settings.EmbedPath
	}
	if settings.EmbedInstructionMode != "" {
		cfg.Embedding.Instructions.Mode = settings.EmbedInstructionMode
	}
	if settings.EmbedInstructionFormat != "" {
		cfg.Embedding.Instructions.Format = settings.EmbedInstructionFormat
	}
	cfg.Embedding.Instructions.DefaultQuery = settings.EmbedDefaultQueryInstruction
	cfg.Embedding.Instructions.RAGQuery = settings.EmbedRAGQueryInstruction
	cfg.Embedding.Instructions.EvolvingMemoryQuery = settings.EmbedEvolvingMemoryQueryInstruction
	cfg.Embedding.Instructions.TransitQuery = settings.EmbedTransitQueryInstruction
}

func applyRerankSettings(cfg *config.Config, settings agentdSettings) {
	cfg.Reranking.Enabled = settings.RerankEnabled
	if settings.RerankBaseURL != "" {
		cfg.Reranking.BaseURL = settings.RerankBaseURL
	}
	if settings.RerankModel != "" {
		cfg.Reranking.Model = settings.RerankModel
	}
	cfg.Reranking.Instruction = settings.RerankInstruction
	if settings.RerankAPIKey != "" {
		cfg.Reranking.APIKey = settings.RerankAPIKey
	}
	if settings.RerankAPIHeader != "" {
		cfg.Reranking.APIHeader = settings.RerankAPIHeader
	}
	if settings.RerankAPIHeaders != nil {
		cfg.Reranking.Headers = settings.RerankAPIHeaders
	}
	if settings.RerankPath != "" {
		cfg.Reranking.Path = settings.RerankPath
	}
}

func applyTimeoutSettings(cfg *config.Config, settings agentdSettings) {
	if settings.AgentRunTimeoutSeconds != 0 {
		cfg.AgentRunTimeoutSeconds = settings.AgentRunTimeoutSeconds
	}
	if settings.StreamRunTimeoutSeconds != 0 {
		cfg.StreamRunTimeoutSeconds = settings.StreamRunTimeoutSeconds
	}
	if settings.WorkflowTimeoutSeconds != 0 {
		cfg.WorkflowTimeoutSeconds = settings.WorkflowTimeoutSeconds
	}
}

func applyExecSettings(cfg *config.Config, settings agentdSettings) error {
	if settings.BlockBinaries != "" {
		binaries, err := parseBlockBinaries(settings.BlockBinaries)
		if err != nil {
			return err
		}
		cfg.Exec.BlockBinaries = binaries
	}
	if settings.CommandRules != nil {
		if err := validateCommandRulesSettings(settings.CommandRules); err != nil {
			return err
		}
		cfg.Exec.CommandRules = append([]config.ExecCommandRule(nil), settings.CommandRules...)
	}
	// The running sandbox mode is resolved once at launch (flag > env > YAML)
	// and is immutable for the process lifetime: a settings write must not
	// change what the running sandbox does. SandboxEnabled/SandboxMode are
	// reported for visibility only and never applied here. The next-start mode
	// a focused save requests via SandboxModePending is persisted to
	// config.yaml by applyExecSettingsYAML and applies on the next launch.
	if settings.SandboxFailIfUnavailable != nil {
		cfg.Exec.Sandbox.FailIfUnavailable = boolPtr(*settings.SandboxFailIfUnavailable)
	}
	if settings.SandboxReadPaths != nil {
		cfg.Exec.Sandbox.ReadPaths = append([]string(nil), settings.SandboxReadPaths...)
	}
	if settings.SandboxNetworkEnabled != nil {
		cfg.Exec.Sandbox.Network.Enabled = boolPtr(*settings.SandboxNetworkEnabled)
	}
	if settings.SandboxNetworkAllowedDomains != nil {
		cfg.Exec.Sandbox.Network.AllowedDomains = append([]string(nil), settings.SandboxNetworkAllowedDomains...)
	}
	if settings.MaxCommandSeconds != 0 {
		cfg.Exec.MaxCommandSeconds = settings.MaxCommandSeconds
	}
	if settings.OutputTruncateBytes != 0 {
		cfg.OutputTruncateByte = settings.OutputTruncateBytes
	}
	if settings.ToolOutputTokenLimit != 0 {
		cfg.ToolOutputTokenLimit = settings.ToolOutputTokenLimit
	}
	if settings.MaxTerminalSessions != 0 {
		cfg.Exec.MaxTerminalSessions = settings.MaxTerminalSessions
	}
	if settings.MaxTerminalRuntimeSeconds != 0 {
		cfg.Exec.MaxTerminalRuntimeSeconds = settings.MaxTerminalRuntimeSeconds
	}
	if settings.TerminalIdleTTLSeconds != 0 {
		cfg.Exec.TerminalIdleTTLSeconds = settings.TerminalIdleTTLSeconds
	}
	if settings.TerminalOutputBufferBytes != 0 {
		cfg.Exec.TerminalOutputBufferBytes = settings.TerminalOutputBufferBytes
	}
	return nil
}

func applyObservabilitySettings(cfg *config.Config, settings agentdSettings) {
	if settings.OTELServiceName != "" {
		cfg.Obs.ServiceName = settings.OTELServiceName
	}
	if settings.ServiceVersion != "" {
		cfg.Obs.ServiceVersion = settings.ServiceVersion
	}
	if settings.Environment != "" {
		cfg.Obs.Environment = settings.Environment
	}
	if settings.OTLPEndpoint != "" {
		cfg.Obs.OTLP = settings.OTLPEndpoint
	}
}

func applyLogSettings(cfg *config.Config, settings agentdSettings) {
	if settings.LogPath != "" {
		cfg.LogPath = settings.LogPath
	}
	if settings.LogLevel != "" {
		cfg.LogLevel = settings.LogLevel
	}
}

func applyWebSettings(cfg *config.Config, settings agentdSettings) {
	if settings.WebSearXNGURL != "" {
		cfg.Web.SearXNGURL = settings.WebSearXNGURL
	}
}

// validateDatabaseSettings refuses storage the next launch could not open. An
// address is enough for that: it selects the external database by itself when
// the settings file names no backend.
func validateDatabaseSettings(cfg *config.Config, settings agentdSettings) error {
	next := *cfg
	applyDatabaseSettings(&next, settings)
	current := cfg.Databases
	for _, dsn := range [][2]string{
		{current.DefaultDSN, next.Databases.DefaultDSN},
		{current.Search.DSN, next.Databases.Search.DSN},
		{current.Vector.DSN, next.Databases.Vector.DSN},
		{current.Graph.DSN, next.Databases.Graph.DSN},
	} {
		if dsn[0] != dsn[1] {
			return errors.New("external databases are no longer supported; Manifold keeps its data in a local database")
		}
	}
	var legacy *databases.LegacyStorageError
	if err := databases.CheckStorage(next.Databases); errors.As(err, &legacy) {
		return errors.New("this storage backend is no longer supported; use sqlite")
	} else if err != nil {
		return err
	}
	return nil
}

func applyDatabaseSettings(cfg *config.Config, settings agentdSettings) {
	if settings.DatabaseURL != "" {
		cfg.Databases.DefaultDSN = settings.DatabaseURL
	}
	if settings.SearchBackend != "" {
		cfg.Databases.Search.Backend = settings.SearchBackend
	}
	if settings.SearchDSN != "" {
		cfg.Databases.Search.DSN = settings.SearchDSN
	}
	if settings.SearchIndex != "" {
		cfg.Databases.Search.Index = settings.SearchIndex
	}
	if settings.VectorBackend != "" {
		cfg.Databases.Vector.Backend = settings.VectorBackend
	}
	if settings.VectorDSN != "" {
		cfg.Databases.Vector.DSN = settings.VectorDSN
	}
	if settings.VectorIndex != "" {
		cfg.Databases.Vector.Index = settings.VectorIndex
	}
	if settings.VectorDims != 0 {
		cfg.Databases.Vector.Dimensions = settings.VectorDims
	}
	if settings.VectorMetric != "" {
		cfg.Databases.Vector.Metric = settings.VectorMetric
	}
	if settings.GraphBackend != "" {
		cfg.Databases.Graph.Backend = settings.GraphBackend
	}
	if settings.GraphDSN != "" {
		cfg.Databases.Graph.DSN = settings.GraphDSN
	}
}

func validateEmbeddingInstructionSettings(settings agentdSettings) error {
	switch strings.ToLower(strings.TrimSpace(settings.EmbedInstructionMode)) {
	case "auto", "enabled", "disabled":
	default:
		return fmt.Errorf("embedInstructionMode must be one of auto, enabled, or disabled (got %q)", settings.EmbedInstructionMode)
	}
	switch strings.ToLower(strings.TrimSpace(settings.EmbedInstructionFormat)) {
	case "qwen":
	default:
		return fmt.Errorf("embedInstructionFormat must be qwen (got %q)", settings.EmbedInstructionFormat)
	}
	return nil
}

// validateSandboxModeSettings validates the sandbox mode enums in a settings
// payload. SandboxMode is the read-only running-mode echo; SandboxModePending
// is the requested next-start mode, persisted to exec.sandbox.mode and applied
// on the next launch. The deprecated sandboxEnabled alias is a derived echo
// whenever an explicit mode is present (false also covers off, which the
// boolean cannot express), so it never contradicts the mode in a focused
// payload: an explicit mode wins and the alias is ignored. A lone alias is
// valid by construction — it maps to enforced/permissive only. Attempted live
// mode changes are rejected earlier in handleUpdateAgentdConfig; invalid
// config-file modes are rejected by config.ValidateSandboxModePair on the
// config-source path.
func validateSandboxModeSettings(settings agentdSettings) error {
	if raw := strings.TrimSpace(settings.SandboxMode); raw != "" {
		if _, err := config.ParseSandboxMode(raw); err != nil {
			return err
		}
	}
	if pending := strings.TrimSpace(settings.SandboxModePending); pending != "" {
		if _, err := config.ParseSandboxMode(pending); err != nil {
			return fmt.Errorf("sandboxModePending: %w", err)
		}
	}
	return nil
}

// ErrSandboxModeLocked is returned when a settings payload tries to change the
// running process's sandbox mode. The mode is resolved once at launch and is
// immutable for the process lifetime; changing it requires a restart with
// different launch inputs.
var ErrSandboxModeLocked = fmt.Errorf("the sandbox mode is fixed for the running process (resolved at launch: flag > MANIFOLD_SANDBOX_MODE > exec.sandbox.mode); set sandboxModePending to choose the next-start mode, then restart")

// rejectLiveSandboxModeChange returns ErrSandboxModeLocked when the payload
// asks for a sandbox mode different from the running one. An identical echoed
// value is harmless — including the deprecated alias echo, which is compared
// against the running mode's derived alias so an off-mode process (alias false,
// which the boolean cannot distinguish from permissive) does not trip an echo
// of its own GET payload. A value matching the pending on-disk configuration
// is reported separately. Full configSource/configPatch saves are next-start
// configuration and are handled on their own paths.
func rejectLiveSandboxModeChange(payload agentdSettings, running config.SandboxMode) error {
	allowed := map[config.SandboxMode]bool{running: true}
	if raw := strings.TrimSpace(payload.SandboxMode); raw != "" {
		requested, err := config.ParseSandboxMode(raw)
		if err != nil {
			return err
		}
		if !allowed[requested] {
			return fmt.Errorf("%w (running: %s, requested: %s)", ErrSandboxModeLocked, running, requested)
		}
		return nil
	}
	if payload.SandboxEnabled != nil {
		// The deprecated alias is lossy: false covers both permissive and off.
		// Reject only when the alias cannot possibly describe the running or
		// mode, so a GET echo never trips an unrelated settings save.
		var candidates []config.SandboxMode
		if *payload.SandboxEnabled {
			candidates = []config.SandboxMode{config.SandboxModeEnforced}
		} else {
			candidates = []config.SandboxMode{config.SandboxModePermissive, config.SandboxModeOff}
		}
		matched := false
		for _, candidate := range candidates {
			if allowed[candidate] {
				matched = true
			}
		}
		if !matched {
			return fmt.Errorf("%w (running: %s; deprecated sandboxEnabled=%v cannot select that mode)", ErrSandboxModeLocked, running, *payload.SandboxEnabled)
		}
	}
	return nil
}

func parseBlockBinaries(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") || strings.Contains(part, "\\") {
			return nil, fmt.Errorf("blockBinaries must be bare binary names (no paths): %q", part)
		}
		out = append(out, part)
	}
	return out, nil
}

func validateCommandRulesSettings(rules []config.ExecCommandRule) error {
	for i, rule := range rules {
		switch strings.ToLower(strings.TrimSpace(rule.Decision)) {
		case "allow", "ask", "deny":
		default:
			return fmt.Errorf("commandRules[%d].decision must be allow, ask, or deny", i)
		}
		if len(rule.Pattern) == 0 {
			return fmt.Errorf("commandRules[%d].pattern must contain at least one token", i)
		}
		first := strings.TrimSpace(rule.Pattern[0])
		if first == "" {
			return fmt.Errorf("commandRules[%d].pattern[0] must not be empty", i)
		}
		if strings.Contains(first, "/") || strings.Contains(first, "\\") {
			if !filepath.IsAbs(first) {
				return fmt.Errorf("commandRules[%d].pattern[0] must be a bare binary name or an absolute path", i)
			}
		}
		for j, token := range rule.Pattern {
			if strings.TrimSpace(token) == "" {
				return fmt.Errorf("commandRules[%d].pattern[%d] must not be empty", i, j)
			}
		}
	}
	return nil
}

func setNestedMapValue(root map[string]any, path []string, value any) {
	if len(path) == 0 {
		return
	}
	current := root
	for i := 0; i < len(path)-1; i++ {
		key := path[i]
		next, ok := current[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[key] = next
		}
		current = next
	}
	current[path[len(path)-1]] = value
}

func deleteNestedMapValue(root map[string]any, path []string) {
	if len(path) == 0 {
		return
	}
	current := root
	for _, key := range path[:len(path)-1] {
		next, ok := current[key].(map[string]any)
		if !ok {
			return
		}
		current = next
	}
	delete(current, path[len(path)-1])
}

func sameProviderEndpoint(a, b config.LLMClientConfig) bool {
	return config.NormalizeProvider(a.Provider) == config.NormalizeProvider(b.Provider) && a.ActiveBaseURL() == b.ActiveBaseURL()
}

func applyPrimaryLLMSettings(cfg *config.Config, settings agentdSettings) error {
	provider := strings.ToLower(strings.TrimSpace(settings.LLMProvider))
	if provider == "" {
		provider = strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider))
	}
	if provider == "" {
		provider = "openai"
	}
	if _, ok := config.ProviderDefaults(provider); !ok {
		return fmt.Errorf("llmProvider must be one of %s (got %q)", strings.Join(config.KnownProviders(), ", "), settings.LLMProvider)
	}
	prior := cfg.LLMClient
	cfg.LLMClient.Provider = provider
	pd, _ := config.ProviderDefaults(provider)
	apiKey := strings.TrimSpace(settings.LLMAPIKey)
	model := strings.TrimSpace(settings.LLMModel)
	baseURL := strings.TrimSpace(settings.LLMBaseURL)
	if model != "" {
		cfg.LLMClient.SetActiveModel(model)
	}
	switch {
	case baseURL != "":
		cfg.LLMClient.SetActiveBaseURL(baseURL)
	case pd.BaseURL != "":
		cfg.LLMClient.SetActiveBaseURL(pd.BaseURL)
	}
	if !sameProviderEndpoint(prior, cfg.LLMClient) && pd.Backend == "openai" {
		cfg.LLMClient.OpenAI.ExtraHeaders = nil
	}
	if apiKey != "" || !sameProviderEndpoint(prior, cfg.LLMClient) {
		cfg.LLMClient.SetActiveAPIKey(apiKey)
	}
	if config.ProviderBackend(provider) == "openai" {
		if provider == "local" {
			cfg.LLMClient.OpenAI.API = "completions"
		} else if pd.API != "" {
			cfg.LLMClient.OpenAI.API = pd.API
		}
	}

	cfg.Memory.Enabled = settings.MemoryEnabled
	cfg.MemoryConfigured = true
	cfg.EvolvingMemory.Enabled = settings.MemoryEnabled
	cfg.BeliefMemory.Enabled = settings.MemoryEnabled
	cfg.Magma.Enabled = settings.MemoryEnabled
	return nil
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}

func applyLexMinifySettings(cfg *config.Config, settings agentdSettings) {
	cfg.LexMinify.Enabled = settings.LexMinifyEnabled
	cfg.LexMinify.Level = settings.LexMinifyLevel
	cfg.LexMinify.Zones = settings.LexMinifyZones
	cfg.LexMinify.CurrentRequestMaxLevel = settings.LexMinifyCurrentRequestMaxLevel
	if cfg.LexMinify.Enabled && cfg.LexMinify.Level == 0 {
		cfg.LexMinify.Level = config.RecommendedLexMinifyLevel
	}
	if cfg.LexMinify.Level < 0 {
		cfg.LexMinify.Level = 0
	}
	if cfg.LexMinify.Level > config.MaxLexMinifyLevel {
		cfg.LexMinify.Level = config.MaxLexMinifyLevel
	}
	if cfg.LexMinify.CurrentRequestMaxLevel < 0 {
		cfg.LexMinify.CurrentRequestMaxLevel = 0
	}
	if cfg.LexMinify.CurrentRequestMaxLevel > config.MaxLexMinifyLevel {
		cfg.LexMinify.CurrentRequestMaxLevel = config.MaxLexMinifyLevel
	}
}
