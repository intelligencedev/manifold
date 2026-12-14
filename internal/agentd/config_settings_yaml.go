package agentd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	yaml "gopkg.in/yaml.v3"

	"manifold/internal/agent/prompts"
	"manifold/internal/config"
)

func persistToConfigYAML(cfg *config.Config, settings agentdSettings) error {
	settings = normalizeAgentdSettings(settings)
	return editSettingsYAML(cfg, func(root map[string]any) { applyAgentdSettingsYAML(root, settings) })
}

func editSettingsYAML(cfg *config.Config, edit func(map[string]any)) error {
	path := resolveConfigYAMLPath(cfg)
	if err := ensureConfigParentDir(path); err != nil {
		return err
	}

	root, err := readSettingsYAML(path)
	if err != nil {
		return err
	}
	edit(root)
	b, err := yaml.Marshal(root)
	if err != nil {
		return err
	}
	return writeSettingsFile(path, b)
}

func readSettingsYAML(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, errors.New("cannot read existing settings")
	}
	var root map[string]any
	if err := yaml.Unmarshal(b, &root); err != nil || root == nil {
		return nil, errSetupInvalid
	}
	return root, nil
}

// Publish a complete private file. A failed write must not truncate the
// previous settings or leave a world-readable copy behind.
func writeSettingsFile(path string, b []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(b); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(file.Name(), path)
}

func resolveConfigYAMLPath(cfg *config.Config) string {
	if cfg != nil && cfg.ConfigPath != "" {
		return cfg.ConfigPath
	}
	return findConfigYAMLPath()
}

func applyAgentdSettingsYAML(root map[string]any, settings agentdSettings) {
	settings = normalizeAgentdSettings(settings)

	applyPrimaryLLMSettingsYAML(root, settings)
	applyEmbeddingSettingsYAML(root, settings)
	applyOtherSettingsYAML(root, settings)
}

func applyOtherSettingsYAML(root map[string]any, settings agentdSettings) {
	setNestedMapValue(root, []string{"memory", "enabled"}, settings.MemoryEnabled)
	applySummarySettingsYAML(root, settings)
	// Always written true: the global gate is retired and request_info is opted
	// out per specialist. Writing the constant also heals a stale false left in
	// config.yaml by the removed Settings > General checkbox.
	setNestedMapValue(root, []string{"requestInfoEnabled"}, true)
	applyLexMinifySettingsYAML(root, settings)
	applyPromptOverrideSettingsYAML(root, settings)
	applyEmbeddingInstructionsYAML(root, settings)
	applyRerankSettingsYAML(root, settings)
	applyTimeoutSettingsYAML(root, settings)
	applyExecSettingsYAML(root, settings)
	applyObservabilitySettingsYAML(root, settings)
	applyLogSettingsYAML(root, settings)
	applyWebSettingsYAML(root, settings)
	applyDatabaseSettingsYAML(root, settings)
}

func applyPrimaryLLMSettingsYAML(root map[string]any, settings agentdSettings) {
	provider := firstNonEmptyTrimmed(settings.LLMProvider)
	if provider != "" {
		setNestedMapValue(root, []string{"llm_client", "provider"}, provider)
	}
	// The YAML sub-block is named by the provider's backend (openai/anthropic/
	// google), so OpenRouter writes under the OpenAI block.
	block := config.ProviderBackend(provider)
	if settings.LLMAPIKey != "" {
		setNestedMapValue(root, []string{"llm_client", block, "apiKey"}, settings.LLMAPIKey)
	}
	if settings.LLMModel != "" {
		setNestedMapValue(root, []string{"llm_client", block, "model"}, settings.LLMModel)
	}
	if settings.LLMBaseURL != "" {
		setNestedMapValue(root, []string{"llm_client", block, "baseURL"}, settings.LLMBaseURL)
	}
}

