package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent/prompts"
	chatpkg "manifold/internal/agentd/chat"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/observability"

	yaml "gopkg.in/yaml.v3"
)

// agentdSettings mirrors the frontend AgentdSettings shape.
// promptDefaults mirrors PromptOverridesConfig with the built-in text for each
// block, letting the settings UI present the real default instead of an empty
// textarea an operator has to guess at.
type promptDefaults struct {
	SummaryInstructions        string `json:"summaryInstructions"`
	BaseSystem                 string `json:"baseSystem"`
	MemoryInstructions         string `json:"memoryInstructions"`
	ToolDiscoveryInstructions  string `json:"toolDiscoveryInstructions"`
	ToolDiscoveryDirective     string `json:"toolDiscoveryDirective"`
	SkillDiscoveryInstructions string `json:"skillDiscoveryInstructions"`
}

// memoryPromptDefaults carries the built-in system prompt behind each memory
// job, so the settings UI can show the real text instead of an empty textarea.
// Read-only: it is ignored when settings are applied.
type memoryPromptDefaults struct {
	Evolving                  string `json:"evolving"`
	BeliefDistillation        string `json:"beliefDistillation"`
	MagmaConsolidation        string `json:"magmaConsolidation"`
	MagmaIntentClassification string `json:"magmaIntentClassification"`
}

