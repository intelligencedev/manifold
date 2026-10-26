package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	yaml "gopkg.in/yaml.v3"
)

// Load reads configuration from YAML files, with optional ${VAR} expansion from
// the current environment or a loaded .env file.
func Load() (Config, error) {
	return LoadWithSandboxMode("")
}

// LoadWithSandboxMode loads configuration with an optional launch flag override.
// Applying the flag before validation preserves flag > env > YAML precedence,
// including when a lower-priority mode value is invalid.
func LoadWithSandboxMode(launchMode string) (Config, error) {
	_ = LoadEnv()

	cfg := Config{}
	cfg.Tokenization.FallbackToHeuristic = true

	configPath, found, err := ResolveConfigPath()
	if err != nil {
		return Config{}, err
	}
	if found {
		if err := loadMainConfig(configPath, &cfg); err != nil {
			return Config{}, err
		}
		cfg.ConfigPath = configPath
	} else {
		cfg.ConfigPath = DefaultConfigPath()
	}

	if err := loadExternalConfigs(&cfg); err != nil {
		return Config{}, err
	}

	if err := resolveSandboxLaunchLayerWithOverride(&cfg, launchMode); err != nil {
		return Config{}, err
	}

	applyDefaults(&cfg)
	applyDerivedConfig(&cfg)
	if err := validateConfig(&cfg); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// resolveSandboxLaunchLayerWithOverride applies the central environment override for the
// sandbox mode and canonicalizes the YAML/legacy pair. MANIFOLD_SANDBOX_MODE
// supersedes the file mode. An explicit mode always wins over the deprecated
// alias. The resulting resolution is recorded
// on cfg.Exec.Sandbox.Resolution for launch/status reporting; the mode itself
// is immutable for the process lifetime.
func resolveSandboxLaunchLayerWithOverride(cfg *Config, launchMode string) error {
	if strings.TrimSpace(launchMode) != "" {
		_, err := ApplySandboxModeOverride(&cfg.Exec, launchMode, SandboxSourceFlag)
		return err
	}
	if raw := strings.TrimSpace(os.Getenv(SandboxModeEnvVar)); raw != "" {
		_, err := ApplySandboxModeOverride(&cfg.Exec, raw, SandboxSourceEnv)
		return err
	}
	if err := ValidateSandboxModePair(cfg.Exec.Sandbox); err != nil {
		return err
	}
	explicit := strings.TrimSpace(string(cfg.Exec.Sandbox.Mode)) != "" || cfg.Exec.Sandbox.Enabled != nil
	NormalizeSandboxMode(&cfg.Exec.Sandbox)
	source := SandboxSourceDefault
	if explicit {
		source = SandboxSourceConfig
	}
	cfg.Exec.Sandbox.Resolution = SandboxResolution{Mode: cfg.Exec.Sandbox.EffectiveMode(), Source: source}
	return nil
}

// LoadEnv loads the desktop environment file first and the current-working
// directory file second. The latter intentionally wins for local development;
// the home-directory file makes Finder-launched desktop apps independent of
// their process working directory. If neither is present, example.env remains
// the development fallback.
func LoadEnv() error {
	loaded := false
	if path := DefaultEnvPath(); strings.TrimSpace(path) != "" {
		if err := godotenv.Overload(path); err == nil {
			loaded = true
		}
	}
	if err := godotenv.Overload(".env"); err == nil {
		loaded = true
	}
	if loaded {
		return nil
	}
	return godotenv.Overload("example.env")
}

func loadMainConfig(path string, cfg *Config) error {
	data, err := readExpandedYAML(path)
	if err != nil {
		return err
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return fmt.Errorf("%s: could not parse configuration: %w", path, err)
	}

	var aliases struct {
		OutputTruncateByte int                   `yaml:"outputTruncateByte"`
		Memory             *MemoryConfig         `yaml:"memory"`
		EvolvingMemory     *EvolvingMemoryConfig `yaml:"evolvingMemory"`
		BeliefMemory       *BeliefMemoryConfig   `yaml:"beliefMemory"`
		Magma              *MagmaConfig          `yaml:"magma"`
		LLMClient          struct {
			OpenRouter *OpenAIConfig `yaml:"openrouter"`
		} `yaml:"llm_client"`
	}
	if err := yaml.Unmarshal(data, &aliases); err != nil {
		return fmt.Errorf("%s: could not parse configuration aliases: %w", path, err)
	}
	if cfg.OutputTruncateByte == 0 && aliases.OutputTruncateByte > 0 {
		cfg.OutputTruncateByte = aliases.OutputTruncateByte
	}
	cfg.MemoryConfigured = aliases.Memory != nil
	cfg.EvolvingMemoryConfigured = aliases.EvolvingMemory != nil
	cfg.BeliefMemoryConfigured = aliases.BeliefMemory != nil
	cfg.MagmaConfigured = aliases.Magma != nil
	if NormalizeProvider(cfg.LLMClient.Provider) == "openrouter" && aliases.LLMClient.OpenRouter != nil {
		mergeLegacyOpenRouterConfig(&cfg.LLMClient.OpenAI, *aliases.LLMClient.OpenRouter)
	}

	return nil
}

func mergeLegacyOpenRouterConfig(current *OpenAIConfig, legacy OpenAIConfig) {
	if current == nil {
		return
	}
	if strings.TrimSpace(current.APIKey) == "" {
		current.APIKey = legacy.APIKey
	}
	if strings.TrimSpace(current.Model) == "" {
		current.Model = legacy.Model
	}
	if strings.TrimSpace(current.BaseURL) == "" {
		current.BaseURL = legacy.BaseURL
	}
	if strings.TrimSpace(current.BaseURL) == "https://openrouter.ai/api" {
		current.BaseURL = "https://openrouter.ai/api/v1"
	}
	if strings.TrimSpace(current.SummaryModel) == "" {
		current.SummaryModel = legacy.SummaryModel
	}
	if strings.TrimSpace(current.SummaryBaseURL) == "" {
		current.SummaryBaseURL = legacy.SummaryBaseURL
	}
	if strings.TrimSpace(current.API) == "" {
		current.API = legacy.API
	}
	if len(current.ExtraHeaders) == 0 && len(legacy.ExtraHeaders) > 0 {
		current.ExtraHeaders = legacy.ExtraHeaders
	}
	if len(current.ExtraParams) == 0 && len(legacy.ExtraParams) > 0 {
		current.ExtraParams = legacy.ExtraParams
	}
}

func loadExternalConfigs(cfg *Config) error {
	// MCP servers are configured in the Settings UI and stored in the encrypted
	// database; there is no external MCP config file to load.
	return loadSpecialistsFile(cfg)
}

func loadSpecialistsFile(cfg *Config) error {
	path, found, err := findOptionalConfigFile(os.Getenv("SPECIALISTS_CONFIG"), "specialists.yaml", "specialists.yml")
	if err != nil || !found {
		return err
	}

	data, err := readExpandedYAML(path)
	if err != nil {
		return err
	}

	type specialistFile struct {
		Specialists []SpecialistConfig `yaml:"specialists"`
		Routes      []SpecialistRoute  `yaml:"routes"`
	}

	var wrapped specialistFile
	if err := yaml.Unmarshal(data, &wrapped); err == nil && (len(wrapped.Specialists) > 0 || len(wrapped.Routes) > 0) {
		if len(wrapped.Specialists) > 0 {
			cfg.Specialists = wrapped.Specialists
		}
		if len(wrapped.Routes) > 0 {
			cfg.SpecialistRoutes = wrapped.Routes
		}
		return nil
	}

	var list []SpecialistConfig
	if err := yaml.Unmarshal(data, &list); err == nil {
		cfg.Specialists = list
		return nil
	}

	return fmt.Errorf("%s: could not parse specialists configuration", path)
}

func readExpandedYAML(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return []byte(os.ExpandEnv(string(data))), nil
}

func findRequiredFile(paths ...string) (string, error) {
	path, found, err := findFirstFile(paths...)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("no configuration file found; expected one of: %s", strings.Join(paths, ", "))
	}
	return path, nil
}