// applyPromptOverrideSettingsYAML persists only genuine overrides. A block left
// at the built-in default is written as empty so config.yaml keeps deferring to
// internal/agent/prompts rather than freezing a copy of today's text.
func applyPromptOverrideSettingsYAML(root map[string]any, settings agentdSettings) {
	builtin := prompts.DefaultInstructionBlocks()
	setNestedMapValue(root, []string{"promptOverrides", "baseSystem"}, prompts.BasePromptOverride(settings.PromptBaseSystem))
	setNestedMapValue(root, []string{"promptOverrides", "memoryInstructions"}, discardRedundantPromptOverride(settings.PromptMemoryInstructions, builtin.MemoryInstructions))
	setNestedMapValue(root, []string{"promptOverrides", "toolDiscoveryInstructions"}, discardRedundantPromptOverride(settings.PromptToolDiscoveryInstructions, builtin.ToolDiscoveryInstructions))
	setNestedMapValue(root, []string{"promptOverrides", "toolDiscoveryDirective"}, discardRedundantPromptOverride(settings.PromptToolDiscoveryDirective, builtin.ToolDiscoveryDirective))
	setNestedMapValue(root, []string{"promptOverrides", "skillDiscoveryInstructions"}, discardRedundantPromptOverride(settings.PromptSkillDiscoveryInstructions, builtin.SkillDiscoveryInstructions))
}

func applySummarySettingsYAML(root map[string]any, settings agentdSettings) {
	setNestedMapValue(root, []string{"summary", "instructions"}, normalizedSummaryInstructions(settings.SummaryInstructions))
	setNestedMapValue(root, []string{"summaryEnabled"}, settings.SummaryEnabled)
	setNestedMapValue(root, []string{"summary", "enabled"}, settings.SummaryEnabled)
	setNestedMapValue(root, []string{"summaryContextWindowTokens"}, settings.SummaryContextWindowTokens)
	setNestedMapValue(root, []string{"summary", "contextWindowTokens"}, settings.SummaryContextWindowTokens)
	setNestedMapValue(root, []string{"summary", "inputTokenCeiling"}, settings.SummaryInputTokenCeiling)
	setNestedMapValue(root, []string{"summary", "postCompactionPercent"}, settings.SummaryPostCompactionPercent)
	setNestedMapValue(root, []string{"summaryPlainTextContextWindowTokens"}, settings.SummaryPlainTextContextWindowTokens)
	setNestedMapValue(root, []string{"summary", "plainTextContextWindowTokens"}, settings.SummaryPlainTextContextWindowTokens)
	setNestedMapValue(root, []string{"summaryReserveBufferTokens"}, settings.SummaryReserveBufferTokens)
	setNestedMapValue(root, []string{"summary", "reserveBufferTokens"}, settings.SummaryReserveBufferTokens)
	setNestedMapValue(root, []string{"summaryMinKeepLastMessages"}, settings.SummaryMinKeepLastMessages)
	setNestedMapValue(root, []string{"summary", "minKeepLastMessages"}, settings.SummaryMinKeepLastMessages)
	setNestedMapValue(root, []string{"summaryMaxKeepLastMessages"}, settings.SummaryMaxKeepLastMessages)
	setNestedMapValue(root, []string{"summary", "maxKeepLastMessages"}, settings.SummaryMaxKeepLastMessages)
	setNestedMapValue(root, []string{"summaryMaxSummaryChunkTokens"}, settings.SummaryMaxSummaryChunkTokens)
	setNestedMapValue(root, []string{"summary", "maxSummaryChunkTokens"}, settings.SummaryMaxSummaryChunkTokens)
	setNestedMapValue(root, []string{"summary", "callTimeoutSeconds"}, settings.SummaryCallTimeoutSeconds)

	if settings.SummaryProvider != "" {
		setNestedMapValue(root, []string{"summary", "llm_client", "provider"}, settings.SummaryProvider)
	}
	// Model and endpoint belong to the sub-config backing the summary provider;
	// writing them under openai for an Anthropic or Google provider would lose
	// them on restart.
	summaryBackend := config.ProviderBackend(settings.SummaryProvider)
	summaryModel := firstNonEmptyTrimmed(settings.SummaryModel, settings.OpenAISummaryModel)
	if summaryModel != "" {
		setNestedMapValue(root, []string{"summary", "llm_client", summaryBackend, "model"}, summaryModel)
	}
	summaryURL := firstNonEmptyTrimmed(settings.SummaryURL, settings.OpenAISummaryURL)
	if summaryURL != "" {
		setNestedMapValue(root, []string{"summary", "llm_client", summaryBackend, "baseURL"}, summaryURL)
	}
	// Only the secret reference is persisted; the resolved key never is.
	setNestedMapValue(root, []string{"summary", "apiKeySecret"}, strings.TrimSpace(settings.SummaryAPIKeySecret))
}