type agentdSettings struct {
	SettingsRevision    uint64           `json:"settingsRevision"`
	ProviderOptions     *providerOptions `json:"providerOptions,omitempty"`
	DisconnectPending   bool             `json:"disconnectPending,omitempty"`
	ProviderRevision    uint64           `json:"providerRevision,omitempty"`
	SummaryInstructions string           `json:"summaryInstructions"`
	// ServerConfig exposes the complete effective configuration for inspection.
	// It is intentionally read-only here; the focused settings above remain the
	// supported live-edit surface and secrets are redacted by writeJSON.
	ServerConfig *config.Config `json:"serverConfig"`
	// ConfigSource is the redacted source configuration. Saving this field
	// updates config.yaml and takes effect after restart.
	ConfigSource string `json:"configSource"`
	// ConfigPatch updates one or more top-level configuration groups. It powers
	// the focused advanced editors without requiring an operator to edit YAML.
	ConfigPatch map[string]any `json:"configPatch"`

	// Primary LLM (propagates to chat/summary/specialists by default).
	LLMProvider string `json:"llmProvider"`
	LLMAPIKey   string `json:"llmApiKey"`
	LLMModel    string `json:"llmModel"`
	LLMBaseURL  string `json:"llmBaseUrl"`

	// Unified memory master switch. Embeddings only apply when true.
	MemoryEnabled bool `json:"memoryEnabled"`

	LexMinifyEnabled                bool `json:"lexMinifyEnabled"`
	LexMinifyLevel                  int  `json:"lexMinifyLevel"`
	LexMinifyZones                  int  `json:"lexMinifyZones"`
	LexMinifyCurrentRequestMaxLevel int  `json:"lexMinifyCurrentRequestMaxLevel"`

	OpenAISummaryModel string `json:"openaiSummaryModel"`
	OpenAISummaryURL   string `json:"openaiSummaryUrl"`
	SummaryProvider    string `json:"summaryProvider"`
	SummaryModel       string `json:"summaryModel"`
	SummaryURL         string `json:"summaryUrl"`
	// SummaryAPIKeySecret names the NamedSecret holding the summary provider's
	// key. Empty inherits the primary provider's credential.
	SummaryAPIKeySecret                 string `json:"summaryApiKeySecret"`
	SummaryEnabled                      bool   `json:"summaryEnabled"`
	SummaryContextWindowTokens          int    `json:"summaryContextWindowTokens"`
	SummaryPlainTextContextWindowTokens int    `json:"summaryPlainTextContextWindowTokens"`
	SummaryReserveBufferTokens          int    `json:"summaryReserveBufferTokens"`
	SummaryMinKeepLastMessages          int    `json:"summaryMinKeepLastMessages"`
	SummaryMaxKeepLastMessages          int    `json:"summaryMaxKeepLastMessages"`
	SummaryMaxSummaryChunkTokens        int    `json:"summaryMaxSummaryChunkTokens"`
	SummaryCallTimeoutSeconds           int    `json:"summaryCallTimeoutSeconds"`
	SummaryInputTokenCeiling            int    `json:"summaryInputTokenCeiling"`
	SummaryPostCompactionPercent        int    `json:"summaryPostCompactionPercent"`
	SummaryTokenBudget                  int    `json:"summaryTokenBudget"`
	// RequestInfoEnabled reports the effective global state. Read-only: the
	// global gate is retired (always on) and request_info is disabled per
	// specialist, so a value sent here is ignored.
	RequestInfoEnabled bool `json:"requestInfoEnabled"`

	PromptBaseSystem                string `json:"promptBaseSystem"`
	PromptMemoryInstructions        string `json:"promptMemoryInstructions"`
	PromptToolDiscoveryInstructions string `json:"promptToolDiscoveryInstructions"`
	// PromptToolDiscoveryDirective overrides the per-turn directive appended to
	// the user message when deferred tool discovery is active.
	PromptToolDiscoveryDirective     string `json:"promptToolDiscoveryDirective"`
	PromptSkillDiscoveryInstructions string `json:"promptSkillDiscoveryInstructions"`
	// PromptDefaults carries the built-in text behind each overridable block so
	// the UI can show operators what a blank override falls back to. Read-only:
	// it is ignored when settings are applied.
	PromptDefaults promptDefaults `json:"promptDefaults"`
	// MemoryPromptDefaults does the same for the per-job memory system prompts.
	MemoryPromptDefaults memoryPromptDefaults `json:"memoryPromptDefaults"`

	EmbedBaseURL string `json:"embedBaseUrl"`
	EmbedModel   string `json:"embedModel"`
	EmbedAPIKey  string `json:"embedApiKey"`
	// EmbedAPIKeySecret names the NamedSecret holding the embedding key. It is
	// the supported way to set the credential; the raw key stays for configs
	// that predate named secrets.
	EmbedAPIKeySecret                   string            `json:"embedApiKeySecret"`
	EmbedAPIHeader                      string            `json:"embedApiHeader"`
	EmbedAPIHeaders                     map[string]string `json:"embedApiHeaders"`
	EmbedPath                           string            `json:"embedPath"`
	EmbedInstructionMode                string            `json:"embedInstructionMode"`
	EmbedInstructionFormat              string            `json:"embedInstructionFormat"`
	EmbedDefaultQueryInstruction        string            `json:"embedDefaultQueryInstruction"`
	EmbedRAGQueryInstruction            string            `json:"embedRagQueryInstruction"`
	EmbedEvolvingMemoryQueryInstruction string            `json:"embedEvolvingMemoryQueryInstruction"`
	EmbedTransitQueryInstruction        string            `json:"embedTransitQueryInstruction"`

	RerankAPIKeySecret string            `json:"rerankApiKeySecret"`
	RerankEnabled      bool              `json:"rerankEnabled"`
	RerankBaseURL      string            `json:"rerankBaseUrl"`
	RerankModel        string            `json:"rerankModel"`
	RerankInstruction  string            `json:"rerankInstruction"`
	RerankAPIKey       string            `json:"rerankApiKey"`
	RerankAPIHeader    string            `json:"rerankApiHeader"`
	RerankAPIHeaders   map[string]string `json:"rerankApiHeaders"`
	RerankPath         string            `json:"rerankPath"`

	AgentRunTimeoutSeconds  int `json:"agentRunTimeoutSeconds"`
	StreamRunTimeoutSeconds int `json:"streamRunTimeoutSeconds"`
	WorkflowTimeoutSeconds  int `json:"workflowTimeoutSeconds"`

	BlockBinaries string                   `json:"blockBinaries"`
	CommandRules  []config.ExecCommandRule `json:"commandRules"`
	// SandboxMode reports the immutable running mode. SandboxModePending is
	// the next-start mode: focused settings saves (Settings > Timeouts &
	// Safety) set it to persist exec.sandbox.mode for the next launch, and
	// config source/patch saves report it the same way. It never alters the
	// running process.
	SandboxMode        string `json:"sandboxMode,omitempty"`
	SandboxModePending string `json:"sandboxModePending,omitempty"`
	// SandboxModeEffective/SandboxModeSource report the resolved launch mode
	// and where it came from. Read-only status: values sent here are ignored.
	SandboxModeEffective string `json:"sandboxModeEffective,omitempty"`
	SandboxModeSource    string `json:"sandboxModeSource,omitempty"`
	// SandboxEnabled is the deprecated alias for SandboxMode. Omitted/true
	// maps to enforced, false maps to permissive. Reported for compatibility;
	// focused settings cannot change or persist it.
	SandboxEnabled               *bool    `json:"sandboxEnabled,omitempty"`
	SandboxFailIfUnavailable     *bool    `json:"sandboxFailIfUnavailable,omitempty"`
	SandboxReadPaths             []string `json:"sandboxReadPaths"`
	SandboxNetworkEnabled        *bool    `json:"sandboxNetworkEnabled,omitempty"`
	SandboxNetworkAllowedDomains []string `json:"sandboxNetworkAllowedDomains,omitempty"`
	MaxCommandSeconds            int      `json:"maxCommandSeconds"`
	OutputTruncateBytes          int      `json:"outputTruncateBytes"`
	ToolOutputTokenLimit         int      `json:"toolOutputTokenLimit"`
	MaxTerminalSessions          int      `json:"maxTerminalSessions"`
	MaxTerminalRuntimeSeconds    int      `json:"maxTerminalRuntimeSeconds"`
	TerminalIdleTTLSeconds       int      `json:"terminalIdleTTLSeconds"`
	TerminalOutputBufferBytes    int      `json:"terminalOutputBufferBytes"`

	OTELServiceName string `json:"otelServiceName"`
	ServiceVersion  string `json:"serviceVersion"`
	Environment     string `json:"environment"`
	OTLPEndpoint    string `json:"otelExporterOtlpEndpoint"`

	LogPath  string `json:"logPath"`
	LogLevel string `json:"logLevel"`

	// WebSearXNGURL is the single SearXNG endpoint setting; the former
	// searxngUrl alias was removed as a duplicate of this same value.
	WebSearXNGURL string `json:"webSearxngUrl"`

	// DatabaseURL is the single primary-DSN setting. The former dbUrl and
	// postgresDsn aliases wrote this same value and were removed.
	DatabaseURL string `json:"databaseUrl"`

	SearchBackend string `json:"searchBackend"`
	SearchDSN     string `json:"searchDsn"`
	SearchIndex   string `json:"searchIndex"`

	VectorBackend string `json:"vectorBackend"`
	VectorDSN     string `json:"vectorDsn"`
	VectorIndex   string `json:"vectorIndex"`
	VectorDims    int    `json:"vectorDimensions"`
	VectorMetric  string `json:"vectorMetric"`

	GraphBackend string `json:"graphBackend"`
	GraphDSN     string `json:"graphDsn"`
}

