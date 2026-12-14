package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	yaml "gopkg.in/yaml.v3"

	"manifold/internal/profile"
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
	return loadWithLocations(launchMode, profile.ActiveLocations())
}

// ConfiguredDatabase returns the legacy location before a restore override.
// The user may still have a custom path during migration.
func ConfiguredDatabase() (string, error) {
	loc := profile.ActiveLocations()
	loc.Database = ""
	cfg, err := loadWithLocations("", loc)
	return cfg.Databases.SQLite.Path, err
}

func loadWithLocations(launchMode string, loc profile.Locations) (Config, error) {
	_ = LoadEnv()

	cfg := Config{}
	cfg.Tokenization.FallbackToHeuristic = true
	// Set before decoding so an explicit false survives restart.
	cfg.Memory.Retrieval.IncludeRecent = true

	configPath, found, err := ResolveConfigPath()
	if err != nil {
		return Config{}, err
	}
	if found {
		if err := loadMainConfig(configPath, &cfg); err != nil {
			if profile.DesktopActive() {
				// YAML type errors can contain source values, including keys.
				return Config{}, errors.New("cannot read desktop settings. Check for invalid settings or environment references, or choose a local profile in recovery")
			}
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
	if loc.Database != "" {
		dir, err := profile.Directory()
		if err != nil {
			return Config{}, err
		}
		path := filepath.Join(dir, loc.Database)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return Config{}, errors.New("selected database is unavailable. Choose the previous database in recovery")
		}
		cfg.Databases.SQLite.Path = path
	} else if loc.ConfiguredPath != "" {
		// A prepared rollback must never silently create an empty database
		// or follow a legacy setting that changed after confirmation.
		path := strings.TrimSpace(cfg.Databases.SQLite.Path)
		if path != loc.ConfiguredPath {
			return Config{}, errors.New("previous database location changed. Choose a verified database in recovery")
		}
		if strings.HasPrefix(path, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return Config{}, errors.New("previous database location unavailable")
			}
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return Config{}, errors.New("previous database unavailable. Choose a verified database in recovery")
		}
	}
	if loc.Workdir != "" {
		cfg.Workdir = loc.Workdir
	}
	if profile.DesktopActive() {
		if cfg.Auth.Enabled {
			return Config{}, errors.New("this profile uses shared accounts. Choose a local profile in recovery")
		}
		if cfg.Workdir != "" && !filepath.IsAbs(cfg.Workdir) {
			return Config{}, errors.New("the workspace location must be absolute. Choose a workspace in recovery")
		}
		if db := strings.TrimSpace(cfg.Databases.SQLite.Path); db != "" && !filepath.IsAbs(db) && !strings.HasPrefix(db, "~/") {
			return Config{}, errors.New("the database location must be absolute. Select a local copy in recovery")
		}
	}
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
	if raw := strings.TrimSpace(settingFromEnv(SandboxModeEnvVar)); raw != "" {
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

// LoadEnv is a no-op in the desktop app. Standalone tools retain their
// original home, working directory and example file precedence.
func LoadEnv() error {
	if profile.DesktopActive() {
		return nil
	}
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

	if profile.DesktopActive() && len(data) > 0 {
		cfg.ConfigDigest = sha256.Sum256(data)
	}
	var aliases struct {
		Browser struct {
			Enabled *bool `yaml:"enabled"`
			Chrome  struct {
				Enabled *bool `yaml:"enabled"`
			} `yaml:"chrome"`
		} `yaml:"browser"`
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
	master, chrome := aliases.Browser.Enabled, aliases.Browser.Chrome.Enabled
	cfg.Browser.ChromeExplicitlyDisabled = (master != nil && !*master) || (chrome != nil && !*chrome)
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
	if profile.DesktopActive() {
		return nil
	}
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

var desktopVariable = regexp.MustCompile(`\$\{?[A-Za-z_][A-Za-z0-9_]*`)

// Walk decoded values, not YAML comments. Do not follow alias edges.
// Every referenced node is already part of the document.
func referencesEnvironment(node *yaml.Node) bool {
	if node.Kind == yaml.ScalarNode {
		return desktopVariable.MatchString(node.Value)
	}
	for _, child := range node.Content {
		if referencesEnvironment(child) {
			return true
		}
	}
	return false
}

func readExpandedYAML(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if profile.DesktopActive() {
		// Reject legacy substitutions instead of sending a placeholder as a
		// credential or interpreting a missing value as a permissive default.
		var document yaml.Node
		if yaml.Unmarshal(data, &document) != nil || referencesEnvironment(&document) {
			return nil, errors.New("invalid desktop settings or environment reference")
		}
		return data, nil
	}
	return []byte(os.ExpandEnv(string(data))), nil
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
	root, err := DefaultConfigDir()
	if err != nil {
		return "", errors.New("workdir is required when HOME is unavailable")
	}
	return filepath.Join(root, "projects"), nil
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
	switch zero.RetrievalPolicy {
	case "", "active", "shadow", "retrieval-only":
	default:
		return fmt.Errorf("unknown Zero-Mem retrieval policy %q", zero.RetrievalPolicy)
	}
	switch strings.ToLower(strings.TrimSpace(zero.Mode)) {
	case "off", "shadow", "active":
	default:
		return fmt.Errorf("memory.zeroMem.mode must be off, shadow, or active (got %q)", zero.Mode)
	}
	switch strings.ToLower(strings.TrimSpace(zero.Provider)) {
	case "decisions", "typesafe", "direct", "vercel", "gateway", "openrouter", "open-router":
	default:
		return fmt.Errorf("memory.zeroMem.provider must be decisions, typesafe, direct, vercel, gateway, or openrouter (got %q)", zero.Provider)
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

func parseInt(s string) (int, error) {
	return strconv.Atoi(strings.TrimSpace(s))
}
