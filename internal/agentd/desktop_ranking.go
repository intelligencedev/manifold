package agentd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"manifold/internal/config"
)

type rankingPreferences struct {
	Enabled     bool   `json:"rerankEnabled"`
	URL         string `json:"rerankBaseUrl"`
	Header      string `json:"rerankApiHeader"`
	Model       string `json:"rerankModel"`
	Path        string `json:"rerankPath"`
	Instruction string `json:"rerankInstruction"`
	Secret      string `json:"rerankApiKeySecret"`
}

func (p rankingPreferences) valid() bool {
	if p.Secret != "" && !credentialNamePattern.MatchString(p.Secret) {
		return false
	}
	if p.URL == "" && !p.Enabled {
		return p.Secret == ""
	}
	endpoint := embeddingPreferences{Endpoint: p.URL, Model: p.Model, Header: p.Header, Path: p.Path, KeyName: p.Secret}
	return endpoint.valid() && len(p.Instruction) <= 64<<10
}

func (p rankingPreferences) config() config.RerankingConfig {
	return config.RerankingConfig{Enabled: p.Enabled, BaseURL: p.URL, Model: p.Model, APIHeader: p.Header, Path: p.Path, Instruction: p.Instruction, APIKeySecret: p.Secret, Timeout: 30}
}

func rankingEdit(raw map[string]json.RawMessage) bool {
	for key := range raw {
		if strings.HasPrefix(strings.ToLower(key), "rerank") {
			return true
		}
	}
	return false
}

func (a *app) saveDesktopRanking(w http.ResponseWriter, r *http.Request, raw map[string]json.RawMessage, revision uint64) {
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
	c := a.cfg.Reranking
	p := rankingPreferences{Enabled: c.Enabled, URL: c.BaseURL, Model: c.Model, Path: c.Path, Header: c.APIHeader, Instruction: c.Instruction, Secret: c.APIKeySecret}
	if saved := a.desktopSettings.current.Ranking; saved != nil {
		p = *saved
	}
	old := p
	patch, _ := json.Marshal(raw)
	dec := json.NewDecoder(bytes.NewReader(patch))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || !p.valid() || ((old.URL != p.URL || old.Path != p.Path || old.Header != p.Header) && old.Secret != "" && raw["rerankApiKeySecret"] == nil) {
		writeError(w, 400, errSetupInvalid)
		return
	}
	if p.Secret != "" && p.Enabled {
		if _, ok := a.namedSecretValue(r.Context(), systemUserID, p.Secret); !ok {
			writeError(w, 400, errSetupInvalid)
			return
		}
	}
	if a.commitDesktopEdit(w, revision, func(doc *settingsDocument) { doc.Ranking = &p }) {
		w.Header().Set("X-Needs-Restart", "true")
		writeJSON(w, http.StatusOK, a.currentAgentdSettings())
	}
}