func normalizedSummaryInstructions(value string) string {
	return discardRedundantPromptOverride(strings.TrimSpace(value), prompts.DefaultSummaryInstructions)
}

func (a *app) currentSummaryInstructions() string {
	if value := a.summaryInstructions.Load(); value != nil {
		return *value
	}
	return ""
}

func (a *app) publishSummaryInstructions(value string) {
	a.cfg.Summary.Instructions = value
	a.summaryInstructions.Store(&value)
}

func (a *app) agentdConfigHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.settingsMu.Lock()
		defer a.settingsMu.Unlock()
		switch r.Method {
		case http.MethodGet:
			a.handleGetAgentdConfig(w, r)
		case http.MethodPost, http.MethodPut, http.MethodPatch:
			a.handleUpdateAgentdConfig(w, r)
		default:
			w.Header().Set("Allow", "GET, POST, PUT, PATCH")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		}
	}
}

func (a *app) handleGetAgentdConfig(w http.ResponseWriter, r *http.Request) {
	// Auth gate if enabled
	if a.cfg.Auth.Enabled {
		if _, err := a.requireUserID(r); err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer realm=\"sio\"")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	writeJSON(w, http.StatusOK, a.currentAgentdSettings())
}

func (a *app) handleUpdateAgentdConfig(w http.ResponseWriter, r *http.Request) {
	// Auth gate if enabled
	if a.cfg.Auth.Enabled {
		if _, err := a.requireUserID(r); err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer realm=\"sio\"")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	focusedSettings := hasFocusedSettingsIntent(body)
	var rawPayload map[string]json.RawMessage
	if err := json.Unmarshal(body, &rawPayload); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// serverConfig is read-only inspection data echoed by the frontend. It may
	// contain redacted values that cannot be decoded into config.Config.
	delete(rawPayload, "serverConfig")
	delete(rawPayload, "providerOptions")
	sanitizedBody, err := json.Marshal(rawPayload)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	payload, err := decodeSettingsUpdate(currentAgentdSettings(a.cfg), rawPayload, sanitizedBody)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if patch, ok := payload.ConfigPatch["providerOptions"]; ok {
		if len(payload.ConfigPatch) != 1 || len(rawPayload) != 2 {
			writeError(w, 400, fmt.Errorf("Save provider options separately."))
			return
		}
		a.saveProviderOptions(w, payload.ProviderRevision, patch)
		return
	}
	if a.desktopSettings != nil {
		if payload.LogLevel != a.cfg.LogLevel || payload.LogPath != "" && payload.LogPath != a.cfg.LogPath || patchContains(payload.ConfigPatch, "loglevel", "logpath") {
			writeError(w, 400, errors.New("Use Diagnostics to change logging."))
			return
		}
		if payload.OTLPEndpoint != "" {
			writeError(w, http.StatusBadRequest, fmt.Errorf("desktop diagnostics stay local"))
			return
		}
		if patchContains(payload.ConfigPatch, "obs", "databases") {
			writeError(w, http.StatusBadRequest, fmt.Errorf("use Diagnostics or Workspace & data for local storage"))
			return
		}
		if patchContains(payload.ConfigPatch, "maxsteps", "maxtoolparallelism") {
			writeError(w, http.StatusBadRequest, fmt.Errorf("use Agent limits and sandbox to change execution limits"))
			return
		}
		if _, ok := rawPayload["memoryEnabled"]; ok && payload.MemoryEnabled != a.cfg.Memory.Enabled {
			writeError(w, 400, errSetupInvalid)
			return
		}
		if promptEdit(rawPayload) {
			a.saveDesktopPrompts(w, r, rawPayload, payload.SettingsRevision)
			return
		}
		if summaryEdit(rawPayload) {
			a.saveDesktopSummary(w, r, rawPayload, payload.SettingsRevision)
			return
		}
		if patchContains(payload.ConfigPatch, "models", "harness", "skillstate", "archaeology", "imagetool", "tooldefaults") {
			if desktopEditAllowed(w, r, a.singleUser, rawPayload, "configPatch") {
				a.saveRuntimePanel(w, payload.ConfigPatch, payload.SettingsRevision)
			}
			return
		}
		if patchContains(payload.ConfigPatch, "decisions") {
			if desktopEditAllowed(w, r, a.singleUser, rawPayload, "configPatch") {
				a.saveDesktopDecisions(w, payload.ConfigPatch, payload.SettingsRevision)
			}
			return
		}
		if patchContains(payload.ConfigPatch, "memory", "evolvingmemory", "beliefmemory", "magma", "transit") {
			if len(rawPayload) != 2 || rawPayload["settingsRevision"] == nil || string(rawPayload["settingsRevision"]) == "null" {
				writeError(w, 400, errSetupInvalid)
				return
			}
			a.saveDesktopMemory(w, r, payload.ConfigPatch, payload.SettingsRevision)
			return
		}
		for name, patch := range payload.ConfigPatch {
			group := normalizedConfigKey(name)
			if group != "tts" && group != "stt" {
				continue
			}
			if name != group || len(payload.ConfigPatch) != 1 || len(rawPayload) != 2 || rawPayload["settingsRevision"] == nil || string(rawPayload["settingsRevision"]) == "null" {
				writeError(w, 400, fmt.Errorf("Save speech settings separately with their revision."))
				return
			}
			a.saveSpeech(w, r, group, patch, payload.SettingsRevision)
			return
		}
		// Changes to the primary selection go through the same verification command
		// as onboarding. Other settings saves must not rewrite a legacy provider.
		primary := a.cfg.LLMClient
		if payload.ConfigSource != "" || patchContains(payload.ConfigPatch, "llmclient") || payload.LLMAPIKey != "" || config.NormalizeProvider(payload.LLMProvider) != config.NormalizeProvider(primary.Provider) || payload.LLMModel != primary.ActiveModel() || payload.LLMBaseURL != primary.ActiveBaseURL() {
			writeError(w, http.StatusConflict, fmt.Errorf("Use Change provider to verify this selection before saving."))
			return
		}
		if len(payload.ConfigPatch) > 0 {
			writeError(w, http.StatusBadRequest, errSetupInvalid)
			return
		}
		if rankingEdit(rawPayload) {
			a.saveDesktopRanking(w, r, rawPayload, payload.SettingsRevision)
		} else {
			a.saveLaunchTuning(w, r, rawPayload, payload.SettingsRevision)
		}
		return
	}
	if _, ok := rawPayload["summaryInstructions"]; ok && len(rawPayload) == 1 {
		value := normalizedSummaryInstructions(payload.SummaryInstructions)
		if err := editSettingsYAML(a.cfg, func(root map[string]any) {
			setNestedMapValue(root, []string{"summary", "instructions"}, value)
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		a.publishSummaryInstructions(value)
		writeJSON(w, http.StatusOK, a.currentAgentdSettings())
		return
	}
	// Validate mode choices before any config-source/group persistence. A bad
	// next-launch choice must not leave a partially saved configuration.
	if err := validateSandboxModeSettings(payload); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := rejectLiveSandboxModeChange(payload, a.cfg.Exec.Sandbox.EffectiveMode()); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !focusedSettings && strings.TrimSpace(payload.ConfigSource) != "" {
		if err := persistConfigSource(payload.ConfigSource); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		w.Header().Set("X-Needs-Restart", "true")
		writeJSON(w, http.StatusOK, a.persistedAgentdSettings())
		return
	}
	// A config-group patch is applied whenever one is present. The settings view
	// spreads its focused fields into the same request, so gating this on the
	// absence of focused intent silently discarded the group edit.
	patchApplied := false
	if len(payload.ConfigPatch) > 0 {
		decisions, err := persistConfigPatch(payload.ConfigPatch)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		patchApplied = true
		if group, ok := payload.ConfigPatch["evolvingMemory"].(map[string]any); ok {
			if enabled, ok := group["projectReuse"].(bool); ok {
				a.projectReuseOverride.Store(&enabled)
			}
		}
		if group, ok := payload.ConfigPatch["memory"].(map[string]any); ok {
			if zero, ok := group["zeroMem"].(map[string]any); ok {
				if policy, ok := zero["retrievalPolicy"].(string); ok {
					a.zeroMemPolicy.Store(&policy)
				}
			}
		}
		if shadowSettingsPatched(payload.ConfigPatch) {
			cfg, err := config.Load()
			if err == nil {
				err = a.configureShadowWrites(cfg.EvolvingMemory)
			}
			if err != nil {
				writeError(w, http.StatusInternalServerError, fmt.Errorf("apply saved shadow memory settings: %w", err))
				return
			}
		}
		if _, ok := payload.ConfigPatch["tts"]; ok {
			cfg, err := config.Load()
			if err != nil {
				writeError(w, http.StatusInternalServerError, fmt.Errorf("reload saved speech settings: %w", err))
				return
			}
			a.ttsOverride.Store(&cfg.TTS)
		}
		if decisions != nil {
			a.decisionsOverride.Store(decisions)
		}
		_, speechChanged := payload.ConfigPatch["tts"]
		if decisions != nil || speechChanged || shadowOnlyPatch(payload.ConfigPatch) {
			if !focusedSettings && len(payload.ConfigPatch) == 1 {
				writeJSON(w, http.StatusOK, a.currentAgentdSettings())
				return
			}
		}
		if !focusedSettings {
			w.Header().Set("X-Needs-Restart", "true")
			writeJSON(w, http.StatusOK, a.persistedAgentdSettings())
			return
		}
	}
	payload = normalizeAgentdSettings(payload)
	payload.CommandRules = nil

	// The running sandbox mode is launch-owned: a focused settings save may
	// echo it but must not change it. The next-start mode is edited through
	// sandboxModePending (Settings > Timeouts & Safety) and persisted to
	// config.yaml below. Config source/patch saves are also next-start
	// configuration and are handled on their own paths above.
	draft := *a.cfg
	if err := applyAgentdSettings(&draft, payload); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	next := a.llm
	connection := a.primaryConnection
	if a.httpClient != nil {
		next, connection, err = buildPrimary(draft.LLMClient, a.httpClient, a.providerAuth)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("could not prepare the selected provider"))
			return
		}
	}
	resolveEmbeddingAPIKey(r.Context(), a.namedSecretsStore, &draft)
	resolveZeroMemAPIKey(r.Context(), a.namedSecretsStore, &draft)
	resolveSummaryAPIKey(r.Context(), a.namedSecretsStore, &draft)
	summary, model, err := buildSummaryLLMWithAuth(&draft, a.httpClient, a.providerAuth)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("could not prepare the summary provider"))
		return
	}
	if a.mgr != nil && (a.mgr.Chat == nil || a.mgr.SpecialistActivity == nil || a.mgr.LLMRequests == nil) {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("chat storage is unavailable"))
		return
	}

	persisted := payload
	publish := func() error {
		return editSettingsYAML(&draft, func(root map[string]any) {
			if !sameProviderEndpoint(a.cfg.LLMClient, draft.LLMClient) {
				block := draft.LLMClient.Backend()
				deleteNestedMapValue(root, []string{"llm_client", block, "extraHeaders"})
				deleteNestedMapValue(root, []string{"llm_client", block, "apiKey"})
			}
			if a.primaryCredentialStore != nil {
				persisted.LLMAPIKey = ""
				deleteNestedMapValue(root, []string{"llm_client", draft.LLMClient.Backend(), "apiKey"})
			}
			applyAgentdSettingsYAML(root, persisted)
		})
	}
	err = commitSetup(a.primaryCredentialStore, draft.LLMClient, publish)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("could not save settings. Check storage and retry"))
		return
	}
	// All fallible provider construction and persistence precedes activation.
	// Apply only the edited fields. Other services read launch-only fields.
	if err := applyAgentdSettings(a.cfg, payload); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	a.cfg.LLMClient = draft.LLMClient
	a.cfg.Embedding = draft.Embedding
	a.cfg.Summary.LLMClient = draft.Summary.LLMClient
	a.cfg.Memory.ZeroMem = draft.Memory.ZeroMem
	a.refreshLexMinifyRuntime()
	a.refreshToolOutputRuntime()
	if a.httpClient != nil {
		a.llm, a.primaryConnection = next, connection
		if a.engine != nil {
			a.engine.LLM = next
			a.engine.Model = resolveLLMClientModel(draft.LLMClient)
		}
	}
	a.publishSummaryInstructions(normalizedSummaryInstructions(payload.SummaryInstructions))
	if err := a.refreshSummaryRuntime(summary, model); err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("refresh summary runtime: %w", err))
		return
	}
	if a.specRegistry != nil {
		a.specRegistry.SetPromptOverrides(promptInstructionOverrides(a.cfg))
		a.specRegistry.SetRequestInfoEnabled(config.RequestInfoEnabled(a.cfg.RequestInfoEnabled))
	}
	a.refreshEngineSystemPrompt()

	// Indicate that a restart is required for some changes to fully apply.
	w.Header().Set("X-Needs-Restart", "true")
	if patchApplied {
		// Group values live only on disk until restart, so report the persisted
		// state or the settings view would show the patch reverting.
		writeJSON(w, http.StatusOK, a.persistedAgentdSettings())
		return
	}
	writeJSON(w, http.StatusOK, a.currentAgentdSettings())
}

