package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/rs/zerolog/log"

	persist "manifold/internal/persistence"
)

// SessionHandlerDeps contains only the application callbacks needed by the
// session collection endpoint. Policy overlays and temporary-project setup
// remain injectable because they belong to agentd's application lifecycle.
// The profile has one local owner, so reads pass no owner filter.
type SessionHandlerDeps struct {
	Store persist.ChatStore

	OverlaySessions        func(context.Context, *int64, []persist.ChatSession) []persist.ChatSession
	ReservedSessions       func(context.Context, *int64) ([]persist.ChatSession, error)
	OverlaySession         func(context.Context, *int64, persist.ChatSession) persist.ChatSession
	EnsureTemporaryProject func(*http.Request, *int64, int64, persist.ChatSession) (persist.ChatSession, error)
}

// localOwner is the profile's single owner (systemUserID in agentd).
const localOwner int64 = 0

// SessionsHandler returns the collection handler for chat sessions.
func SessionsHandler(deps SessionHandlerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if deps.Store == nil {
			http.Error(w, "chat sessions unavailable", http.StatusServiceUnavailable)
			return
		}

		switch r.Method {
		case http.MethodGet:
			sessions, err := deps.Store.ListSessions(r.Context(), nil)
			if err != nil {
				log.Error().Err(err).Msg("list_chat_sessions")
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			if deps.ReservedSessions != nil {
				reserved, err := deps.ReservedSessions(r.Context(), nil)
				if err != nil {
					log.Error().Err(err).Msg("list_reserved_chat_sessions")
					http.Error(w, "internal server error", http.StatusInternalServerError)
					return
				}
				sessions = append(reserved, sessions...)
			}
			if deps.OverlaySessions != nil {
				sessions = deps.OverlaySessions(r.Context(), nil, sessions)
			}
			writeSessionsJSON(w, http.StatusOK, sessions)

		case http.MethodPost:
			defer r.Body.Close()
			var body struct {
				Name string `json:"name"`
			}
			// A bodyless create is valid, but a second value is never part of it.
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
			err := dec.Decode(&body)
			if (err != nil && !errors.Is(err, io.EOF)) || (err == nil && dec.Decode(new(any)) != io.EOF) {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			sess, err := deps.Store.CreateSession(r.Context(), nil, body.Name)
			if err != nil {
				if errors.Is(err, persist.ErrForbidden) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
				log.Error().Err(err).Msg("create_chat_session")
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			if deps.EnsureTemporaryProject != nil {
				sess, err = deps.EnsureTemporaryProject(r, nil, localOwner, sess)
				if err != nil {
					log.Error().Err(err).Str("session", sess.ID).Msg("ensure_temporary_chat_project")
					http.Error(w, "internal server error", http.StatusInternalServerError)
					return
				}
			}
			if deps.OverlaySession != nil {
				sess = deps.OverlaySession(r.Context(), nil, sess)
			}
			writeSessionsJSON(w, http.StatusCreated, sess)

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func writeSessionsJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Error().Err(err).Msg("encode_chat_sessions")
	}
}
