package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/observability"
	"manifold/internal/realtime"
	"manifold/internal/realtime/geminilive"
	"manifold/internal/realtime/llamacppomni"
	"manifold/internal/realtime/openairealtime"
)

const maxRealtimeProfiles = 24

type realtimeSettingsResponse struct {
	Revision uint64                       `json:"revision"`
	Config   config.RealtimeConfig        `json:"config"`
	Adapters []realtime.AdapterDescriptor `json:"adapters"`
}

func (a *app) realtimeConfig() config.RealtimeConfig {
	if saved := a.realtimeOverride.Load(); saved != nil {
		return cloneRealtimeConfig(*saved)
	}
	if a.cfg != nil {
		return cloneRealtimeConfig(a.cfg.Realtime)
	}
	return config.RealtimeConfig{Mode: "cascaded"}
}

func cloneRealtimeConfig(cfg config.RealtimeConfig) config.RealtimeConfig {
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = "cascaded"
	}
	if len(cfg.Profiles) == 0 {
		cfg.Profiles = []config.RealtimeProfile{}
		return cfg
	}
	out := make([]config.RealtimeProfile, len(cfg.Profiles))
	for i, p := range cfg.Profiles {
		cp := p
		if p.PersistTranscript != nil {
			v := *p.PersistTranscript
			cp.PersistTranscript = &v
		}
		if len(p.NonSpokenBudgetsWhileListening) > 0 {
			cp.NonSpokenBudgetsWhileListening = append([]int(nil), p.NonSpokenBudgetsWhileListening...)
		}
		if len(p.NonSpokenBudgetsWhileSpeaking) > 0 {
			cp.NonSpokenBudgetsWhileSpeaking = append([]int(nil), p.NonSpokenBudgetsWhileSpeaking...)
		}
		if len(p.ToolAllowList) > 0 {
			cp.ToolAllowList = append([]string(nil), p.ToolAllowList...)
		}
		if len(p.ExtraParams) > 0 {
			cp.ExtraParams = make(map[string]any, len(p.ExtraParams))
			for k, v := range p.ExtraParams {
				cp.ExtraParams[k] = v
			}
		}
		out[i] = cp
	}
	cfg.Profiles = out
	return cfg
}

func newDefaultRealtimeRegistry(httpClient *http.Client) *realtime.Registry {
	return realtime.NewRegistry(
		llamacppomni.New(httpClient),
		openairealtime.NewOpenAI(httpClient),
		openairealtime.NewOpenRouter(httpClient),
		geminilive.New(httpClient),
	)
}

func (doc settingsDocument) validRealtime() bool {
	if doc.Realtime == nil {
		return true
	}
	return validateRealtimeConfig(*doc.Realtime) == nil
}

func validateRealtimeConfig(cfg config.RealtimeConfig) error {
	if cfg.Mode != "" && cfg.Mode != "cascaded" && cfg.Mode != "native" {
		return fmt.Errorf("invalid realtime mode %q", cfg.Mode)
	}
	if len(cfg.Profiles) > maxRealtimeProfiles {
		return fmt.Errorf("too many realtime profiles (max %d)", maxRealtimeProfiles)
	}
	reg := newDefaultRealtimeRegistry(nil)
	seen := make(map[string]struct{}, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		if err := validateRealtimeProfile(reg, p); err != nil {
			return err
		}
		if _, dup := seen[p.ID]; dup {
			return fmt.Errorf("duplicate realtime profile id %q", p.ID)
		}
		seen[p.ID] = struct{}{}
	}
	if cfg.ActiveProfileID != "" {
		if _, ok := seen[cfg.ActiveProfileID]; !ok {
			return fmt.Errorf("activeProfileId %q does not match any saved profile", cfg.ActiveProfileID)
		}
	}
	return nil
}