// decodeSettingsUpdate overlays a settings request onto the current settings.
// Views save only the fields they own (the memory panel sends memoryEnabled and
// a configPatch), and decoding into a zero value applied every omitted field as
// its zero: summaries switched off and secret selections were cleared.
//
// Credentials and DSNs are not seeded. The live config holds their resolved
// values (a secret's plaintext, an env-expanded DSN), which must not be written
// to config.yaml, and their apply and persist paths already treat "" as keep.
// A redacted placeholder echoed back from GET also means keep.
func decodeSettingsUpdate(current agentdSettings, raw map[string]json.RawMessage, body []byte) (agentdSettings, error) {
	payload := current
	payload.ServerConfig = nil
	payload.ConfigSource = ""
	payload.ConfigPatch = nil
	payload.CommandRules = nil
	payload.LLMAPIKey = ""
	payload.EmbedAPIKey = ""
	payload.RerankAPIKey = ""
	payload.DatabaseURL = ""
	payload.SearchDSN = ""
	payload.VectorDSN = ""
	payload.GraphDSN = ""
	// json.Unmarshal merges into an existing map; a sent map must replace it.
	if _, ok := raw["embedApiHeaders"]; ok {
		payload.EmbedAPIHeaders = nil
	}
	if _, ok := raw["rerankApiHeaders"]; ok {
		payload.RerankAPIHeaders = nil
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return agentdSettings{}, err
	}
	if rawMode, supplied := raw["sandboxModePending"]; supplied {
		var requested string
		if err := json.Unmarshal(rawMode, &requested); err != nil {
			return agentdSettings{}, fmt.Errorf("sandboxModePending must be enforced, permissive, or off")
		}
		mode, err := config.ParseSandboxMode(requested)
		if err != nil {
			return agentdSettings{}, fmt.Errorf("sandboxModePending: %w", err)
		}
		payload.SandboxModePending = string(mode)
	}
	if _, hasAlias := raw["sandboxEnabled"]; hasAlias {
		if _, hasMode := raw["sandboxMode"]; !hasMode {
			// Validate a legacy-only request against the running mode rather
			// than letting the seeded explicit mode mask an attempted change.
			payload.SandboxMode = ""
		}
	}
	for _, field := range []*string{
		&payload.LLMAPIKey, &payload.EmbedAPIKey, &payload.RerankAPIKey,
		&payload.DatabaseURL, &payload.SearchDSN, &payload.VectorDSN, &payload.GraphDSN,
	} {
		if *field == observability.RedactedValue {
			*field = ""
		}
	}
	return payload, nil
}

