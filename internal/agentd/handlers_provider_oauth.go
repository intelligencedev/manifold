package agentd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"manifold/internal/providerauth"
)

type providerOAuthRequest struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

func (a *app) providerOAuthStartHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, fmt.Errorf("method not allowed"))
			return
		}
		if a.providerAuth == nil || a.primaryCredentialStore == nil {
			writeError(w, http.StatusServiceUnavailable, fmt.Errorf("account sign-in requires the Manifold desktop app"))
			return
		}
		var request providerOAuthRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid provider OAuth request: %w", err))
			return
		}
		// The browser callback outlives this request and ends on app shutdown.
		if r.Context().Err() != nil {
			return
		}
		if a.runtimeCtx == nil || a.runtimeCtx.Err() != nil {
			writeError(w, http.StatusServiceUnavailable, fmt.Errorf("account sign-in unavailable"))
			return
		}
		flow, err := a.providerAuth.StartLogin(a.runtimeCtx, request.Provider)
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, providerauth.ErrCallbackPortBusy) {
				status = http.StatusConflict
			} else if !providerauth.IsOAuthProvider(request.Provider) {
				status = http.StatusBadRequest
			}
			writeError(w, status, err)
			return
		}
		writeJSON(w, http.StatusOK, flow)
	}
}

func (a *app) providerOAuthStatusHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, fmt.Errorf("method not allowed"))
			return
		}
		if a.providerAuth == nil {
			writeError(w, http.StatusServiceUnavailable, fmt.Errorf("account sign-in requires the Manifold desktop app"))
			return
		}
		state, err := a.providerAuth.LoginStatus(r.URL.Query().Get("id"))
		if err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, state)
	}
}

func (a *app) providerOAuthCancelHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, fmt.Errorf("method not allowed"))
			return
		}
		var request providerOAuthRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid provider OAuth request: %w", err))
			return
		}
		if a.providerAuth == nil {
			writeError(w, http.StatusServiceUnavailable, fmt.Errorf("account sign-in requires the Manifold desktop app"))
			return
		}
		if err := a.providerAuth.CancelLogin(request.ID); err != nil {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (a *app) providerOAuthAccountsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, fmt.Errorf("method not allowed"))
			return
		}
		if a.providerAuth == nil {
			writeJSON(w, http.StatusOK, map[string]any{"accounts": []providerauth.Status{}})
			return
		}
		accounts := make([]providerauth.Status, 0, 2)
		for _, provider := range []string{"openai-account", "anthropic-account"} {
			status, err := a.providerAuth.Status(provider)
			if err == nil {
				accounts = append(accounts, status)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
	}
}

func (a *app) providerOAuthSignoutHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, fmt.Errorf("method not allowed"))
			return
		}
		var request providerOAuthRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid provider OAuth request: %w", err))
			return
		}
		provider := strings.ToLower(strings.TrimSpace(request.Provider))
		if !providerauth.IsOAuthProvider(provider) {
			writeError(w, http.StatusBadRequest, fmt.Errorf("provider %q does not support account sign-in", provider))
			return
		}
		if a.primaryCredentialStore == nil {
			writeError(w, http.StatusServiceUnavailable, fmt.Errorf("account sign-in requires the Manifold desktop app"))
			return
		}
		if err := a.primaryCredentialStore.DeleteCredential(provider); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if a.providerAuth != nil {
			a.providerAuth.Invalidate(provider)
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