func validateRealtimeProfile(reg *realtime.Registry, p config.RealtimeProfile) error {
	id := strings.TrimSpace(p.ID)
	name := strings.TrimSpace(p.Name)
	if id == "" || len(id) > 128 || strings.ContainsAny(id, "\x00\r\n") {
		return errors.New("profile id is required and must be valid")
	}
	if name == "" || len(name) > 128 || strings.ContainsAny(name, "\x00\r\n") {
		return errors.New("profile name is required")
	}
	if len(p.Model) > 256 || strings.ContainsAny(p.Model, "\x00\r\n") {
		return errors.New("invalid model name")
	}
	if len(p.Voice) > 128 || strings.ContainsAny(p.Voice, "\x00\r\n") {
		return errors.New("invalid voice name")
	}
	if len(p.SystemPrompt) > 16384 {
		return errors.New("system prompt exceeds 16 KiB limit")
	}
	if len(p.APIKeySecret) > 256 || strings.ContainsAny(p.APIKeySecret, "\x00\r\n") || strings.TrimSpace(p.APIKeySecret) != p.APIKeySecret {
		return errors.New("invalid apiKeySecret reference")
	}
	if p.InputSampleRate != 0 && (p.InputSampleRate < 8000 || p.InputSampleRate > 48000) {
		return errors.New("inputSampleRate must be between 8000 and 48000")
	}
	if p.OutputSampleRate != 0 && (p.OutputSampleRate < 8000 || p.OutputSampleRate > 48000) {
		return errors.New("outputSampleRate must be between 8000 and 48000")
	}
	if p.ChunkMs != 0 && (p.ChunkMs < 100 || p.ChunkMs > 2000) {
		return errors.New("chunkMs must be between 100 and 2000")
	}
	if p.InitTimeoutSeconds != 0 && (p.InitTimeoutSeconds < 10 || p.InitTimeoutSeconds > 300) {
		return errors.New("initTimeoutSeconds must be between 10 and 300")
	}
	if err := validateBudgetList("nonSpokenBudgetsWhileListening", p.NonSpokenBudgetsWhileListening); err != nil {
		return err
	}
	if err := validateBudgetList("nonSpokenBudgetsWhileSpeaking", p.NonSpokenBudgetsWhileSpeaking); err != nil {
		return err
	}
	if p.ToolPolicy != "" && p.ToolPolicy != "none" && p.ToolPolicy != "any" && p.ToolPolicy != "allow-list" {
		return fmt.Errorf("invalid toolPolicy %q", p.ToolPolicy)
	}
	if len(p.ToolAllowList) > 256 {
		return errors.New("toolAllowList exceeds 256 entries")
	}
	for _, t := range p.ToolAllowList {
		if strings.TrimSpace(t) == "" || len(t) > 128 || strings.ContainsAny(t, "\x00\r\n") {
			return errors.New("invalid tool name in toolAllowList")
		}
	}
	if len(p.ExtraParams) > 0 {
		plain, err := json.Marshal(p.ExtraParams)
		redacted, _ := json.Marshal(observability.RedactValue(p.ExtraParams))
		if err != nil || !bytes.Equal(plain, redacted) {
			return errors.New("extraParams must not contain secrets or sensitive keys")
		}
	}
	adapter, ok := reg.Get(p.Adapter)
	if !ok {
		return fmt.Errorf("unknown realtime adapter %q", p.Adapter)
	}
	sessCfg := profileToSessionConfig(p, "")
	if p.APIKeySecret != "" {
		// Force TLS check on public hosts whenever a secret reference is attached.
		sessCfg.APIKey = "secret-ref-attached"
	}
	return adapter.Validate(sessCfg)
}

func validateBudgetList(field string, values []int) error {
	if len(values) > 16 {
		return fmt.Errorf("%s cannot contain more than 16 entries", field)
	}
	for _, v := range values {
		if v < 0 || v > 1024 {
			return fmt.Errorf("%s entries must be between 0 and 1024", field)
		}
	}
	return nil
}

func profileToSessionConfig(p config.RealtimeProfile, resolvedKey string) realtime.SessionConfig {
	timeout := time.Duration(p.InitTimeoutSeconds) * time.Second
	return realtime.SessionConfig{
		Adapter:                        p.Adapter,
		Endpoint:                       strings.TrimSpace(p.Endpoint),
		Model:                          strings.TrimSpace(p.Model),
		Voice:                          strings.TrimSpace(p.Voice),
		APIKey:                         resolvedKey,
		DuplexMode:                     p.DuplexMode,
		InputMode:                      p.InputMode,
		UseTTS:                         p.UseTTS,
		GenerateAudio:                  p.GenerateAudio,
		FCDuplex:                       p.FCDuplex,
		SystemPrompt:                   p.SystemPrompt,
		InputSampleRate:                p.InputSampleRate,
		OutputSampleRate:               p.OutputSampleRate,
		ChunkMs:                        p.ChunkMs,
		InitTimeout:                    timeout,
		NonSpokenBudgetsWhileListening: append([]int(nil), p.NonSpokenBudgetsWhileListening...),
		NonSpokenBudgetsWhileSpeaking:  append([]int(nil), p.NonSpokenBudgetsWhileSpeaking...),
		ExtraParams:                    p.ExtraParams,
	}
}