func patchContains(patch map[string]any, keys ...string) bool {
	for group, next := range patch {
		if group == "__root" {
			values, _ := next.(map[string]any)
			if patchContains(values, keys...) {
				return true
			}
		}
		if slices.Contains(keys, normalizedConfigKey(group)) {
			return true
		}
	}
	return false
}

func hasFocusedSettingsIntent(body []byte) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return false
	}
	for field := range fields {
		switch field {
		case "serverConfig", "configSource", "configPatch":
		default:
			return true
		}
	}
	return false
}

func shadowOnlyPatch(patch map[string]any) bool {
	if len(patch) != 1 {
		return false
	}
	group, _ := patch["evolvingMemory"].(map[string]any)
	if m, ok := patch["memory"].(map[string]any); ok && len(m) == 1 {
		group, _ = m["evolving"].(map[string]any)
	}
	return len(group) == 1 && group["shadowWriteClassification"] != nil
}

func shadowSettingsPatched(patch map[string]any) bool {
	legacy, _ := patch["evolvingMemory"].(map[string]any)
	group, _ := patch["memory"].(map[string]any)
	unified, _ := group["evolving"].(map[string]any)
	for _, g := range []map[string]any{legacy, unified} {
		if _, ok := g["shadowWriteClassification"]; ok {
			return true
		}
		if _, ok := g["shadowWriteAllowedEndpoints"]; ok {
			return true
		}
	}
	_, changed := group["enabled"]
	return changed
}