func applyEmbeddingSettingsYAML(root map[string]any, settings agentdSettings) {
	if settings.EmbedBaseURL != "" {
		setNestedMapValue(root, []string{"embedding", "baseURL"}, settings.EmbedBaseURL)
	}
	if settings.EmbedModel != "" {
		setNestedMapValue(root, []string{"embedding", "model"}, settings.EmbedModel)
	}
	// A selected secret owns the credential: record the reference and clear any
	// inline key so the resolved plaintext is never written back to config.yaml.
	if secret := strings.TrimSpace(settings.EmbedAPIKeySecret); secret != "" {
		setNestedMapValue(root, []string{"embedding", "apiKeySecret"}, secret)
		setNestedMapValue(root, []string{"embedding", "apiKey"}, "")
	} else {
		setNestedMapValue(root, []string{"embedding", "apiKeySecret"}, "")
		if settings.EmbedAPIKey != "" {
			setNestedMapValue(root, []string{"embedding", "apiKey"}, settings.EmbedAPIKey)
		}
	}
	if settings.EmbedAPIHeader != "" {
		setNestedMapValue(root, []string{"embedding", "apiHeader"}, settings.EmbedAPIHeader)
	}
	if settings.EmbedPath != "" {
		setNestedMapValue(root, []string{"embedding", "path"}, settings.EmbedPath)
	}
	if len(settings.EmbedAPIHeaders) > 0 {
		setNestedMapValue(root, []string{"embedding", "headers"}, settings.EmbedAPIHeaders)
	}
}
func applyEmbeddingInstructionsYAML(root map[string]any, settings agentdSettings) {
	if settings.EmbedInstructionMode != "" {
		setNestedMapValue(root, []string{"embedding", "instructions", "mode"}, settings.EmbedInstructionMode)
	}
	if settings.EmbedInstructionFormat != "" {
		setNestedMapValue(root, []string{"embedding", "instructions", "format"}, settings.EmbedInstructionFormat)
	}
	setNestedMapValue(root, []string{"embedding", "instructions", "defaultQuery"}, settings.EmbedDefaultQueryInstruction)
	setNestedMapValue(root, []string{"embedding", "instructions", "ragQuery"}, settings.EmbedRAGQueryInstruction)
	setNestedMapValue(root, []string{"embedding", "instructions", "evolvingMemoryQuery"}, settings.EmbedEvolvingMemoryQueryInstruction)
	setNestedMapValue(root, []string{"embedding", "instructions", "transitQuery"}, settings.EmbedTransitQueryInstruction)
}

func applyRerankSettingsYAML(root map[string]any, settings agentdSettings) {
	setNestedMapValue(root, []string{"reranking", "enabled"}, settings.RerankEnabled)
	if settings.RerankBaseURL != "" {
		setNestedMapValue(root, []string{"reranking", "baseURL"}, settings.RerankBaseURL)
	}
	if settings.RerankModel != "" {
		setNestedMapValue(root, []string{"reranking", "model"}, settings.RerankModel)
	}
	setNestedMapValue(root, []string{"reranking", "instruction"}, settings.RerankInstruction)
	if settings.RerankAPIKey != "" {
		setNestedMapValue(root, []string{"reranking", "apiKey"}, settings.RerankAPIKey)
	}
	if settings.RerankAPIHeader != "" {
		setNestedMapValue(root, []string{"reranking", "apiHeader"}, settings.RerankAPIHeader)
	}
	if settings.RerankPath != "" {
		setNestedMapValue(root, []string{"reranking", "path"}, settings.RerankPath)
	}
	if len(settings.RerankAPIHeaders) > 0 {
		setNestedMapValue(root, []string{"reranking", "headers"}, settings.RerankAPIHeaders)
	}
}

