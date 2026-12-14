package agentd

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	yaml "gopkg.in/yaml.v3"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/magma"
	"manifold/internal/agent/prompts"
	"manifold/internal/config"
)

func TestAgentdSettings_ServerConfigIsSerializedForTheFrontend(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	writeJSON(recorder, 200, agentdSettings{
		ServerConfig: &config.Config{Workdir: "/workspace", MaxSteps: 12},
	})
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	var response map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode settings response: %v", err)
	}
	var serverConfig map[string]any
	if err := json.Unmarshal(response["serverConfig"], &serverConfig); err != nil {
		t.Fatalf("decode server config: %v", err)
	}
	if serverConfig["workdir"] != "/workspace" || serverConfig["maxSteps"] != float64(12) {
		t.Fatalf("expected complete server config in response, got %#v", serverConfig)
	}
}

// The panel pre-fills its instruction textareas from these keys, so the wire
// names must stay stable and the text must survive writeJSON's redaction.
func TestAgentdSettings_MemoryPromptDefaultsSurviveSerialization(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	writeJSON(recorder, 200, currentAgentdSettings(&config.Config{}))

	var response struct {
		MemoryPromptDefaults struct {
			Evolving                  string `json:"evolving"`
			BeliefDistillation        string `json:"beliefDistillation"`
			MagmaConsolidation        string `json:"magmaConsolidation"`
			MagmaIntentClassification string `json:"magmaIntentClassification"`
		} `json:"memoryPromptDefaults"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode settings response: %v", err)
	}

	got := map[string]string{
		"evolving":                  response.MemoryPromptDefaults.Evolving,
		"beliefDistillation":        response.MemoryPromptDefaults.BeliefDistillation,
		"magmaConsolidation":        response.MemoryPromptDefaults.MagmaConsolidation,
		"magmaIntentClassification": response.MemoryPromptDefaults.MagmaIntentClassification,
	}
	for key, value := range got {
		if strings.TrimSpace(value) == "" {
			t.Fatalf("memoryPromptDefaults.%s was empty in the JSON response", key)
		}
	}
	if got["evolving"] != memory.DefaultReMemSystemPrompt() {
		t.Fatal("evolving prompt was altered in transit")
	}
	if got["magmaIntentClassification"] != magma.DefaultIntentSystemPrompt() {
		t.Fatal("magma intent prompt was altered in transit")
	}
}

func TestValidateConfigSource_RejectsInvalidYAML(t *testing.T) {
	t.Parallel()

	if err := validateConfigSource("memory: ["); err == nil {
		t.Fatal("expected invalid YAML to be rejected")
	}
}

// The duplicate searxngUrl/dbUrl/postgresDsn aliases were removed; each value
// now has exactly one setting, so an edit can no longer be shadowed by a stale
// alias carried back from a GET.
func TestNormalizeAgentdSettings_UsesSingleCanonicalFields(t *testing.T) {
	t.Parallel()

	settings := normalizeAgentdSettings(agentdSettings{
		WebSearXNGURL: "  https://web.example  ",
		DatabaseURL:   "  postgres://canonical  ",
	})

	if settings.WebSearXNGURL != "https://web.example" {
		t.Fatalf("expected trimmed searxng URL, got %q", settings.WebSearXNGURL)
	}
	if settings.DatabaseURL != "postgres://canonical" {
		t.Fatalf("expected trimmed database URL, got %q", settings.DatabaseURL)
	}
}

func TestApplyAgentdSettings_UsesNormalizedAliases(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	settings := agentdSettings{
		WebSearXNGURL:                       "https://web.example",
		SummaryContextWindowTokens:          32000,
		SummaryPlainTextContextWindowTokens: 8192,
		SummaryReserveBufferTokens:          25000,
		SummaryMinKeepLastMessages:          4,
		SummaryMaxKeepLastMessages:          12,
		SummaryMaxSummaryChunkTokens:        4096,
		SummaryCallTimeoutSeconds:           120,
		EmbedInstructionMode:                "enabled",
		EmbedInstructionFormat:              "qwen",
		EmbedRAGQueryInstruction:            "Retrieve relevant passages.",
		PromptBaseSystem:                    "Base system",
		PromptMemoryInstructions:            "[memory] custom [/memory]",
		PromptToolDiscoveryInstructions:     "[tool_discovery] custom [/tool_discovery]",
		PromptSkillDiscoveryInstructions:    "[skill_discovery] custom [/skill_discovery]",
		RerankEnabled:                       true,
		RerankBaseURL:                       "http://localhost:8203",
		RerankModel:                         "qwen3-reranker-0.6b",
		RerankInstruction:                   "Classify whether the document matches the query topic",
		CommandRules: []config.ExecCommandRule{{
			ID:       "allow-go-test",
			Decision: "allow",
			Pattern:  []string{"go", "test"},
			Contexts: []string{"cli"},
		}},
		SandboxEnabled:               boolPtr(false),
		SandboxFailIfUnavailable:     boolPtr(true),
		SandboxReadPaths:             []string{"/private/etc/ssl", "readonly-cache"},
		SandboxNetworkEnabled:        boolPtr(false),
		SandboxNetworkAllowedDomains: []string{"example.com"},
	}

	if err := applyAgentdSettings(cfg, settings); err != nil {
		t.Fatalf("applyAgentdSettings error: %v", err)
	}

	if cfg.Web.SearXNGURL != "https://web.example" {
		t.Fatalf("expected normalized web searxng URL, got %q", cfg.Web.SearXNGURL)
	}
	if cfg.Summary.PlainTextContextWindowTokens != 8192 {
		t.Fatalf("expected plain text summary context tokens, got %d", cfg.Summary.PlainTextContextWindowTokens)
	}
	if cfg.Summary.ContextWindowTokens != 32000 || cfg.SummaryContextWindowTokens != 32000 {
		t.Fatalf("expected summary context tokens to sync, nested=%d top=%d", cfg.Summary.ContextWindowTokens, cfg.SummaryContextWindowTokens)
	}
	if cfg.Summary.MaxSummaryChunkTokens != 4096 || cfg.SummaryMaxSummaryChunkTokens != 4096 {
		t.Fatalf("expected summary chunk tokens to sync, nested=%d top=%d", cfg.Summary.MaxSummaryChunkTokens, cfg.SummaryMaxSummaryChunkTokens)
	}
	if got := currentAgentdSettings(cfg); got.SummaryTokenBudget != 24000 {
		t.Fatalf("expected projected summary token budget 24000, got %d", got.SummaryTokenBudget)
	}
	if cfg.Embedding.Instructions.Mode != "enabled" || cfg.Embedding.Instructions.RAGQuery != "Retrieve relevant passages." {
		t.Fatalf("expected embedding instruction settings, got %+v", cfg.Embedding.Instructions)
	}
	if cfg.PromptOverrides.BaseSystem != "Base system" ||
		cfg.PromptOverrides.MemoryInstructions != "[memory] custom [/memory]" ||
		cfg.PromptOverrides.ToolDiscoveryInstructions != "[tool_discovery] custom [/tool_discovery]" ||
		cfg.PromptOverrides.SkillDiscoveryInstructions != "[skill_discovery] custom [/skill_discovery]" {
		t.Fatalf("expected prompt overrides, got %+v", cfg.PromptOverrides)
	}
	if !cfg.Reranking.Enabled || cfg.Reranking.BaseURL != "http://localhost:8203" || cfg.Reranking.Model != "qwen3-reranker-0.6b" {
		t.Fatalf("expected reranking settings, got %+v", cfg.Reranking)
	}
	if cfg.Reranking.Instruction != "Classify whether the document matches the query topic" {
		t.Fatalf("expected reranking instruction, got %q", cfg.Reranking.Instruction)
	}
	if currentAgentdSettings(cfg).RerankInstruction != "Classify whether the document matches the query topic" {
		t.Fatalf("expected GET projection to include reranking instruction")
	}
	if len(cfg.Exec.CommandRules) != 1 || cfg.Exec.CommandRules[0].ID != "allow-go-test" {
		t.Fatalf("expected command rules to apply, got %+v", cfg.Exec.CommandRules)
	}
	// The settings API reports the sandbox mode but must not change it: this
	// config's mode stays whatever it was before the save (enforced default
	// here), even though the payload carried the deprecated enabled=false.
	if got := cfg.Exec.Sandbox.EffectiveMode(); got != config.SandboxModeEnforced {
		t.Fatalf("settings save must not change the live sandbox mode, got %q", got)
	}
	if !reflect.DeepEqual(cfg.Exec.Sandbox.ReadPaths, []string{"/private/etc/ssl", "readonly-cache"}) {
		t.Fatalf("expected sandbox read paths to apply, got %+v", cfg.Exec.Sandbox.ReadPaths)
	}
	if cfg.Exec.Sandbox.Network.Enabled == nil || *cfg.Exec.Sandbox.Network.Enabled || len(cfg.Exec.Sandbox.Network.AllowedDomains) != 1 {
		t.Fatalf("expected sandbox network settings, got %+v", cfg.Exec.Sandbox.Network)
	}
	if got := currentAgentdSettings(cfg); len(got.CommandRules) != 1 || got.CommandRules[0].ID != "allow-go-test" || got.SandboxEnabled == nil || !*got.SandboxEnabled || !reflect.DeepEqual(got.SandboxReadPaths, []string{"/private/etc/ssl", "readonly-cache"}) {
		t.Fatalf("expected GET projection to include exec security settings, got %+v", got)
	}
}

func TestApplyAgentdSettings_RejectsPathLikeBlockBinaries(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	err := applyAgentdSettings(cfg, agentdSettings{BlockBinaries: "git,/bin/rm"})
	if err == nil {
		t.Fatal("expected validation error for path-like block binary")
	}
}

func TestApplyAgentdSettingsYAML_UsesNormalizedAliases(t *testing.T) {
	t.Parallel()

	root := map[string]any{}
	applyAgentdSettingsYAML(root, agentdSettings{
		WebSearXNGURL:                       "https://web.example",
		DatabaseURL:                         "postgres://canonical",
		SummaryContextWindowTokens:          32000,
		SummaryPlainTextContextWindowTokens: 8192,
		SummaryReserveBufferTokens:          25000,
		SummaryMinKeepLastMessages:          4,
		SummaryMaxKeepLastMessages:          12,
		SummaryMaxSummaryChunkTokens:        4096,
		SummaryCallTimeoutSeconds:           120,
		BlockBinaries:                       "git, rg",
		EmbedInstructionMode:                "enabled",
		EmbedInstructionFormat:              "qwen",
		EmbedEvolvingMemoryQueryInstruction: "Retrieve relevant memories.",
		PromptBaseSystem:                    "Base system",
		PromptMemoryInstructions:            "[memory] custom [/memory]",
		PromptToolDiscoveryInstructions:     "[tool_discovery] custom [/tool_discovery]",
		PromptSkillDiscoveryInstructions:    "[skill_discovery] custom [/skill_discovery]",
		RerankEnabled:                       true,
		RerankBaseURL:                       "http://localhost:8203",
		RerankModel:                         "qwen3-reranker-0.6b",
		RerankInstruction:                   "Classify whether the document matches the query topic",
		CommandRules: []config.ExecCommandRule{{
			ID:       "allow-go-test",
			Decision: "allow",
			Pattern:  []string{"go", "test"},
			Contexts: []string{"cli"},
		}},
		SandboxEnabled:               boolPtr(false),
		SandboxFailIfUnavailable:     boolPtr(true),
		SandboxNetworkEnabled:        boolPtr(false),
		SandboxNetworkAllowedDomains: []string{"example.com"},
	})

	web, ok := root["web"].(map[string]any)
	if !ok || web["searXNGURL"] != "https://web.example" {
		t.Fatalf("expected normalized web URL in YAML map, got %#v", root["web"])
	}
	databases, ok := root["databases"].(map[string]any)
	if !ok || databases["defaultDSN"] != "postgres://canonical" {
		t.Fatalf("expected normalized DSN in YAML map, got %#v", root["databases"])
	}
	execCfg, ok := root["exec"].(map[string]any)
	if !ok {
		t.Fatalf("expected exec config in YAML map")
	}
	summaryCfg, ok := root["summary"].(map[string]any)
	if !ok || summaryCfg["contextWindowTokens"] != 32000 || summaryCfg["plainTextContextWindowTokens"] != 8192 || summaryCfg["reserveBufferTokens"] != 25000 {
		t.Fatalf("expected summary budget settings in YAML map, got %#v", root["summary"])
	}
	if root["summaryContextWindowTokens"] != 32000 || root["summaryReserveBufferTokens"] != 25000 {
		t.Fatalf("expected top-level summary aliases in YAML map, got %#v", root)
	}
	binaries, ok := execCfg["blockBinaries"].([]string)
	if !ok || len(binaries) != 2 || binaries[0] != "git" || binaries[1] != "rg" {
		t.Fatalf("expected split block binaries, got %#v", execCfg["blockBinaries"])
	}
	if _, ok := execCfg["commandRules"]; ok {
		t.Fatalf("command rules should not be written to YAML map, got %#v", execCfg["commandRules"])
	}
	sandboxCfg, ok := execCfg["sandbox"].(map[string]any)
	if !ok || sandboxCfg["failIfUnavailable"] != true {
		t.Fatalf("expected sandbox config in YAML map, got %#v", execCfg["sandbox"])
	}
	// Sandbox mode is launch-owned: focused settings saves write
	// exec.sandbox.mode/enabled only when the payload explicitly requests a
	// next-start mode via sandboxModePending (Settings > Timeouts & Safety).
	// A plain focused save without that request leaves the file untouched.
	// Raw configSource/configPatch edits persist a mode the same way.
	if _, ok := sandboxCfg["enabled"]; ok {
		t.Fatalf("focused settings must not persist sandbox enabled, got %#v", sandboxCfg)
	}
	if _, ok := sandboxCfg["mode"]; ok {
		t.Fatalf("focused settings must not persist sandbox mode, got %#v", sandboxCfg)
	}
	networkCfg, ok := sandboxCfg["network"].(map[string]any)
	if !ok || networkCfg["enabled"] != false {
		t.Fatalf("expected sandbox network config in YAML map, got %#v", sandboxCfg["network"])
	}
	embeddingCfg, ok := root["embedding"].(map[string]any)
	if !ok {
		t.Fatalf("expected embedding config in YAML map")
	}
	instructions, ok := embeddingCfg["instructions"].(map[string]any)
	if !ok || instructions["mode"] != "enabled" || instructions["evolvingMemoryQuery"] != "Retrieve relevant memories." {
		t.Fatalf("expected embedding instructions in YAML map, got %#v", embeddingCfg["instructions"])
	}
	promptOverrides, ok := root["promptOverrides"].(map[string]any)
	if !ok || promptOverrides["baseSystem"] != "Base system" || promptOverrides["memoryInstructions"] != "[memory] custom [/memory]" {
		t.Fatalf("expected prompt overrides in YAML map, got %#v", root["promptOverrides"])
	}
	rerankingCfg, ok := root["reranking"].(map[string]any)
	if !ok || rerankingCfg["enabled"] != true || rerankingCfg["baseURL"] != "http://localhost:8203" || rerankingCfg["model"] != "qwen3-reranker-0.6b" {
		t.Fatalf("expected reranking config in YAML map, got %#v", root["reranking"])
	}
	if rerankingCfg["instruction"] != "Classify whether the document matches the query topic" {
		t.Fatalf("expected reranking instruction in YAML map, got %#v", root["reranking"])
	}
}

func TestApplyAgentdSettings_LexMinifyDefaultsOff(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	if err := applyAgentdSettings(cfg, agentdSettings{}); err != nil {
		t.Fatalf("applyAgentdSettings error: %v", err)
	}
	if cfg.LexMinify.Enabled || cfg.LexMinify.EffectiveLevel() != 0 {
		t.Fatalf("expected lexMinify off, got %+v", cfg.LexMinify)
	}
}

func TestApplyAgentdSettings_LexMinifyEnableRecommended(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	if err := applyAgentdSettings(cfg, agentdSettings{LexMinifyEnabled: true}); err != nil {
		t.Fatalf("applyAgentdSettings error: %v", err)
	}
	if !cfg.LexMinify.Enabled || cfg.LexMinify.Level != config.RecommendedLexMinifyLevel {
		t.Fatalf("expected enabled recommended level, got %+v", cfg.LexMinify)
	}
	got := currentAgentdSettings(cfg)
	if !got.LexMinifyEnabled || got.LexMinifyLevel != config.RecommendedLexMinifyLevel {
		t.Fatalf("projection mismatch: %+v", got)
	}
}

// The settings UI seeds each prompt textarea with the built-in text so an
// operator can read it. Saving that untouched form must not pin a copy: the
// override has to stay empty so the agent keeps following the shipped prompt.
func TestApplyPromptOverrideSettings_TreatsBuiltInTextAsNoOverride(t *testing.T) {
	t.Parallel()

	builtin := prompts.DefaultInstructionBlocks()
	cfg := &config.Config{}
	applyPromptOverrideSettings(cfg, agentdSettings{
		PromptBaseSystem:                 builtin.BaseSystem,
		PromptMemoryInstructions:         builtin.MemoryInstructions,
		PromptToolDiscoveryInstructions:  builtin.ToolDiscoveryInstructions,
		PromptToolDiscoveryDirective:     builtin.ToolDiscoveryDirective,
		PromptSkillDiscoveryInstructions: builtin.SkillDiscoveryInstructions,
	})

	if cfg.PromptOverrides != (config.PromptOverridesConfig{}) {
		t.Fatalf("built-in prompt text was stored as an override: %+v", cfg.PromptOverrides)
	}
}

func TestApplyPromptOverrideSettings_KeepsGenuineEdits(t *testing.T) {
	t.Parallel()

	builtin := prompts.DefaultInstructionBlocks()
	edited := builtin.MemoryInstructions + "\n- Also remember the deployment target."

	cfg := &config.Config{}
	applyPromptOverrideSettings(cfg, agentdSettings{
		PromptBaseSystem:         builtin.BaseSystem,
		PromptMemoryInstructions: edited,
	})

	if cfg.PromptOverrides.BaseSystem != "" {
		t.Fatalf("unedited base system should not be stored: %q", cfg.PromptOverrides.BaseSystem)
	}
	if cfg.PromptOverrides.MemoryInstructions != edited {
		t.Fatalf("edited memory instructions = %q, want %q", cfg.PromptOverrides.MemoryInstructions, edited)
	}
}

func TestCurrentAgentdSettings_ExposesPromptDefaults(t *testing.T) {
	t.Parallel()

	settings := currentAgentdSettings(&config.Config{})
	builtin := prompts.DefaultInstructionBlocks()

	if settings.PromptDefaults.BaseSystem != builtin.BaseSystem {
		t.Fatalf("base system default not exposed to the UI")
	}
	if settings.PromptDefaults.MemoryInstructions != builtin.MemoryInstructions {
		t.Fatalf("memory default not exposed to the UI")
	}
	if settings.PromptDefaults.ToolDiscoveryDirective != builtin.ToolDiscoveryDirective {
		t.Fatalf("tool discovery directive default not exposed to the UI")
	}
	// Defaults are informational; the stored overrides stay empty.
	if settings.PromptBaseSystem != "" {
		t.Fatalf("unset override leaked default text: %q", settings.PromptBaseSystem)
	}
}

func TestCurrentAgentdSettings_ExposesMemoryPromptDefaults(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{}
	cfg.BeliefMemory.Distillation.MaxCandidatesPerEpisode = 7
	settings := currentAgentdSettings(cfg)
	defaults := settings.MemoryPromptDefaults

	if defaults.Evolving != memory.DefaultReMemSystemPrompt() {
		t.Fatal("evolving/ReMem default not exposed to the UI")
	}
	if defaults.MagmaConsolidation != magma.DefaultConsolidationSystemPrompt() {
		t.Fatal("magma consolidation default not exposed to the UI")
	}
	if defaults.MagmaIntentClassification != magma.DefaultIntentSystemPrompt() {
		t.Fatal("magma intent default not exposed to the UI")
	}
	// The belief prompt embeds the configured candidate cap, so the text the UI
	// shows must match what the distiller actually sends.
	if defaults.BeliefDistillation != belief.DefaultSystemPrompt(7) {
		t.Fatal("belief default not rendered with the configured candidate cap")
	}
	if !strings.Contains(defaults.BeliefDistillation, "at most 7 candidates") {
		t.Fatalf("belief default did not pick up the configured cap: %q", defaults.BeliefDistillation)
	}
	// Defaults are informational; the stored overrides stay empty.
	if settings.ServerConfig != nil && settings.ServerConfig.Memory.Instructions.Evolving != "" {
		t.Fatal("unset memory instruction leaked default text into config")
	}
}

// A group editor that renders only part of a group (ConfigGroup.includeKeys, or
// a purpose-built form) must not wipe the keys it does not show.
func TestPersistConfigPatch_PreservesUnrenderedGroupKeys(t *testing.T) {
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

	original := `exec:
  maxCommandSeconds: 45
  blockBinaries: []
  commandRules:
    - id: default:cat
      decision: allow
  sandbox:
    enabled: true
    readPaths:
      - /private/etc/ssl
`
	if err := os.WriteFile(filepath.Join(tmpDir, "config.yaml"), []byte(original), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// Patch carries only the two keys the execution-policy editor renders.
	patch := map[string]any{
		"exec": map[string]any{
			"commandRules":  []any{map[string]any{"id": "custom:rg", "decision": "allow"}},
			"blockBinaries": []any{"curl"},
		},
	}
	if _, err := persistConfigPatch(patch); err != nil {
		t.Fatalf("persistConfigPatch() error: %v", err)
	}

	contents, err := os.ReadFile(filepath.Join(tmpDir, "config.yaml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var root map[string]any
	if err := yaml.Unmarshal(contents, &root); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	execCfg, ok := root["exec"].(map[string]any)
	if !ok {
		t.Fatalf("exec group missing after patch: %#v", root)
	}
	if execCfg["maxCommandSeconds"] != 45 {
		t.Fatalf("maxCommandSeconds dropped by partial patch: %#v", execCfg["maxCommandSeconds"])
	}
	sandbox, ok := execCfg["sandbox"].(map[string]any)
	if !ok || sandbox["enabled"] != true {
		t.Fatalf("sandbox settings dropped by partial patch: %#v", execCfg["sandbox"])
	}
	rules, ok := execCfg["commandRules"].([]any)
	if !ok || len(rules) != 1 {
		t.Fatalf("expected patched command rules, got %#v", execCfg["commandRules"])
	}
	if rule, ok := rules[0].(map[string]any); !ok || rule["id"] != "custom:rg" {
		t.Fatalf("command rules not replaced by the patch: %#v", rules[0])
	}
}

func TestPersistConfigPatchStoresZeroMemSecretReference(t *testing.T) {
	t.Chdir(t.TempDir())

	original := `memory:
  enabled: true
  retrieval:
    timeoutMs: 700
  zeroMem:
    mode: active
    provider: typesafe
    apiKey: ${TYPESAFE_API_KEY}
`
	if err := os.WriteFile(filepath.Join(".", "config.yaml"), []byte(original), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	patch := map[string]any{
		"memory": map[string]any{
			"zeroMem": map[string]any{
				"mode":         "active",
				"provider":     "typesafe",
				"apiKeySecret": "JEV_KEY",
			},
		},
	}
	if _, err := persistConfigPatch(patch); err != nil {
		t.Fatalf("persistConfigPatch() error: %v", err)
	}

	contents, err := os.ReadFile(filepath.Join(".", "config.yaml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	var root map[string]any
	if err := yaml.Unmarshal(contents, &root); err != nil {
		t.Fatalf("parse config: %v", err)
	}
	memoryCfg, ok := root["memory"].(map[string]any)
	if !ok {
		t.Fatalf("memory group missing after patch: %#v", root)
	}
	zeroMem, ok := memoryCfg["zeroMem"].(map[string]any)
	if !ok {
		t.Fatalf("zeroMem group missing after patch: %#v", memoryCfg)
	}
	if zeroMem["apiKeySecret"] != "JEV_KEY" {
		t.Fatalf("apiKeySecret = %#v, want JEV_KEY", zeroMem["apiKeySecret"])
	}
	if _, ok := zeroMem["apiKey"]; ok {
		t.Fatalf("plain apiKey should be removed when a named secret is selected: %#v", zeroMem)
	}
	if memoryCfg["enabled"] != true {
		t.Fatalf("unrelated memory setting was dropped: %#v", memoryCfg)
	}
}

func TestApplyAgentdSettingsRefusesRetiredStorage(t *testing.T) {
	t.Parallel()
	valid := agentdSettings{EmbedInstructionMode: "auto", EmbedInstructionFormat: "qwen"}
	for name, edit := range map[string]func(*agentdSettings){
		"address":        func(s *agentdSettings) { s.DatabaseURL = "postgres://db.invalid/manifold" },
		"family address": func(s *agentdSettings) { s.VectorDSN = "http://qdrant.invalid" },
		"backend":        func(s *agentdSettings) { s.SearchBackend = "postgres" },
		"unknown":        func(s *agentdSettings) { s.GraphBackend = "bogus" },
	} {
		settings := valid
		edit(&settings)
		cfg := &config.Config{}
		require.Error(t, applyAgentdSettings(cfg, settings), name)
		require.Empty(t, cfg.Databases, name)
	}

	// An address that SQLite already overrides must not block other edits.
	cfg := &config.Config{Databases: config.DBConfig{Backend: "sqlite", DefaultDSN: "postgres://db.invalid/manifold"}}
	settings := valid
	settings.DatabaseURL = cfg.Databases.DefaultDSN
	settings.GraphBackend = "memory"
	require.NoError(t, applyAgentdSettings(cfg, settings))
	require.Equal(t, "memory", cfg.Databases.Graph.Backend)
}