func (a *app) currentAgentdSettings() agentdSettings {
	settings := currentAgentdSettings(a.cfg)

	cfg := *a.cfg
	cfg.Decisions = a.decisionDefaults()
	cfg.TTS = a.speechConfig()
	cfg.STT = a.transcriptionConfig()
	if shadow := a.shadowConfig; shadow != nil {
		cfg.EvolvingMemory.ShadowWriteClassification = shadow.ShadowWriteClassification
		cfg.Memory.Evolving.ShadowWriteClassification = shadow.ShadowWriteClassification
		cfg.EvolvingMemory.ShadowWriteAllowedEndpoints = shadow.ShadowWriteAllowedEndpoints
		cfg.Memory.Evolving.ShadowWriteAllowedEndpoints = shadow.ShadowWriteAllowedEndpoints
	}
	if v := a.projectReuseOverride.Load(); v != nil {
		cfg.EvolvingMemory.ProjectReuse = *v
	}
	if policy := a.zeroMemPolicy.Load(); policy != nil {
		cfg.Memory.ZeroMem.RetrievalPolicy = *policy
	}
	a.projectDesktopProvider(&settings, &cfg)
	settings.ServerConfig = &cfg
	a.projectLaunchSettings(&settings, &cfg)
	return settings
}

// persistedAgentdSettings re-reads config.yaml so a save response reports the
// values that were just written. Patch and source saves persist to disk without
// mutating the running a.cfg (callers set X-Needs-Restart), so responding with
// the in-memory config would hand the settings view stale data and make a saved
// edit look reverted.
func (a *app) persistedAgentdSettings() agentdSettings {
	cfg, err := config.Load()
	if err != nil {
		log.Warn().Err(err).Msg("reload config after save failed; reporting in-memory config")
		return a.currentAgentdSettings()
	}
	// Model context windows are consulted through a package-level registry, so
	// they can take effect immediately rather than waiting for a restart.
	if a.desktopSettings == nil || a.desktopSettings.current.Runtime.Models == nil {
		llm.SetContextWindowOverrides(cfg.Models.ContextWindows, cfg.Models.DefaultContextWindowTokens)
	}

	if a.desktopSettings != nil {
		cfg.LLMClient = a.cfg.LLMClient
		localDiagnostics(&cfg)
	}
	settings := currentAgentdSettings(&cfg)

	projectPromptAgentdSettings(&settings, &cfg, a.cfg.Exec.Sandbox.EffectiveMode())
	a.projectDesktopProvider(&settings, &cfg)
	settings.ServerConfig = &cfg
	a.projectLaunchSettings(&settings, &cfg)
	settings.SandboxMode = a.cfg.Exec.Sandbox.EffectiveMode().String()
	settings.SandboxEnabled = a.cfg.Exec.Sandbox.EffectiveMode().LegacyEnabled()
	settings.SandboxModeEffective = a.cfg.Exec.Sandbox.EffectiveMode().String()
	settings.SandboxModeSource = string(a.cfg.Exec.Sandbox.Resolution.Source)
	return settings
}