func applyTimeoutSettingsYAML(root map[string]any, settings agentdSettings) {
	if settings.AgentRunTimeoutSeconds != 0 {
		setNestedMapValue(root, []string{"agentRunTimeoutSeconds"}, settings.AgentRunTimeoutSeconds)
	}
	if settings.StreamRunTimeoutSeconds != 0 {
		setNestedMapValue(root, []string{"streamRunTimeoutSeconds"}, settings.StreamRunTimeoutSeconds)
	}
	if settings.WorkflowTimeoutSeconds != 0 {
		setNestedMapValue(root, []string{"workflowTimeoutSeconds"}, settings.WorkflowTimeoutSeconds)
	}
}

func applyExecSettingsYAML(root map[string]any, settings agentdSettings) {
	if settings.BlockBinaries != "" {
		parts, err := parseBlockBinaries(settings.BlockBinaries)
		if err == nil {
			setNestedMapValue(root, []string{"exec", "blockBinaries"}, parts)
		}
	}
	// The running sandbox mode is launch-owned and never mutated here. The
	// focused channel persists only the next-start mode requested through
	// sandboxModePending (Settings > Timeouts & Safety): it is written to
	// exec.sandbox.mode and applies on the next launch, after --sandbox and
	// MANIFOLD_SANDBOX_MODE overrides. The deprecated enabled alias is written
	// alongside in its canonical derived form. Raw configSource/configPatch
	// edits persist a mode the same way.
	if pending := strings.TrimSpace(settings.SandboxModePending); pending != "" {
		if mode, err := config.ParseSandboxMode(pending); err == nil {
			setNestedMapValue(root, []string{"exec", "sandbox", "mode"}, string(mode))
			setNestedMapValue(root, []string{"exec", "sandbox", "enabled"}, mode == config.SandboxModeEnforced)
		}
	}
	if settings.SandboxFailIfUnavailable != nil {
		setNestedMapValue(root, []string{"exec", "sandbox", "failIfUnavailable"}, *settings.SandboxFailIfUnavailable)
	}
	if settings.SandboxReadPaths != nil {
		setNestedMapValue(root, []string{"exec", "sandbox", "readPaths"}, settings.SandboxReadPaths)
	}
	if settings.SandboxNetworkEnabled != nil {
		setNestedMapValue(root, []string{"exec", "sandbox", "network", "enabled"}, *settings.SandboxNetworkEnabled)
	}
	if settings.SandboxNetworkAllowedDomains != nil {
		setNestedMapValue(root, []string{"exec", "sandbox", "network", "allowedDomains"}, settings.SandboxNetworkAllowedDomains)
	}
	if settings.MaxCommandSeconds != 0 {
		setNestedMapValue(root, []string{"exec", "maxCommandSeconds"}, settings.MaxCommandSeconds)
	}
	if settings.OutputTruncateBytes != 0 {
		setNestedMapValue(root, []string{"outputTruncateBytes"}, settings.OutputTruncateBytes)
	}
	if settings.ToolOutputTokenLimit != 0 {
		setNestedMapValue(root, []string{"toolOutputTokenLimit"}, settings.ToolOutputTokenLimit)
	}
	if settings.MaxTerminalSessions != 0 {
		setNestedMapValue(root, []string{"exec", "maxTerminalSessions"}, settings.MaxTerminalSessions)
	}
	if settings.MaxTerminalRuntimeSeconds != 0 {
		setNestedMapValue(root, []string{"exec", "maxTerminalRuntimeSeconds"}, settings.MaxTerminalRuntimeSeconds)
	}
	if settings.TerminalIdleTTLSeconds != 0 {
		setNestedMapValue(root, []string{"exec", "terminalIdleTTLSeconds"}, settings.TerminalIdleTTLSeconds)
	}
	if settings.TerminalOutputBufferBytes != 0 {
		setNestedMapValue(root, []string{"exec", "terminalOutputBufferBytes"}, settings.TerminalOutputBufferBytes)
	}
}

