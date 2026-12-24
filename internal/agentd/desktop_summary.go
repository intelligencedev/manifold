package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"manifold/internal/config"
	"math"
	"net/http"
	"strings"
	"unicode"
)

// A blank provider follows the verified chat connection. Never serialize a
// client, transport headers or resolved credentials into the settings file.
type summaryPreferences struct {
	Provider string `json:"summaryProvider"`
	Model    string `json:"summaryModel"`
	URL      string `json:"summaryUrl"`
	Secret   string `json:"summaryApiKeySecret"`
	Enabled  bool   `json:"summaryEnabled"`
	Context  int    `json:"summaryContextWindowTokens"`
	Plain    int    `json:"summaryPlainTextContextWindowTokens"`
	Reserve  int    `json:"summaryReserveBufferTokens"`
	MinKeep  int    `json:"summaryMinKeepLastMessages"`
	MaxKeep  int    `json:"summaryMaxKeepLastMessages"`
	Chunk    int    `json:"summaryMaxSummaryChunkTokens"`
	Timeout  int    `json:"summaryCallTimeoutSeconds"`
	Ceiling  int    `json:"summaryInputTokenCeiling"`
	Percent  int    `json:"summaryPostCompactionPercent"`
}

func (p summaryPreferences) valid() bool {
	for _, v := range []int{p.Context, p.Plain, p.Reserve, p.MinKeep, p.MaxKeep, p.Chunk, p.Timeout, p.Ceiling, p.Percent} {
		if v < 0 || v > math.MaxInt32 {
			return false
		}
	}
	if p.Percent > 100 || p.MaxKeep > 0 && p.MinKeep > p.MaxKeep || len(p.Model) > 512 || strings.TrimSpace(p.Model) != p.Model || strings.IndexFunc(p.Model, unicode.IsControl) >= 0 {
		return false
	}
	if p.Provider == "" {
		return p.Secret == "" && p.URL == ""
	}
	pd, known := config.ProviderDefaults(p.Provider)
	endpointPolicy := config.ProviderDefault{}
	if pd.Auth == "optional" {
		endpointPolicy = pd
	}
	if !known || p.Model == "" || p.URL == "" || len(p.URL) > 2048 || len(p.Secret) > 256 || strings.ContainsAny(p.Secret, "\x00\r\n") || strings.TrimSpace(p.Secret) != p.Secret || (p.Secret != "" && !credentialNamePattern.MatchString(p.Secret)) || validateSetupEndpoint(endpointPolicy, p.URL, p.Secret) != nil {
		return false
	}
	return pd.Auth != "oauth" || (p.URL == pd.BaseURL && p.Secret == "")
}

func (p summaryPreferences) apply(c *config.Config) {
	client := cloneSetupLLMClient(c.LLMClient)
	if p.Provider != "" {
		client = config.LLMClientConfig{Provider: p.Provider}
		client.SetActiveBaseURL(p.URL)
		pd, _ := config.ProviderDefaults(p.Provider)
		if pd.Backend == "openai" {
			client.OpenAI.API = pd.API
		}
	}
	if p.Model != "" {
		client.SetActiveModel(p.Model)
	}
	c.Summary.LLMClient = client
	applySummarySettings(c, agentdSettings{
		SummaryEnabled: p.Enabled, SummaryAPIKeySecret: p.Secret,
		SummaryContextWindowTokens: p.Context, SummaryPlainTextContextWindowTokens: p.Plain,
		SummaryReserveBufferTokens: p.Reserve, SummaryMinKeepLastMessages: p.MinKeep,
		SummaryMaxKeepLastMessages: p.MaxKeep, SummaryMaxSummaryChunkTokens: p.Chunk,
		SummaryCallTimeoutSeconds: p.Timeout, SummaryInputTokenCeiling: p.Ceiling,
		SummaryPostCompactionPercent: p.Percent,
	})
}

func summaryEdit(raw map[string]json.RawMessage) bool {
	for k := range raw {
		if strings.HasPrefix(strings.ToLower(k), "summary") || strings.HasPrefix(strings.ToLower(k), "openaisummary") {
			return true
		}
	}
	return false
}

func (a *app) saveDesktopSummary(w http.ResponseWriter, r *http.Request, raw map[string]json.RawMessage, revision uint64) {
	if !desktopEditAllowed(w, r, a.singleUser, raw, "") {
		return
	}
	delete(raw, "settingsRevision")
	for _, v := range raw {
		if string(v) == "null" {
			writeError(w, 400, errSetupInvalid)
			return
		}
	}
	// Overlay only a summary edit. Values omitted by the UI retain their current
	// settings, including the secret name unless the destination changes.
	var p summaryPreferences
	current := currentSummaryAgentdSettings(a.cfg)
	seed, _ := json.Marshal(current)
	patch, _ := json.Marshal(raw)
	dec := json.NewDecoder(bytes.NewReader(patch))
	dec.DisallowUnknownFields()
	if json.Unmarshal(seed, &p) != nil || dec.Decode(&p) != nil {
		writeError(w, 400, errSetupInvalid)
		return
	}
	if (p.Provider != current.SummaryProvider || p.URL != current.SummaryURL) && current.SummaryAPIKeySecret != "" && raw["summaryApiKeySecret"] == nil {
		writeError(w, 400, errSetupInvalid)
		return
	}
	primary := a.cfg.LLMClient
	if p.Secret == "" && config.NormalizeProvider(p.Provider) == config.NormalizeProvider(primary.Provider) && p.URL == primary.ActiveBaseURL() {
		p.Provider, p.URL = "", ""
		if p.Model == primary.ActiveModel() {
			p.Model = ""
		}
	}
	if !p.valid() {
		writeError(w, 400, errSetupInvalid)
		return
	}
	draft := *a.cfg
	p.apply(&draft)
	if !a.resolveSummarySelection(r.Context(), &draft) || p.Enabled && draft.Summary.LLMClient.ActiveModel() == "" {
		writeError(w, 400, errSetupInvalid)
		return
	}
	summary, model, err := buildSummaryLLMWithAuth(&draft, a.httpClient, a.providerAuth)
	if err != nil {
		writeError(w, 400, errSetupInvalid)
		return
	}
	if a.mgr != nil && (a.mgr.Chat == nil || a.mgr.AgentActivity == nil || a.mgr.LLMRequests == nil) {
		writeError(w, 500, errSetupSave)
		return
	}
	if !a.commitDesktopEdit(w, revision, func(doc *settingsDocument) { doc.Summary = &p }) {
		return
	}
	p.apply(a.cfg)
	a.cfg.Summary.LLMClient = draft.Summary.LLMClient
	if err := a.refreshSummaryRuntime(summary, model); err != nil {
		writeError(w, 500, errSetupSave)
		return
	}
	writeJSON(w, http.StatusOK, a.currentAgentdSettings())
}

func (a *app) resolveSummarySelection(ctx context.Context, c *config.Config) bool {
	if c.Summary.APIKeySecret == "" {
		return true
	}
	resolveSummaryAPIKey(ctx, a.namedSecretsStore, c)
	return c.Summary.LLMClient.ActiveAPIKey() != ""
}
