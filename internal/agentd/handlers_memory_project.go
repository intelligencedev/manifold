package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"

	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
)

type projectInspectorStore interface {
	InspectProjectMemory(context.Context, *int64, string) (databases.ProjectInspection, error)
	ChangeProjectMemory(context.Context, *int64, string, string, string, string, string) error
}

func (a *app) handleInspectorProject(w http.ResponseWriter, r *http.Request) {
	s, ok := a.chatStore.(projectInspectorStore)
	if !ok {
		http.Error(w, "Project memory requires SQLite", http.StatusNotImplemented)
		return
	}
	var owner *int64
	if a.cfg.Auth.Enabled {
		id, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", 401)
			return
		}
		owner = &id
	}
	session := r.URL.Query().Get("session_id")
	var err error
	switch r.Method {
	case http.MethodGet:
		var view databases.ProjectInspection
		view, err = s.InspectProjectMemory(r.Context(), owner, session)
		if err == nil {
			writeJSON(w, 200, view)
			return
		}
	case http.MethodPost:
		media, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if parseErr != nil || media != "application/json" {
			http.Error(w, "Expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var req struct{ Project, Version, Action, Value string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		err = s.ChangeProjectMemory(r.Context(), owner, session, req.Project, req.Version, req.Action, req.Value)
		if err == nil {
			w.WriteHeader(204)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", 405)
		return
	}
	switch {
	case errors.Is(err, persistence.ErrNotFound):
		http.Error(w, "Session or version unavailable", 404)
	case errors.Is(err, databases.ErrInspectorInput):
		http.Error(w, err.Error(), 400)
	case errors.Is(err, databases.ErrVersionChanged):
		http.Error(w, err.Error(), 409)
	default:
		http.Error(w, "Could not access project memory", 500)
	}
}
