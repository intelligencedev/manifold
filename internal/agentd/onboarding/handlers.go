package onboarding

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"manifold/internal/config"
)

// StatusResponse is the public setup status payload returned by the onboarding
// endpoints.
type StatusResponse struct {
	LegacyKey         bool   `json:"legacyKey,omitempty"`
	Revision          uint64 `json:"revision"`
	State             string `json:"state"`
	Verified          bool   `json:"verified"`
	Endpoint          string `json:"endpoint,omitempty"`
	Ready             bool   `json:"ready"`
	NeedsSetup        bool   `json:"needsSetup"`
	Provider          string `json:"provider"`
	Model             string `json:"model"`
	HasCredentials    bool   `json:"hasCredentials"`
	MemoryEnabled     bool   `json:"memoryEnabled"`
	EmbeddingRequired bool   `json:"embeddingRequired"`
	ConfigPath        string `json:"configPath,omitempty"`
	BaseURL           string `json:"baseUrl,omitempty"`
	ListenAddr        string `json:"listenAddr,omitempty"`
}

// CompleteRequest contains the provider and optional memory settings submitted
// by the setup form.
type CompleteRequest struct {
	UseLegacyKey     bool   `json:"useLegacyKey,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	AllowInference   bool   `json:"allowInference,omitempty"`
	Provider         string `json:"provider"`
	APIKey           string `json:"apiKey"`
	Model            string `json:"model"`
	BaseURL          string `json:"baseUrl"`
	MemoryEnabled    *bool  `json:"memoryEnabled,omitempty"`
	EmbedAPIKey      string `json:"embedApiKey,omitempty"`
	EmbedBaseURL     string `json:"embedBaseUrl,omitempty"`
	EmbedModel       string `json:"embedModel,omitempty"`
	OAuth            bool   `json:"oauth,omitempty"`
}

// Snapshot is the committed configuration and its last observed availability.
type Snapshot struct {
	Config                               *config.Config
	Ready, Verified, Degraded, LegacyKey bool
	Revision                             uint64
}

// Deps contains the narrow composition-root callbacks needed by the setup
// handlers. Config mutation and prompt seeding remain outside this package.
type Deps struct {
	Desktop       bool
	Config        *config.Config
	AuthEnabled   bool
	ListenAddr    string
	PublicURL     string
	ConfigPath    func() string
	ResolveModel  func(config.LLMClientConfig) string
	RequireUserID func(*http.Request) (int64, error)
	ApplyComplete func(context.Context, CompleteRequest) error
	SeedPrompt    func(context.Context, int64) error
	Verifying     func() bool
	Snapshot      func() Snapshot
}

// StatusHandler returns the GET-only setup status handler.
func StatusHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if deps.Config == nil {
			writeError(w, http.StatusInternalServerError, fmt.Errorf("config unavailable"))
			return
		}
		writeJSON(w, http.StatusOK, setupStatus(deps))
	}
}

// CompleteHandler returns the POST-only setup completion handler.
func CompleteHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if deps.Config == nil || deps.ApplyComplete == nil {
			writeError(w, http.StatusInternalServerError, fmt.Errorf("setup unavailable"))
			return
		}

		userID := int64(0)
		if deps.AuthEnabled {
			if deps.RequireUserID == nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var err error
			userID, err = deps.RequireUserID(r)
			if err != nil {
				w.Header().Set("WWW-Authenticate", `Bearer realm="sio"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}

		// Read the entire bounded request before a connection check or a
		// credential write. A valid first value may still have a trailing body.
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		if deps.Desktop {
			decoder.DisallowUnknownFields()
		}
		var req *CompleteRequest
		if decoder.Decode(&req) != nil || req == nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid setup payload"))
			return
		}
		if err := deps.ApplyComplete(r.Context(), *req); err != nil {
			if e, ok := err.(interface{ InferenceRequired() bool }); ok && e.InferenceRequired() {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "inferenceRequired": true})
				return
			}
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if deps.SeedPrompt != nil {
			if err := deps.SeedPrompt(r.Context(), userID); err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
		}
		writeJSON(w, http.StatusOK, setupStatus(deps))
	}
}

func setupStatus(deps Deps) StatusResponse {
	if deps.Verifying != nil && deps.Verifying() {
		return StatusResponse{State: "verifying"}
	}
	var ready, verified, degraded, legacyKey bool
	var revision uint64
	if deps.Snapshot != nil {
		s := deps.Snapshot()
		legacyKey = deps.Desktop && s.LegacyKey
		deps.Config, ready, revision, verified, degraded = s.Config, s.Ready, s.Revision, s.Verified, s.Degraded
	} else {
		ready = config.HasPrimaryLLMCredentials(deps.Config)
	}
	model := ""
	if deps.ResolveModel != nil {
		model = deps.ResolveModel(deps.Config.LLMClient)
	}
	configPath := deps.Config.ConfigPath
	if deps.Desktop {
		configPath, deps.PublicURL, deps.ListenAddr = "", "", ""
	} else if deps.ConfigPath != nil {
		configPath = deps.ConfigPath()
	}
	state := "needs_setup"
	if ready {
		state = "ready"
		if degraded {
			state = "degraded"
		}
	} else if verified {
		state = "repair_required"
	}
	endpoint := ""
	if verified || legacyKey {
		endpoint = deps.Config.LLMClient.ActiveBaseURL()
	}
	return StatusResponse{
		LegacyKey: legacyKey, State: state, Revision: revision, Verified: verified, Endpoint: endpoint,
		Ready:             ready,
		NeedsSetup:        !ready,
		Provider:          strings.ToLower(strings.TrimSpace(deps.Config.LLMClient.Provider)),
		Model:             model,
		HasCredentials:    ready,
		MemoryEnabled:     deps.Config.Memory.Enabled,
		EmbeddingRequired: !deps.Desktop && deps.Config.Memory.Enabled,
		ConfigPath:        configPath,
		BaseURL:           deps.PublicURL,
		ListenAddr:        deps.ListenAddr,
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