// configuredSandboxMode reports disk configuration independently of launch
// flags/environment. A config file that never mentions the sandbox expresses no
// next-start preference, so this returns empty and the UI falls back to the
// running mode instead of presenting the default as an explicit selection. It
// is display-only and never enters the runtime config.
func configuredSandboxMode(source string) string {
	if strings.TrimSpace(source) == "" {
		return ""
	}
	var cfg struct {
		Exec struct {
			Sandbox config.ExecSandboxConfig `yaml:"sandbox"`
		} `yaml:"exec"`
	}
	if err := yaml.Unmarshal([]byte(source), &cfg); err != nil {
		return ""
	}
	if strings.TrimSpace(string(cfg.Exec.Sandbox.Mode)) == "" && cfg.Exec.Sandbox.Enabled == nil {
		return ""
	}
	if err := config.ValidateSandboxMode(cfg.Exec.Sandbox); err != nil {
		return ""
	}
	config.NormalizeSandboxMode(&cfg.Exec.Sandbox)
	return string(cfg.Exec.Sandbox.Mode)
}

func currentConfigSource() string {
	contents, err := os.ReadFile(findConfigYAMLPath())
	if err != nil {
		return ""
	}
	var root map[string]any
	if yaml.Unmarshal(contents, &root) != nil {
		return string(contents)
	}
	redacted, ok := observability.RedactValue(root).(map[string]any)
	if !ok {
		return string(contents)
	}
	contents, err = yaml.Marshal(redacted)
	if err != nil {
		return ""
	}
	return string(contents)
}

func persistConfigSource(source string) error {
	if err := validateConfigSource(source); err != nil {
		return err
	}
	var next map[string]any
	if err := yaml.Unmarshal([]byte(source), &next); err != nil {
		return err
	}

	existing, err := readSettingsYAML(findConfigYAMLPath())
	if err != nil {
		return err
	}
	restoreRedactedConfigValues(next, existing)
	return writeConfigMap(next)
}

func validateRetrievalPatch(patch map[string]any) error {
	raw, ok := patch["memory"]
	if !ok {
		return nil
	}
	group, ok := raw.(map[string]any)
	if !ok {
		return errors.New("memory settings must be an object")
	}
	raw, ok = group["retrieval"]
	if !ok {
		return nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return errors.New("retrieval settings must be an object")
	}
	for _, field := range []string{"maxTokensPerPrompt", "timeoutMs"} {
		v, present := values[field]
		if !present {
			continue
		}
		b, err := json.Marshal(v)
		var n int32
		if err != nil || json.Unmarshal(b, &n) != nil || n < 1 {
			return fmt.Errorf("memory retrieval %s must be a positive whole number", field)
		}
	}
	return nil
}

func persistConfigPatch(patch map[string]any) (*config.DecisionsConfig, error) {
	if len(patch) == 0 {
		return nil, fmt.Errorf("configuration patch is required")
	}
	if err := validateRetrievalPatch(patch); err != nil {
		return nil, err
	}
	root, err := readSettingsYAML(findConfigYAMLPath())
	if err != nil {
		return nil, err
	}
	for group, next := range patch {
		if strings.TrimSpace(group) == "" {
			return nil, fmt.Errorf("configuration group name is required")
		}
		if group == "__root" {
			values, ok := next.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("root configuration patch must be an object")
			}
			for key, value := range values {
				key = configRootKey(root, key)
				if value == "[REDACTED]" {
					continue
				}
				root[key] = value
			}
			continue
		}
		group = configRootKey(root, group)
		if next == "[REDACTED]" {
			continue
		}
		if nested, ok := next.(map[string]any); ok {
			if existing, ok := root[group].(map[string]any); ok {
				restoreRedactedConfigValues(nested, existing)
				// Merge instead of replace: editors that expose only part of a
				// group (ConfigGroup.includeKeys, or a purpose-built form) would
				// otherwise drop every key they do not render.
				root[group] = mergeConfigGroup(existing, nested)
				continue
			}
		}
		root[group] = next
	}
	if group, ok := patch["memory"].(map[string]any); ok {
		if zero, ok := group["zeroMem"].(map[string]any); ok {
			if value, exists := zero["retrievalPolicy"]; exists {
				switch value {
				case "", "active", "shadow", "retrieval-only":
				default:
					return nil, fmt.Errorf("invalid Zero-Mem retrievalPolicy")
				}
			}
		}
	}
	if _, changed := patch["tts"]; changed {
		raw, err := json.Marshal(root[configRootKey(root, "tts")])
		if err != nil {
			return nil, err
		}
		var speech *config.TTSConfig
		if err := json.Unmarshal(raw, &speech); err != nil {
			return nil, fmt.Errorf("invalid speech settings: %w", err)
		}
		if speech == nil {
			return nil, fmt.Errorf("speech settings must be an object")
		}
	}
	var decisions *config.DecisionsConfig
	if _, changed := patch["decisions"]; changed {
		raw, err := json.Marshal(root["decisions"])
		if err != nil {
			return nil, err
		}
		var d config.DecisionsConfig
		if err = json.Unmarshal(raw, &d); err != nil {
			return nil, err
		}
		if err = validateDecisionDefaults(d); err != nil {
			return nil, err
		}
		decisions = &d
	}
	if err := writeConfigMap(root); err != nil {
		return nil, err
	}
	return decisions, nil
}

// mergeConfigGroup overlays patch onto existing, one level deep. Keys carried in
// the patch win outright (including arrays); keys absent from the patch keep
// their stored value.
func mergeConfigGroup(existing, patch map[string]any) map[string]any {
	merged := make(map[string]any, len(existing)+len(patch))
	maps.Copy(merged, existing)
	for key, value := range patch {
		merged[configRootKey(merged, key)] = value
	}
	return merged
}