func applyObservabilitySettingsYAML(root map[string]any, settings agentdSettings) {
	if settings.OTELServiceName != "" {
		setNestedMapValue(root, []string{"obs", "serviceName"}, settings.OTELServiceName)
	}
	if settings.ServiceVersion != "" {
		setNestedMapValue(root, []string{"obs", "serviceVersion"}, settings.ServiceVersion)
	}
	if settings.Environment != "" {
		setNestedMapValue(root, []string{"obs", "environment"}, settings.Environment)
	}
	if settings.OTLPEndpoint != "" {
		setNestedMapValue(root, []string{"obs", "otlp"}, settings.OTLPEndpoint)
	}
}

func applyLogSettingsYAML(root map[string]any, settings agentdSettings) {
	if settings.LogPath != "" {
		setNestedMapValue(root, []string{"logPath"}, settings.LogPath)
	}
	if settings.LogLevel != "" {
		setNestedMapValue(root, []string{"logLevel"}, settings.LogLevel)
	}
}

func applyWebSettingsYAML(root map[string]any, settings agentdSettings) {
	if settings.WebSearXNGURL != "" {
		setNestedMapValue(root, []string{"web", "searXNGURL"}, settings.WebSearXNGURL)
	}
}

func applyDatabaseSettingsYAML(root map[string]any, settings agentdSettings) {
	if settings.DatabaseURL != "" {
		setNestedMapValue(root, []string{"databases", "defaultDSN"}, settings.DatabaseURL)
	}
	if settings.SearchBackend != "" {
		setNestedMapValue(root, []string{"databases", "search", "backend"}, settings.SearchBackend)
	}
	if settings.SearchDSN != "" {
		setNestedMapValue(root, []string{"databases", "search", "dsn"}, settings.SearchDSN)
	}
	if settings.SearchIndex != "" {
		setNestedMapValue(root, []string{"databases", "search", "index"}, settings.SearchIndex)
	}
	if settings.VectorBackend != "" {
		setNestedMapValue(root, []string{"databases", "vector", "backend"}, settings.VectorBackend)
	}
	if settings.VectorDSN != "" {
		setNestedMapValue(root, []string{"databases", "vector", "dsn"}, settings.VectorDSN)
	}
	if settings.VectorIndex != "" {
		setNestedMapValue(root, []string{"databases", "vector", "index"}, settings.VectorIndex)
	}
	if settings.VectorDims != 0 {
		setNestedMapValue(root, []string{"databases", "vector", "dimensions"}, settings.VectorDims)
	}
	if settings.VectorMetric != "" {
		setNestedMapValue(root, []string{"databases", "vector", "metric"}, settings.VectorMetric)
	}
	if settings.GraphBackend != "" {
		setNestedMapValue(root, []string{"databases", "graph", "backend"}, settings.GraphBackend)
	}
	if settings.GraphDSN != "" {
		setNestedMapValue(root, []string{"databases", "graph", "dsn"}, settings.GraphDSN)
	}
}

func applyLexMinifySettingsYAML(root map[string]any, settings agentdSettings) {
	setNestedMapValue(root, []string{"lexMinify", "enabled"}, settings.LexMinifyEnabled)
	level := settings.LexMinifyLevel
	if settings.LexMinifyEnabled && level == 0 {
		level = config.RecommendedLexMinifyLevel
	}
	setNestedMapValue(root, []string{"lexMinify", "level"}, level)
	setNestedMapValue(root, []string{"lexMinify", "zones"}, settings.LexMinifyZones)
	setNestedMapValue(root, []string{"lexMinify", "currentRequestMaxLevel"}, settings.LexMinifyCurrentRequestMaxLevel)
}
