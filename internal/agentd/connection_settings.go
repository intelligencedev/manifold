package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"manifold/internal/config"
	"manifold/internal/desktopauth"
)

const maxConnections = 64

// savedConnection is a place that runs models: its address and the name of its
// key. Jobs copy both, so a connection holds no state of its own and removing
// one never breaks a job.
type savedConnection struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Address  string `json:"address"`
	Key      string `json:"key"`
}

type connectionStatus struct {
	Revision    uint64            `json:"revision"`
	Connections []savedConnection `json:"connections"`
}

func shortPlain(s string, most int) bool {
	return len(s) <= most && s == strings.TrimSpace(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (c savedConnection) valid() bool {
	provider, known := config.ProviderDefaults(c.Provider)
	if !known || provider.Auth == "oauth" || c.ID == "" || c.Name == "" ||
		!shortPlain(c.ID, 64) || !shortPlain(c.Name, 128) || !shortPlain(c.Address, 2048) || !shortPlain(c.Key, 256) {
		return false
	}
	u, err := url.Parse(c.Address)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func validConnections(list []savedConnection) bool {
	if len(list) > maxConnections {
		return false
	}
	seen := make(map[string]bool, len(list))
	for _, c := range list {
		if !c.valid() || seen[c.ID] {
			return false
		}
		seen[c.ID] = true
	}
	return true
}

func (a *app) connectionSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d := a.desktopSettings
	if !a.singleUser || d == nil || !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}
	var input struct {
		Revision    *uint64           `json:"revision"`
		Connections []savedConnection `json:"connections"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil || input.Connections == nil || !validConnections(input.Connections) {
			writeError(w, http.StatusBadRequest, errSetupInvalid)
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if input.Revision != nil && !a.commitDesktopEdit(w, *input.Revision, func(doc *settingsDocument) { doc.Connections = input.Connections }) {
		return
	}
	list := d.current.Connections
	if list == nil {
		list = []savedConnection{}
	}
	writeJSON(w, http.StatusOK, connectionStatus{Revision: d.current.Revision, Connections: list})
}

// useStoredKey lets setup verify a model with a key that is already stored,
// without the key passing through the window. The caller holds settingsMu.
func (a *app) useStoredKey(ctx context.Context, req *setupCompleteRequest) error {
	if req.KeepKey {
		return a.keepActiveKey(req)
	}
	if req.KeyName == "" {
		return nil
	}
	if !a.singleUser || req.APIKey != "" || req.UseLegacyKey || req.OAuth {
		return errors.New("Choose one key for this connection.")
	}
	key, ok := a.namedSecretValue(ctx, systemUserID, req.KeyName)
	if !ok {
		return errors.New("The key of this connection is missing. Enter it again.")
	}
	req.APIKey, req.KeyName = key, ""
	return nil
}

// keepActiveKey changes the model of the active connection. A key never
// follows to another provider or address.
func (a *app) keepActiveKey(req *setupCompleteRequest) error {
	active := a.cfg.LLMClient
	provider, _ := config.ProviderDefaults(req.Provider)
	address := firstNonEmptyTrimmed(req.BaseURL, provider.BaseURL)
	if !a.singleUser || req.APIKey != "" || req.KeyName != "" || req.UseLegacyKey || req.OAuth || active.Disconnected ||
		address == "" || config.NormalizeProvider(active.Provider) != provider.Value || active.ActiveBaseURL() != address {
		return errors.New("Enter the key for this connection.")
	}
	req.APIKey, req.KeepKey = active.ActiveAPIKey(), false
	return nil
}