func findOptionalConfigFile(override string, defaults ...string) (string, bool, error) {
	candidates := defaults
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		candidates = append([]string{trimmed}, defaults...)
	}
	return findFirstFile(candidates...)
}

func findFirstFile(paths ...string) (string, bool, error) {
	for _, path := range paths {
		trimmed := strings.TrimSpace(path)
		if trimmed == "" {
			continue
		}
		info, err := os.Stat(trimmed)
		if err == nil {
			if info.IsDir() {
				return "", false, fmt.Errorf("configuration path must be a file: %s", trimmed)
			}
			return trimmed, true, nil
		}
		if os.IsNotExist(err) {
			continue
		}
		return "", false, fmt.Errorf("stat %s: %w", trimmed, err)
	}
	return "", false, nil
}

func applyDerivedConfig(cfg *Config) {
	cfg.LLMClient.Provider = strings.ToLower(strings.TrimSpace(cfg.LLMClient.Provider))
	cfg.Summary.LLMClient.Provider = strings.ToLower(strings.TrimSpace(cfg.Summary.LLMClient.Provider))
	cfg.Harness.Mode = strings.ToLower(strings.TrimSpace(cfg.Harness.Mode))
	cfg.BeliefMemory.Distillation.Mode = strings.ToLower(strings.TrimSpace(cfg.BeliefMemory.Distillation.Mode))
	cfg.Memory.Specialists.Evolving = strings.TrimSpace(cfg.Memory.Specialists.Evolving)
	cfg.Memory.Specialists.BeliefDistillation = strings.TrimSpace(cfg.Memory.Specialists.BeliefDistillation)
	cfg.Memory.Specialists.MagmaConsolidation = strings.TrimSpace(cfg.Memory.Specialists.MagmaConsolidation)
	cfg.Memory.Belief.Distillation.Mode = strings.ToLower(strings.TrimSpace(cfg.Memory.Belief.Distillation.Mode))
	cfg.Memory.Magma.Retrieval.IntentClassification = strings.ToLower(strings.TrimSpace(cfg.Memory.Magma.Retrieval.IntentClassification))

	if cfg.LLMClient.Provider == "local" {
		cfg.LLMClient.OpenAI.API = "completions"
	}
	if cfg.Summary.LLMClient.Provider == "local" {
		cfg.Summary.LLMClient.OpenAI.API = "completions"
	}
	for i := range cfg.Specialists {
		if strings.TrimSpace(cfg.Specialists[i].Provider) == "" {
			cfg.Specialists[i].Provider = cfg.LLMClient.Provider
		}
		if cfg.Specialists[i].Harness != nil {
			cfg.Specialists[i].Harness.Mode = strings.ToLower(strings.TrimSpace(cfg.Specialists[i].Harness.Mode))
		}
	}
}

