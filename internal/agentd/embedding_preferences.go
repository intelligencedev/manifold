package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"manifold/internal/config"
	"manifold/internal/desktopauth"
	"manifold/internal/embedding"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type embeddingPreferences struct {
	Enabled  bool   `json:"enabled"`
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Path     string `json:"path"`
	Header   string `json:"header"`
	KeyName  string `json:"keyName"`
}

func (p embeddingPreferences) valid() bool {
	if p.Endpoint == "" || len(p.Endpoint) > 2048 || len(p.Path) > 1024 || len(p.Model) > 256 || len(p.KeyName) > 256 || p.Model == "" || strings.TrimSpace(p.Model) != p.Model || strings.ContainsAny(p.Model+p.KeyName, "\x00\r\n") {
		return false
	}
	if validateSetupEndpoint(config.ProviderDefault{}, p.Endpoint, "") != nil {
		return false
	}
	u, err := url.Parse(p.Path)
	if err != nil || !strings.HasPrefix(p.Path, "/") || strings.HasPrefix(p.Path, "//") || u.Host != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(u.Path, "\\\x00\r\n") {
		return false
	}
	switch strings.ToLower(p.Header) {
	case "authorization", "api-key", "x-api-key", "x-goog-api-key":
		return true
	}
	return false
}
func (p embeddingPreferences) config() config.EmbeddingConfig {
	return config.EmbeddingConfig{Enabled: p.Enabled, BaseURL: p.Endpoint, Model: p.Model, Path: p.Path, APIHeader: p.Header, APIKeySecret: p.KeyName, Timeout: 30}
}

type embeddingStatus struct {
	Revision   uint64               `json:"revision"`
	Active     embeddingPreferences `json:"active"`
	Next       embeddingPreferences `json:"next"`
	Dimensions int                  `json:"dimensions"`
}

func (a *app) embeddingState() embeddingStatus {
	cfg := a.cfg.Embedding
	active := embeddingPreferences{Enabled: cfg.Enabled, Endpoint: cfg.BaseURL, Model: cfg.Model, Path: cfg.Path, Header: cfg.APIHeader, KeyName: cfg.APIKeySecret}
	doc := a.desktopSettings.current
	next := doc.Embedding
	if next.Endpoint == "" {
		next = active
	}
	return embeddingStatus{Revision: doc.Revision, Active: active, Next: next, Dimensions: a.cfg.Databases.Vector.Dimensions}
}

// Explicitly enabling embeddings tests one fixed input. No named credential,
// provider response or arbitrary text goes back through the bridge.
func (a *app) embeddingSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !desktopauth.Verified(r) || !a.singleUser || r.Header.Get("Sec-Fetch-Site") == "cross-site" || a.desktopSettings == nil {
		http.Error(w, "Desktop access required", 403)
		return
	}
	a.settingsMu.Lock()
	current := a.embeddingState()
	a.settingsMu.Unlock()
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, current)
		return
	case http.MethodPut:
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(405)
		return
	}
	var input struct {
		Revision *uint64              `json:"revision"`
		Next     embeddingPreferences `json:"next"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil || !input.Next.valid() {
		writeError(w, 400, errors.New("Check the endpoint, model, path and credential header."))
		return
	}
	if *input.Revision != current.Revision {
		writeError(w, 409, errStaleRevision)
		return
	}
	if input.Next.Enabled {
		n, err := a.probeEmbedding(r.Context(), input.Next)
		if err != nil {
			writeError(w, 422, err)
			return
		}
		if current.Dimensions > 0 && n != current.Dimensions {
			writeError(w, 422, errors.New("Vector size does not match this database."))
			return
		}
		current.Dimensions = n
	}
	// Do not hold the settings lock during network or key store I/O.
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	err := a.desktopSettings.commitPreferences(*input.Revision, func(doc *settingsDocument) { doc.Embedding = input.Next })
	if errors.Is(err, errStaleRevision) {
		writeError(w, 409, err)
		return
	}
	if err != nil {
		writeError(w, 500, errors.New("Could not save embedding settings."))
		return
	}
	result := a.embeddingState()
	result.Dimensions = current.Dimensions
	writeJSON(w, 200, result)
}

func (a *app) probeEmbedding(ctx context.Context, p embeddingPreferences) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cfg := config.Config{Embedding: p.config()}
	resolveEmbeddingAPIKey(ctx, a.namedSecretsStore, &cfg)
	if p.KeyName != "" && cfg.Embedding.APIKey == "" {
		return 0, errors.New("Select an available named secret.")
	}
	result, err := embedding.EmbedText(ctx, cfg.Embedding, []string{"Manifold connection check"})
	if err != nil {
		return 0, errors.New("Embedding test failed. Check the model, endpoint and credential.")
	}
	return len(result[0]), nil
}
