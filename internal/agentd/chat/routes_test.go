package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/auth"
	"manifold/internal/persistence"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"

	"github.com/stretchr/testify/require"
)

func TestDetailRoutesOnlyKnownResources(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ suffix, want string }{
		{"s", "session"},
		{"s/", "session"},
		{"s/activities", "activities"},
		{"s/runs", "runs"},
		{"s/messages", "messages"},
		{"s/messages/m", "messages/m"},
		{"s/llm-requests/m", "requests/m"},
		{"s/title", "title"},
		{"s/compact", "compact"},
		{"", ""},
		{"s/unknown", ""},
		{"s//messages", ""},
		{"s/compact/extra", ""},
		{"s/messages/m/extra", ""},
		{"s%2Fmessages", ""},
		{"s/messages/..", ""},
		{"s//", ""},
	} {
		t.Run(tc.suffix, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest("DELETE", "/api/chat/sessions/"+tc.suffix, nil)
			var called string
			record := func(tag string) func(http.ResponseWriter, *http.Request, *int64, string) {
				return func(_ http.ResponseWriter, _ *http.Request, owner *int64, session string) {
					require.Nil(t, owner)
					require.Equal(t, "s", session)
					called = tag
				}
			}
			item := func(tag string) func(http.ResponseWriter, *http.Request, *int64, string, string) {
				return func(w http.ResponseWriter, r *http.Request, owner *int64, session, id string) {
					if id != "" {
						tag += "/" + id
					}
					record(tag)(w, r, owner, session)
				}
			}
			handler := DetailHandler(DetailHandlerDeps{
				Access: func(http.ResponseWriter, *http.Request) (*int64, *auth.User, bool) { return nil, nil, true },
				Session: func(w http.ResponseWriter, r *http.Request, _ *auth.User, owner *int64, id string) {
					record("session")(w, r, owner, id)
				},
				Activities: record("activities"), Messages: item("messages"), LLMRequests: item("requests"), Title: record("title"), Compact: record("compact"), Runs: record("runs"),
			})
			handler(w, req)
			require.Equal(t, tc.want, called)
			if tc.want == "" {
				require.Equal(t, 404, w.Code)
			}
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		})
	}
}

func TestLocalSessionLifecycle(t *testing.T) {
	t.Parallel()
	db, err := sqlite.Open(t.Context(), sqlite.Config{Path: filepath.Join(t.TempDir(), "chat.sqlite")})
	require.NoError(t, err)
	defer db.Close()
	store := databases.NewSQLiteChatStore(db)
	handler := SessionsHandler(SessionHandlerDeps{Store: store,
		ReservedSessions: func(context.Context, *int64) ([]persistence.ChatSession, error) {
			return []persistence.ChatSession{{ID: "reserved"}}, nil
		},
		EnsureTemporaryProject: func(r *http.Request, owner *int64, user int64, s persistence.ChatSession) (persistence.ChatSession, error) {
			require.Nil(t, owner)
			require.Zero(t, user)
			return store.SetSessionProject(r.Context(), owner, s.ID, "temporary")
		},
		OverlaySession: func(_ context.Context, _ *int64, s persistence.ChatSession) persistence.ChatSession {
			s.Name = "display"
			return s
		},
	})
	run := func(method, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequestWithContext(t.Context(), method, "/api/chat/sessions", strings.NewReader(body)))
		require.Equal(t, code, w.Code, w.Body.String())
		return w
	}
	run("DELETE", "", 405)
	run("POST", "{", 400)
	run("POST", strings.Repeat(" ", 64<<10)+"{}", 400)
	run("POST", `{"name":"trailing"}{}`, 400)
	var created persistence.ChatSession
	require.NoError(t, json.Unmarshal(run("POST", `{"name":"original"}`, 201).Body.Bytes(), &created))
	require.Equal(t, "display", created.Name)
	require.Equal(t, "temporary", created.ProjectID)
	var rows []persistence.ChatSession
	require.NoError(t, json.Unmarshal(run("GET", "", 200).Body.Bytes(), &rows))
	require.Len(t, rows, 2)
	require.Equal(t, "reserved", rows[0].ID)
	require.Equal(t, created.ID, rows[1].ID)
	require.Equal(t, "original", rows[1].Name)
}