func validateConfig(cfg *Config) error {
	if err := validateConfigProviders(cfg); err != nil {
		return err
	}
	if err := validateConfigHarnesses(cfg); err != nil {
		return err
	}
	if err := validateLexMinifyConfig(cfg.LexMinify); err != nil {
		return err
	}
	if err := validateConfigProviderCredentials(cfg); err != nil {
		return err
	}
	if err := validateConfigWorkdir(cfg); err != nil {
		return err
	}
	if err := validateConfigExec(cfg); err != nil {
		return err
	}
	if err := validateConfigMemory(cfg); err != nil {
		return err
	}
	if err := validateConfigEmbedding(cfg); err != nil {
		return err
	}
	if err := validateConfigReranking(cfg); err != nil {
		return err
	}
	if err := validateConfigStudio(cfg); err != nil {
		return err
	}
	return nil
}

// validateConfigStudio checks the Studio section. A disabled Studio is not
// validated: an operator should be able to leave a half-written section in
// config.yaml without blocking server startup.
func validateConfigStudio(cfg *Config) error {
	studio := cfg.Studio
	if !studio.IsEnabled() {
		return nil
	}
	if studio.Assets.MaxBytes <= 0 {
		return fmt.Errorf("studio.assets.maxBytes must be positive (got %d)", studio.Assets.MaxBytes)
	}
	if studio.Assets.UploadChunkBytes <= 0 {
		return fmt.Errorf("studio.assets.uploadChunkBytes must be positive (got %d)", studio.Assets.UploadChunkBytes)
	}
	if studio.Assets.UploadChunkBytes > studio.Assets.MaxBytes {
		return fmt.Errorf("studio.assets.uploadChunkBytes (%d) must not exceed studio.assets.maxBytes (%d)",
			studio.Assets.UploadChunkBytes, studio.Assets.MaxBytes)
	}
	if len(studio.Assets.PeaksResolutions) == 0 {
		return fmt.Errorf("studio.assets.peaksResolutions must list at least one resolution")
	}
	for i, res := range studio.Assets.PeaksResolutions {
		if res <= 0 {
			return fmt.Errorf("studio.assets.peaksResolutions[%d] must be positive (got %d)", i, res)
		}
		if i > 0 && res <= studio.Assets.PeaksResolutions[i-1] {
			return fmt.Errorf("studio.assets.peaksResolutions must be in ascending order (index %d)", i)
		}
	}
	if _, ok := studioExportFormats[studio.Export.DefaultFormat]; !ok {
		return fmt.Errorf("studio.export.defaultFormat must be one of wav, flac, mp3, aac, ogg (got %q)",
			studio.Export.DefaultFormat)
	}
	if studio.Limits.MaxConcurrentJobsPerUser < 0 {
		return fmt.Errorf("studio.limits.maxConcurrentJobsPerUser must not be negative (got %d)",
			studio.Limits.MaxConcurrentJobsPerUser)
	}
	if studio.Limits.MaxJobSeconds < 0 {
		return fmt.Errorf("studio.limits.maxJobSeconds must not be negative (got %d)", studio.Limits.MaxJobSeconds)
	}
	if studio.Limits.JobQueueConcurrency < 0 {
		return fmt.Errorf("studio.limits.jobQueueConcurrency must not be negative (got %d)",
			studio.Limits.JobQueueConcurrency)
	}
	return validateStudioProviders(studio.Generation.Providers)
}

