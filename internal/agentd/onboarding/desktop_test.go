package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestDesktopStatusUsesOnlyCommittedSnapshot(t *testing.T) {
	t.Parallel()
	committed := &config.Config{ConfigPath: "private-config", LLMClient: config.LLMClientConfig{Provider: " local ", OpenAI: config.OpenAIConfig{APIKey: "private-secret", Model: "small"}}}
	committed.Memory.Enabled = true
	for _, tc := range []struct {
		state                                string
		ready, verified, degraded, verifying bool
	}{
		{"needs_setup", false, false, false, false}, {"verifying", false, false, false, true}, {"repair_required", false, true, false, false}, {"degraded", true, true, true, false}, {"ready", true, true, false, false},
	} {
		t.Run(tc.state, func(t *testing.T) {
			h := StatusHandler(Deps{
				Config: &config.Config{}, Desktop: true, ListenAddr: "private-listen", PublicURL: "private-base",
				Snapshot: func() Snapshot {
					return Snapshot{Config: committed, Ready: tc.ready, Verified: tc.verified, Degraded: tc.degraded, Revision: 17}
				},
				Verifying:    func() bool { return tc.verifying },
				ResolveModel: func(c config.LLMClientConfig) string { return c.OpenAI.Model },
			})
			w := httptest.NewRecorder()
			h(w, httptest.NewRequest("GET", "/", nil))
			require.Equal(t, 200, w.Code)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			require.NotContains(t, w.Body.String(), "private-")
			var status StatusResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
			require.Equal(t, tc.state, status.State)
			if !tc.verifying {
				require.EqualValues(t, 17, status.Revision)
				require.Equal(t, "small", status.Model)
				require.Equal(t, "local", status.Provider)
				require.Equal(t, tc.ready, status.HasCredentials)
				require.False(t, status.EmbeddingRequired)
				require.True(t, status.MemoryEnabled)
			}
		})
	}
}

func TestSetupRejectsUnusablePayloadBeforeApplying(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"{", "null", `{}{}`, `{"unknown":true}`, `{"model":"ok"}` + strings.Repeat(" ", 65536), `{"model":"small"} garbage`, `{"provider":"local","apiKey":0}`} {
		called := false
		h := CompleteHandler(Deps{Desktop: true, Config: &config.Config{}, ApplyComplete: func(context.Context, CompleteRequest) error { called = true; return nil }})
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		require.False(t, called, "payload length %d", len(body))
		require.Equal(t, 400, w.Code)
	}
}

type consentError struct{}

func (consentError) Error() string           { return "confirm test request" }
func (consentError) InferenceRequired() bool { return true }

func TestSetupBoundaries(t *testing.T) {
	t.Parallel()
	configOnly := Deps{Config: &config.Config{}}
	authenticated := Deps{Config: &config.Config{}, AuthEnabled: true, ApplyComplete: func(context.Context, CompleteRequest) error { return nil }}
	unauth := authenticated
	unauth.RequireUserID = func(*http.Request) (int64, error) { return 0, errors.New("missing session") }
	for _, tc := range []struct {
		handler http.HandlerFunc
		method  string
		status  int
		allow   string
	}{
		{StatusHandler(Deps{}), "POST", 405, "GET"}, {CompleteHandler(Deps{}), "GET", 405, "POST"},
		{StatusHandler(Deps{}), "GET", 500, ""}, {CompleteHandler(configOnly), "POST", 500, ""},
		{CompleteHandler(authenticated), "POST", 401, ""}, {CompleteHandler(unauth), "POST", 401, ""},
	} {
		w := httptest.NewRecorder()
		tc.handler(w, httptest.NewRequest(tc.method, "/", strings.NewReader("{}")))
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, tc.allow, w.Header().Get("Allow"))
	}
	authenticated.RequireUserID = func(*http.Request) (int64, error) { return 13, nil }
	for _, tc := range []struct {
		apply, seed error
		status      int
		confirm     bool
	}{
		{consentError{}, nil, 400, true}, {errors.New("invalid model"), nil, 400, false}, {nil, errors.New("unavailable"), 500, false}, {nil, nil, 200, false},
	} {
		seeded := false
		authenticated.ApplyComplete = func(context.Context, CompleteRequest) error { return tc.apply }
		authenticated.SeedPrompt = func(_ context.Context, id int64) error {
			require.EqualValues(t, 13, id)
			seeded = true
			return tc.seed
		}
		w := httptest.NewRecorder()
		CompleteHandler(authenticated)(w, httptest.NewRequest("POST", "/", strings.NewReader("{}")))
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, tc.apply == nil, seeded)
		require.Equal(t, tc.confirm, strings.Contains(w.Body.String(), "inferenceRequired"))
	}
}
