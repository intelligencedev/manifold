package agentd

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

func validMemoryPreferences(p *config.MemoryPreferences) bool {
	if p == nil {
		return true
	}
	m := p.Memory
	if m.Retrieval.MaxTokensPerPrompt <= 0 || m.Retrieval.TimeoutMs <= 0 || m.ZeroMem.APIKey != "" || len(m.ZeroMem.APIKeySecret) > 256 || strings.ContainsAny(m.ZeroMem.APIKeySecret, "\r\n\x00") {
		return false
	}
	if endpoint := m.ZeroMem.BaseURL; endpoint != "" && validateSetupEndpoint(config.ProviderDefault{}, endpoint, m.ZeroMem.APIKeySecret) != nil {
		return false
	}
	allowed := m.Evolving.ShadowWriteAllowedEndpoints
	if len(allowed) > 1 {
		return false
	}
	if len(allowed) == 1 {
		u, err := url.Parse(allowed[0])
		if err != nil || u.Scheme != "https" || validateSetupEndpoint(config.ProviderDefault{}, allowed[0], "") != nil || !m.Enabled || !m.Evolving.ShadowWriteClassification {
			return false
		}
	}
	var cfg config.Config
	return cfg.ApplyMemory(*p) == nil
}

// The profile contains only a named reference. Keep an unmigrated inline
// credential confined to the exact destination that supplied it at launch.
func restoreMemory(cfg *config.Config, p config.MemoryPreferences) error {
	old := cfg.Memory.ZeroMem
	z := &p.Memory.ZeroMem
	if z.APIKeySecret == "" && old.Provider == z.Provider && old.BaseURL == z.BaseURL && old.Model == z.Model && old.APIKeySecret == "" {
		z.APIKey = old.APIKey
		z.InheritDecisions = old.InheritDecisions
	}
	return cfg.ApplyMemory(p)
}

func (a *app) memoryDraft(patch map[string]any) (config.MemoryPreferences, error) {
	var empty config.MemoryPreferences
	if len(patch) > 2 || validateRetrievalPatch(patch) != nil {
		return empty, errSetupInvalid
	}
	if _, ok := patch["memory"].(map[string]any); !ok {
		return empty, errSetupInvalid
	}
	if len(patch) == 2 {
		if _, ok := patch["transit"].(map[string]any); !ok {
			return empty, errSetupInvalid
		}
	}
	base := config.MemoryPreferences{Memory: a.cfg.Memory, Transit: a.cfg.Transit}
	if saved := a.desktopSettings.current.Memory; saved != nil {
		base = *saved
	}
	old := base.Memory.ZeroMem
	base.Memory.ZeroMem.APIKey = ""
	base.Memory.ZeroMem.InheritDecisions = false
	// Do not reuse the live slice's backing array when decoding a new list.
	base.Memory.Evolving.ShadowWriteAllowedEndpoints = slices.Clone(base.Memory.Evolving.ShadowWriteAllowedEndpoints)
	raw, err := json.Marshal(patch)
	if err != nil || len(raw) > 256<<10 {
		return empty, errSetupInvalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&base) != nil {
		return empty, errSetupInvalid
	}
	// The form selects a built-in provider, never a custom destination.
	z := base.Memory.ZeroMem
	if z.BaseURL != "" && (old.BaseURL != z.BaseURL || old.Provider != z.Provider) {
		return empty, errSetupInvalid
	}
	if (old.Provider != z.Provider || old.BaseURL != z.BaseURL) && z.APIKeySecret != "" && z.APIKeySecret == old.APIKeySecret {
		return empty, errSetupInvalid
	}
	sites := base.Memory.Evolving.ShadowWriteAllowedEndpoints
	if len(sites) == 0 {
		base.Memory.Evolving.ShadowWriteAllowedEndpoints = nil
	} else if sites[0] != a.decisionDefaults().Endpoint {
		return empty, errSetupInvalid
	}
	if !validMemoryPreferences(&base) {
		return empty, errSetupInvalid
	}
	return base, nil
}

// The caller holds settingsMu. Project reuse and shadow grants are live
// controls, while the stores adopt the rest of the profile at restart.
func (a *app) saveDesktopMemory(w http.ResponseWriter, r *http.Request, patch map[string]any, revision uint64) {
	if !desktopauth.Verified(r) || !a.singleUser || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", 403)
		return
	}
	next, err := a.memoryDraft(patch)
	if err != nil {
		writeError(w, 400, errSetupInvalid)
		return
	}
	err = a.desktopSettings.commitPreferences(revision, func(doc *settingsDocument) { doc.Memory = &next })
	if errors.Is(err, errStaleRevision) {
		writeError(w, 409, err)
		return
	}
	if err != nil {
		writeError(w, 500, errors.New("Could not save memory preferences."))
		return
	}
	a.projectReuseOverride.Store(new(next.Memory.Evolving.ProjectReuse))
	a.zeroMemPolicy.Store(new(next.Memory.ZeroMem.RetrievalPolicy))
	shadow := next.Memory.Evolving
	shadow.Enabled = next.Memory.Enabled
	if err := a.configureShadowWrites(shadow); err != nil {
		writeError(w, 503, errors.New("Memory settings saved. Restart to retry background evaluation."))
		return
	}
	w.Header().Set("X-Needs-Restart", "true")
	writeJSON(w, 200, a.currentAgentdSettings())
}