func configRootKey(root map[string]any, requested string) string {
	for key := range root {
		if normalizedConfigKey(key) == normalizedConfigKey(requested) {
			return key
		}
	}
	return requested
}

func normalizedConfigKey(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	return strings.NewReplacer("_", "", "-", "").Replace(key)
}

func writeConfigMap(root map[string]any) error {
	contents, err := yaml.Marshal(root)
	if err != nil {
		return err
	}
	path := findConfigYAMLPath()
	if err := ensureConfigParentDir(path); err != nil {
		return err
	}
	return writeSettingsFile(path, contents)
}

func validateConfigSource(source string) error {
	var root map[string]any
	if err := yaml.Unmarshal([]byte(source), &root); err != nil {
		return fmt.Errorf("invalid YAML: %w", err)
	}
	if len(root) == 0 {
		return fmt.Errorf("configuration must contain a top-level mapping")
	}
	// Validate the sandbox mode early so an invalid file
	// produces a useful 400 here instead of a cryptic startup failure on the
	// next restart.
	var sandboxProbe struct {
		Exec struct {
			Sandbox config.ExecSandboxConfig `yaml:"sandbox"`
		} `yaml:"exec"`
	}
	if err := yaml.Unmarshal([]byte(source), &sandboxProbe); err != nil {
		return fmt.Errorf("invalid YAML: %w", err)
	}
	if err := config.ValidateSandboxModePair(sandboxProbe.Exec.Sandbox); err != nil {
		return err
	}
	return nil
}

func restoreRedactedConfigValues(next, existing map[string]any) {
	for key, value := range next {
		if value == "[REDACTED]" {
			if original, ok := existing[key]; ok {
				next[key] = original
			}
			continue
		}
		nested, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if original, ok := existing[key].(map[string]any); ok {
			restoreRedactedConfigValues(nested, original)
		}
	}
}

func (a *app) refreshSummaryRuntime(summaryLLM llm.Provider, summaryModel string) error {
	a.summaryLLM = summaryLLM
	if a.mgr != nil {
		if err := a.initChatMemory(a.cfg, *a.mgr, summaryLLM, summaryModel); err != nil {
			return err
		}
	}
	if a.engine != nil {
		a.engine.SummaryEnabled = a.cfg.Summary.Enabled || a.cfg.SummaryEnabled
		a.engine.SummaryReserveBufferTokens = firstPositiveInt(a.cfg.Summary.ReserveBufferTokens, a.cfg.SummaryReserveBufferTokens)
		a.engine.SummaryMinKeepLastMessages = firstPositiveInt(a.cfg.Summary.MinKeepLastMessages, a.cfg.SummaryMinKeepLastMessages)
		a.engine.SummaryMaxSummaryChunkTokens = firstPositiveInt(a.cfg.Summary.MaxSummaryChunkTokens, a.cfg.SummaryMaxSummaryChunkTokens)
		a.engine.SummaryCallTimeout = chatpkg.SummaryCallTimeout(a.cfg)
		a.engine.ContextWindowTokens = a.chatSummaryContextSize(0, a.engine.Model)
		a.engine.SummaryInputTokenCeiling = a.cfg.Summary.InputTokenCeiling
		a.engine.SummaryPostCompactionPercent = a.cfg.Summary.PostCompactionPercent
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(observability.RedactValue(v))
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

// Desktop settings never inspect the working directory to decide what
// will apply at next launch, nor expose the absolute profile log path.
func (a *app) projectLaunchSettings(settings *agentdSettings, cfg *config.Config) {
	if a.desktopSettings == nil {
		settings.ConfigSource = currentConfigSource()
		settings.SandboxModePending = configuredSandboxMode(settings.ConfigSource)
		return
	}
	// All published panels have passed the same validation on write and load.
	_ = cfg.ApplyRuntime(a.desktopSettings.current.Runtime)
	if t := a.desktopSettings.current.Tuning; t != nil {
		_ = t.apply(cfg)
		projectLexMinify(settings, cfg)
		projectRuntimeAgentdSettings(settings, cfg)
		projectEmbeddingAgentdSettings(settings, cfg)
	}
	if ranking := a.desktopSettings.current.Ranking; ranking != nil {
		cfg.Reranking = ranking.config()
	}
	cfg.Reranking.APIKey, cfg.Reranking.Headers = "", nil
	projectRerankAgentdSettings(settings, cfg)
	settings.RerankAPIKeySecret = cfg.Reranking.APIKeySecret
	if len(cfg.ToolAllowList) == 0 {
		cfg.ToolAllowList = config.DefaultAgentToolAllowList()
	}
	if p := a.desktopSettings.current.Prompts; p != nil {
		p.apply(cfg)
		projectPromptAgentdSettings(settings, cfg, cfg.Exec.Sandbox.EffectiveMode())
	}
	if p := a.desktopSettings.current.Memory; p != nil {
		// The document was validated before publication. Project the next launch
		// without mutating the running workers or consulting the previous YAML.
		if err := cfg.ApplyMemory(*p); err == nil {
			settings.MemoryEnabled = cfg.Memory.Enabled
		}
	}
	settings.SettingsRevision = a.desktopSettings.current.Revision
	settings.ConfigSource = ""
	settings.LogPath, cfg.LogPath = "", ""
	settings.SandboxModePending = firstNonEmptyTrimmed(a.desktopSettings.current.Execution.Sandbox, a.cfg.Exec.Sandbox.EffectiveMode().String())
}
