package agentd

import (
	"encoding/json"
	"net/http"
	"strings"

	persist "manifold/internal/persistence"
)

type namedSecretWriteRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Value       string `json:"value"`
}

func (a *app) secretsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		userID, err := a.requireUserID(r)
		if err != nil {
			if a.cfg != nil && a.cfg.Auth.Enabled {
				w.Header().Set("WWW-Authenticate", `Bearer realm="sio"`)
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if a.namedSecretsStore == nil {
			http.Error(w, "named secrets unavailable", http.StatusServiceUnavailable)
			return
		}
		switch r.Method {
		case http.MethodGet:
			list, err := a.namedSecretsStore.List(r.Context(), userID)
			if err != nil {
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			if list == nil {
				list = []persist.NamedSecret{}
			}
			writeJSON(w, http.StatusOK, list)
		case http.MethodPost:
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			defer r.Body.Close()
			var req namedSecretWriteRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			saved, err := a.namedSecretsStore.Upsert(r.Context(), userID, persist.NamedSecret{
				Name:        req.Name,
				Description: req.Description,
			}, req.Value)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			a.invalidateSpecialistsCache(r.Context(), userID)
			writeJSON(w, http.StatusCreated, saved)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func (a *app) secretDetailHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		userID, err := a.requireUserID(r)
		if err != nil {
			if a.cfg != nil && a.cfg.Auth.Enabled {
				w.Header().Set("WWW-Authenticate", `Bearer realm="sio"`)
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if a.namedSecretsStore == nil {
			http.Error(w, "named secrets unavailable", http.StatusServiceUnavailable)
			return
		}
		name := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/secrets/"))
		if name == "" || strings.Contains(name, "/") {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			item, ok, err := a.namedSecretsStore.Get(r.Context(), userID, name)
			if err != nil {
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			if !ok {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, http.StatusOK, item)
		case http.MethodPut:
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			defer r.Body.Close()
			var req namedSecretWriteRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			req.Name = name
			saved, err := a.namedSecretsStore.Upsert(r.Context(), userID, persist.NamedSecret{
				Name:        req.Name,
				Description: req.Description,
			}, req.Value)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			a.invalidateSpecialistsCache(r.Context(), userID)
			writeJSON(w, http.StatusOK, saved)
		case http.MethodDelete:
			if err := a.namedSecretsStore.Delete(r.Context(), userID, name); err != nil {
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			a.invalidateSpecialistsCache(r.Context(), userID)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}