func validateStudioProviders(providers []StudioProviderConfig) error {
	seen := make(map[string]struct{}, len(providers))
	for i, provider := range providers {
		id := strings.TrimSpace(provider.ID)
		if id == "" {
			return fmt.Errorf("studio.generation.providers[%d].id is required", i)
		}
		if strings.TrimSpace(provider.Kind) == "" {
			return fmt.Errorf("studio.generation.providers[%d].kind is required", i)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("studio.generation.providers[%d].id %q is duplicate", i, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

func validateConfigProviders(cfg *Config) error {
	if err := validateProvider("llm_client.provider", cfg.LLMClient.Provider); err != nil {
		return err
	}
	if cfg.Summary.Enabled {
		if err := validateProvider("summary.llm_client.provider", cfg.Summary.LLMClient.Provider); err != nil {
			return err
		}
	}
	return nil
}

func validateConfigHarnesses(cfg *Config) error {
	if err := validateHarnessConfig("harness", cfg.Harness); err != nil {
		return err
	}
	if err := validateSkillStateConfig("skillState", cfg.SkillState); err != nil {
		return err
	}
	for i, specialist := range cfg.Specialists {
		name := strings.TrimSpace(specialist.Name)
		if name == "" {
			name = fmt.Sprintf("%d", i)
		}
		if specialist.Harness != nil {
			if err := validateHarnessConfig("specialists."+name+".harness", *specialist.Harness); err != nil {
				return err
			}
		}
		if specialist.SkillState != nil {
			if err := validateSkillStateConfig("specialists."+name+".skillState", *specialist.SkillState); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateConfigProviderCredentials(cfg *Config) error {
	// Credentials are collected during first-run onboarding. Startup must succeed
	// without an API key so the setup UI can configure the primary provider.
	_ = cfg
	return nil
}

// HasPrimaryLLMCredentials reports whether the configured primary provider has an API key.
func HasPrimaryLLMCredentials(cfg *Config) bool {
	if cfg == nil {
		return false
	}
	prov := NormalizeProvider(cfg.LLMClient.Provider)
	// Local OpenAI-compatible servers (local, llama.cpp) often need no key.
	if prov == "local" || prov == "llamacpp" {
		return true
	}
	// Check the key on the sub-config that backs the provider.
	pd, _ := ProviderDefaults(prov)
	switch pd.Backend {
	case "anthropic":
		return strings.TrimSpace(cfg.LLMClient.Anthropic.APIKey) != ""
	case "google":
		return strings.TrimSpace(cfg.LLMClient.Google.APIKey) != ""
	default:
		return strings.TrimSpace(cfg.LLMClient.OpenAI.APIKey) != ""
	}
}

func validateConfigWorkdir(cfg *Config) error {
	if strings.TrimSpace(cfg.Workdir) == "" {
		workdir, err := defaultWorkdir()
		if err != nil {
			return err
		}
		cfg.Workdir = workdir
		if err := os.MkdirAll(cfg.Workdir, 0o755); err != nil {
			return fmt.Errorf("create default workdir: %w", err)
		}
	}
	absWD, err := filepath.Abs(cfg.Workdir)
	if err != nil {
		return fmt.Errorf("resolve workdir: %w", err)
	}
	info, err := os.Stat(absWD)
	if err != nil {
		return fmt.Errorf("stat workdir: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("workdir must be a directory: %s", absWD)
	}
	cfg.Workdir = absWD
	return nil
}

func defaultWorkdir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("workdir is required when HOME is unavailable")
	}
	return filepath.Join(home, ".manifold", "projects"), nil
}

func validateConfigExec(cfg *Config) error {
	if err := ValidateSandboxMode(cfg.Exec.Sandbox); err != nil {
		return err
	}
	for _, binary := range cfg.Exec.BlockBinaries {
		if strings.Contains(binary, "/") || strings.Contains(binary, "\\") {
			return fmt.Errorf("exec.blockBinaries must contain bare binary names only (no paths): %q", binary)
		}
	}
	for i, rule := range cfg.Exec.CommandRules {
		decision := strings.ToLower(strings.TrimSpace(rule.Decision))
		switch decision {
		case "allow", "ask", "deny":
		default:
			return fmt.Errorf("exec.commandRules[%d].decision must be allow, ask, or deny (got %q)", i, rule.Decision)
		}
		if len(rule.Pattern) == 0 {
			return fmt.Errorf("exec.commandRules[%d].pattern must contain at least one argv token", i)
		}
		binary := strings.TrimSpace(rule.Pattern[0])
		if binary == "" {
			return fmt.Errorf("exec.commandRules[%d].pattern[0] must not be empty", i)
		}
		if binary == "." || binary == ".." || strings.HasPrefix(binary, "-") || strings.ContainsAny(binary, `/\`) && !filepath.IsAbs(binary) {
			return fmt.Errorf("exec.commandRules[%d].pattern[0] must be a bare binary name or an absolute path (got %q)", i, rule.Pattern[0])
		}
		for j, token := range rule.Pattern {
			if strings.TrimSpace(token) == "" {
				return fmt.Errorf("exec.commandRules[%d].pattern[%d] must not be empty", i, j)
			}
		}
	}
	return nil
}

func validateConfigMemory(cfg *Config) error {
	zero := cfg.Memory.ZeroMem
	switch strings.ToLower(strings.TrimSpace(zero.Mode)) {
	case "off", "shadow", "active":
	default:
		return fmt.Errorf("memory.zeroMem.mode must be off, shadow, or active (got %q)", zero.Mode)
	}
	switch strings.ToLower(strings.TrimSpace(zero.Provider)) {
	case "typesafe", "direct", "vercel", "gateway", "openrouter", "open-router":
	default:
		return fmt.Errorf("memory.zeroMem.provider must be typesafe, direct, vercel, gateway, or openrouter (got %q)", zero.Provider)
	}
	if zero.TimeoutMs < 0 {
		return fmt.Errorf("memory.zeroMem.timeoutMs must be non-negative")
	}
	if zero.MaxRetries < 0 {
		return fmt.Errorf("memory.zeroMem.maxRetries must be non-negative")
	}
	if zero.MaxConcurrent < 0 {
		return fmt.Errorf("memory.zeroMem.maxConcurrent must be non-negative")
	}
	for name, value := range map[string]float64{
		"minConfidence":        zero.MinConfidence,
		"correctionConfidence": zero.CorrectionConfidence,
	} {
		if value < 0 || value > 1 {
			return fmt.Errorf("memory.zeroMem.%s must be between 0 and 1 (got %g)", name, value)
		}
	}
	if cfg.EvolvingMemory.RetrievalSimilarityThreshold < 0 || cfg.EvolvingMemory.RetrievalSimilarityThreshold > 1 {
		return fmt.Errorf("evolvingMemory.retrievalSimilarityThreshold must be between 0 and 1 (got %g)", cfg.EvolvingMemory.RetrievalSimilarityThreshold)
	}
	if cfg.EvolvingMemory.MinRerankScore < 0 || cfg.EvolvingMemory.MinRerankScore > 1 {
		return fmt.Errorf("evolvingMemory.minRerankScore must be between 0 and 1 (got %g)", cfg.EvolvingMemory.MinRerankScore)
	}
	if cfg.BeliefMemory.DefaultConfidence < 0 || cfg.BeliefMemory.DefaultConfidence > 1 {
		return fmt.Errorf("beliefMemory.defaultConfidence must be between 0 and 1 (got %g)", cfg.BeliefMemory.DefaultConfidence)
	}
	if cfg.BeliefMemory.PromotionThreshold < 0 || cfg.BeliefMemory.PromotionThreshold > 1 {
		return fmt.Errorf("beliefMemory.promotionThreshold must be between 0 and 1 (got %g)", cfg.BeliefMemory.PromotionThreshold)
	}
	if err := validateBeliefMemoryConfig(cfg.BeliefMemory); err != nil {
		return err
	}
	return nil
}

func validateConfigEmbedding(cfg *Config) error {
	switch strings.ToLower(strings.TrimSpace(cfg.Embedding.Instructions.Mode)) {
	case "", "auto", "enabled", "disabled":
	default:
		return fmt.Errorf("embedding.instructions.mode must be one of auto, enabled, or disabled (got %q)", cfg.Embedding.Instructions.Mode)
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Embedding.Instructions.Format)) {
	case "", "qwen":
	default:
		return fmt.Errorf("embedding.instructions.format must be qwen (got %q)", cfg.Embedding.Instructions.Format)
	}
	return nil
}

func validateConfigReranking(cfg *Config) error {
	if cfg.Reranking.Enabled && strings.TrimSpace(cfg.Reranking.BaseURL) == "" {
		return fmt.Errorf("reranking.baseURL is required when reranking.enabled is true")
	}
	if cfg.Reranking.Timeout < 0 {
		return fmt.Errorf("reranking.timeoutSeconds must be non-negative")
	}
	return nil
}

func validateLexMinifyConfig(cfg LexMinifyConfig) error {
	if cfg.Level < 0 || cfg.Level > MaxLexMinifyLevel {
		return fmt.Errorf("lexMinify.level must be between 0 and %d (got %d)", MaxLexMinifyLevel, cfg.Level)
	}
	if cfg.CurrentRequestMaxLevel < 0 || cfg.CurrentRequestMaxLevel > MaxLexMinifyLevel {
		return fmt.Errorf("lexMinify.currentRequestMaxLevel must be between 0 and %d (got %d)", MaxLexMinifyLevel, cfg.CurrentRequestMaxLevel)
	}
	if cfg.Enabled && cfg.Level <= 0 {
		return fmt.Errorf("lexMinify.level must be between 1 and %d when enabled", MaxLexMinifyLevel)
	}
	return nil
}

func validateSkillStateConfig(path string, cfg SkillStateConfig) error {
	for _, field := range []struct {
		name  string
		value int
	}{
		{"maxSteps", cfg.MaxSteps},
		{"maxRetriesPerStep", cfg.MaxRetriesPerStep},
		{"maxStateBytes", cfg.MaxStateBytes},
		{"maxPatchBytes", cfg.MaxPatchBytes},
		{"maxObservationBytes", cfg.MaxObservationBytes},
	} {
		if field.value < 0 {
			return fmt.Errorf("%s.%s must be >= 0 (got %d)", path, field.name, field.value)
		}
	}
	if cfg.MaxPatchBytes > 0 && cfg.MaxStateBytes > 0 && cfg.MaxPatchBytes > cfg.MaxStateBytes {
		return fmt.Errorf("%s.maxPatchBytes must be <= maxStateBytes (got %d > %d)", path, cfg.MaxPatchBytes, cfg.MaxStateBytes)
	}
	return nil
}

func validateHarnessConfig(path string, cfg HarnessConfig) error {
	switch cfg.Mode {
	case "", "legacy", "guarded_chat", "workflow":
		return nil
	default:
		return fmt.Errorf("%s.mode must be one of legacy, guarded_chat, or workflow (got %q)", path, cfg.Mode)
	}
}

func validateProvider(path, provider string) error {
	if _, ok := ProviderDefaults(provider); ok {
		return nil
	}
	return fmt.Errorf("%s must be one of %s (got %q)", path, strings.Join(KnownProviders(), ", "), provider)
}

func validateBeliefMemoryConfig(cfg BeliefMemoryConfig) error {
	switch cfg.Distillation.Mode {
	case "", "simple", "llm":
	default:
		return fmt.Errorf("beliefMemory.distillation.mode must be simple or llm (got %q)", cfg.Distillation.Mode)
	}
	if cfg.Distillation.MaxCandidatesPerEpisode <= 0 {
		return fmt.Errorf("beliefMemory.distillation.maxCandidatesPerEpisode must be greater than 0")
	}
	if cfg.Distillation.MinCandidateConfidence < 0 || cfg.Distillation.MinCandidateConfidence > 1 {
		return fmt.Errorf("beliefMemory.distillation.minCandidateConfidence must be between 0 and 1 (got %g)", cfg.Distillation.MinCandidateConfidence)
	}
	if cfg.Distillation.AutoApplyMinConfidence < 0 || cfg.Distillation.AutoApplyMinConfidence > 1 {
		return fmt.Errorf("beliefMemory.distillation.autoApplyMinConfidence must be between 0 and 1 (got %g)", cfg.Distillation.AutoApplyMinConfidence)
	}
	if cfg.Distillation.AutoApplyMinConfidence < cfg.Distillation.MinCandidateConfidence {
		return fmt.Errorf("beliefMemory.distillation.autoApplyMinConfidence must be >= minCandidateConfidence")
	}
	if cfg.Retrieval.MinConfidence < 0 || cfg.Retrieval.MinConfidence > 1 {
		return fmt.Errorf("beliefMemory.retrieval.minConfidence must be between 0 and 1 (got %g)", cfg.Retrieval.MinConfidence)
	}
	if cfg.Retrieval.MaxTokensPerPrompt <= 0 {
		return fmt.Errorf("beliefMemory.retrieval.maxTokensPerPrompt must be greater than 0")
	}
	if cfg.Lifecycle.MinEvidenceForPromotion <= 0 {
		return fmt.Errorf("beliefMemory.lifecycle.minEvidenceForPromotion must be greater than 0")
	}
	if cfg.Lifecycle.MaxEvidenceAgainstPromotion < 0 {
		return fmt.Errorf("beliefMemory.lifecycle.maxEvidenceAgainstPromotion must be >= 0")
	}
	if cfg.Lifecycle.StaleAfterDays <= 0 {
		return fmt.Errorf("beliefMemory.lifecycle.staleAfterDays must be greater than 0")
	}
	if cfg.Lifecycle.StaleConfidenceDecay < 0 || cfg.Lifecycle.StaleConfidenceDecay > 1 {
		return fmt.Errorf("beliefMemory.lifecycle.staleConfidenceDecay must be between 0 and 1 (got %g)", cfg.Lifecycle.StaleConfidenceDecay)
	}
	if cfg.Enforcement.SoftPolicyThreshold < 0 || cfg.Enforcement.SoftPolicyThreshold > 1 {
		return fmt.Errorf("beliefMemory.enforcement.softPolicyThreshold must be between 0 and 1 (got %g)", cfg.Enforcement.SoftPolicyThreshold)
	}
	if cfg.Enforcement.HardConstraintThreshold < 0 || cfg.Enforcement.HardConstraintThreshold > 1 {
		return fmt.Errorf("beliefMemory.enforcement.hardConstraintThreshold must be between 0 and 1 (got %g)", cfg.Enforcement.HardConstraintThreshold)
	}
	if cfg.Enforcement.HardConstraintThreshold < cfg.Enforcement.SoftPolicyThreshold {
		return fmt.Errorf("beliefMemory.enforcement.hardConstraintThreshold must be >= softPolicyThreshold")
	}
	if cfg.Enforcement.HardConstraintMinEvidenceFor <= 0 {
		return fmt.Errorf("beliefMemory.enforcement.hardConstraintMinEvidenceFor must be greater than 0")
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func parseCommaSeparatedList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func parseInt(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(s))
}

func parseFloat(s string) (float64, error) {
	return strconv.ParseFloat(strings.TrimSpace(s), 64)
}