func (a *app) realtimeSettingsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}

	mgr := a.realtimeManager()

	switch r.Method {
	case http.MethodGet:
		var rev uint64
		if a.desktopSettings != nil {
			a.settingsMu.Lock()
			rev = a.desktopSettings.current.Revision
			a.settingsMu.Unlock()
		}
		writeJSON(w, http.StatusOK, realtimeSettingsResponse{
			Revision: rev,
			Config:   a.realtimeConfig(),
			Adapters: mgr.Registry().Descriptors(),
		})
		return

	case http.MethodPut:
		if !a.singleUser || a.desktopSettings == nil {
			http.Error(w, "Desktop settings unavailable", http.StatusForbidden)
			return
		}
		var input struct {
			Revision *uint64               `json:"revision"`
			Config   config.RealtimeConfig `json:"config"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&input); err != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil {
			writeError(w, http.StatusBadRequest, errSetupInvalid)
			return
		}
		if strings.TrimSpace(input.Config.Mode) == "" {
			input.Config.Mode = "cascaded"
		}
		if err := validateRealtimeConfig(input.Config); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		saved := cloneRealtimeConfig(input.Config)

		a.settingsMu.Lock()
		defer a.settingsMu.Unlock()
		err := a.desktopSettings.commitPreferences(*input.Revision, func(doc *settingsDocument) {
			copyCfg := cloneRealtimeConfig(saved)
			doc.Realtime = &copyCfg
		})
		if errors.Is(err, errStaleRevision) {
			writeError(w, http.StatusConflict, errStaleRevision)
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, errors.New("Could not save realtime settings. Check storage and retry."))
			return
		}
		a.realtimeOverride.Store(&saved)
		writeJSON(w, http.StatusOK, realtimeSettingsResponse{
			Revision: a.desktopSettings.current.Revision,
			Config:   a.realtimeConfig(),
			Adapters: mgr.Registry().Descriptors(),
		})
		return

	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (a *app) realtimeAdaptersHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"adapters": a.realtimeManager().Registry().Descriptors(),
	})
}

func (a *app) realtimeTestHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ProfileID string                  `json:"profileId,omitempty"`
		Profile   *config.RealtimeProfile `json:"profile,omitempty"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, errors.New("Invalid realtime test payload"))
		return
	}

	var profile config.RealtimeProfile
	if req.Profile != nil {
		profile = *req.Profile
	} else if req.ProfileID != "" {
		found, ok := findRealtimeProfile(a.realtimeConfig(), req.ProfileID)
		if !ok {
			writeError(w, http.StatusNotFound, errors.New("Realtime profile not found"))
			return
		}
		profile = found
	} else {
		writeError(w, http.StatusBadRequest, errors.New("Provide profile or profileId"))
		return
	}

	mgr := a.realtimeManager()
	if err := validateRealtimeProfile(mgr.Registry(), profile); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	key, err := a.resolveRealtimeSecret(r.Context(), r, profile.APIKeySecret)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	res, _ := mgr.Probe(r.Context(), profileToSessionConfig(profile, key))
	writeJSON(w, http.StatusOK, res)
}

func findRealtimeProfile(cfg config.RealtimeConfig, id string) (config.RealtimeProfile, bool) {
	for _, p := range cfg.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return config.RealtimeProfile{}, false
}

func (a *app) resolveRealtimeSecret(ctx context.Context, r *http.Request, secretName string) (string, error) {
	name := strings.TrimSpace(secretName)
	if name == "" {
		return "", nil
	}
	userID := systemUserID
	if u, err := a.requireUserID(r); err == nil && u != 0 {
		userID = u
	}
	val := a.resolveTTSAPIKey(ctx, userID, name)
	if val == "" {
		return "", fmt.Errorf("API key secret %q was not found in Settings > Secrets", name)
	}
	return val, nil
}
