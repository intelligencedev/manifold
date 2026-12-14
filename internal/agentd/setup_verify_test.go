package agentd

import (
	"context"
	"encoding/json"
	"fmt"
	"manifold/internal/desktopauth"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/agent"
	"manifold/internal/llm"
	"manifold/internal/signals"
	"manifold/internal/signals/signalstest"
)

func TestDesktopVerifyProviderBeforeCommit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status       int
		data, reason string
	}{
		{401, "fixture-private", "key"},
		{403, "fixture-private", "permission"},
		{429, "fixture-private", "limit"},
		{500, "fixture-private", "unavailable"},
		{404, "fixture-private", "test request"},
		{200, "<html>fixture-private", "response"},
		{200, `{"data":[{"id":"another"}]}`, "model"},
		{200, `{"data":[{"id":"fixture"}]}`, ""},
	} {
		t.Run(fmt.Sprint(tc.status, tc.reason), func(t *testing.T) {
			a, path, mux := newSetupApp(t)
			a.singleUser = true
			d, keys := profileFixture(t)
			a.desktopSettings = d
			a.primaryCredentialStore = keys
			a.engine = &agent.Engine{Model: "active"}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer synthetic-key" {
					t.Error("unexpected probe request")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.data)
			}))
			defer server.Close()
			a.httpClient = server.Client()
			rec := signalstest.New(t, nil)
			a.recorder = rec
			before := *a.cfg
			rr := postSetup(t, mux, fmt.Sprintf(`{"provider":"local","baseUrl":%q,"model":"fixture","apiKey":"synthetic-key"}`, server.URL+"/v1"))
			require.Equal(t, int32(1), requests.Load())
			require.NotContains(t, rr.Body.String(), "synthetic-key")
			require.NotContains(t, rr.Body.String(), "fixture-private")
			entries := rec.Entries()
			require.NotEmpty(t, entries)
			require.Equal(t, signals.StepConnection, entries[0].Event.(signals.SetupStepEnded).Step)
			for _, entry := range entries {
				require.Equal(t, entries[0].Correlation.TraceID, entry.Correlation.TraceID)
			}
			if tc.reason != "" {
				require.GreaterOrEqual(t, rr.Code, 400)
				require.Contains(t, strings.ToLower(rr.Body.String()), tc.reason)
				require.Equal(t, before, *a.cfg)
				require.Equal(t, "active", a.engine.Model)
				require.NoFileExists(t, path)
				require.NotEqual(t, signals.OutcomeSuccess, entries[len(entries)-1].Event.(signals.SetupStepEnded).Outcome)
				return
			}
			require.Equal(t, 200, rr.Code)
			require.Equal(t, "fixture", a.cloneEngine().Model)
			require.Len(t, entries, 4)
			for i, step := range []signals.SetupStep{signals.StepConnection, signals.StepModelValidation, signals.StepCommit, signals.StepActivation} {
				require.Equal(t, step, entries[i].Event.(signals.SetupStepEnded).Step)
			}
		})
	}
}

func TestDesktopRejectInvalidProviderDraft(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"provider":"local","model":"x"}`, `{"provider":"local","baseUrl":"http://localhost:8080/v1"}`,
		`{"provider":"openrouter","model":"x"}`, `{"provider":"local","model":"x","baseUrl":"file:///tmp"}`,
		`{"provider":"local","model":"x","baseUrl":"http://private:credential@localhost:8080/v1"}`,
		`{"provider":"local","model":"x","baseUrl":"https://example.invalid/?key=private"}`,
		`{"provider":"local","model":"x","baseUrl":"http://example.invalid/v1","apiKey":"private"}`,
	} {
		a, path, mux := newSetupApp(t)
		a.singleUser = true
		d, keys := profileFixture(t)
		a.desktopSettings = d
		a.primaryCredentialStore = keys
		a.httpClient = &http.Client{Transport: rejectSetupRequest{t}}
		rr := postSetup(t, mux, body)
		require.GreaterOrEqual(t, rr.Code, 400)
		require.NotContains(t, rr.Body.String(), "private")
		require.NoFileExists(t, path)
	}
}

type rejectSetupRequest struct{ t *testing.T }

func (tr rejectSetupRequest) RoundTrip(*http.Request) (*http.Response, error) {
	tr.t.Error("invalid draft contacted a provider")
	return nil, context.Canceled
}

func TestDesktopProbeCancelled(t *testing.T) {
	t.Parallel()
	a, path, mux := newSetupApp(t)
	a.singleUser = true
	d, keys := profileFixture(t)
	a.desktopSettings = d
	a.primaryCredentialStore = keys
	started := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer s.Close()
	a.httpClient = s.Client()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rr := httptest.NewRecorder()
	payload, _ := json.Marshal(map[string]string{"provider": "local", "model": "fixture", "baseUrl": s.URL})
	done := make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(rr, httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/setup/complete", strings.NewReader(string(payload))))
	}()
	select {
	case <-started:
		cancel()
	case <-done:
		t.Fatal("no verification")
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not start")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not return")
	}
	require.GreaterOrEqual(t, rr.Code, 400)
	_, err := os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestDesktopProbeRedirectAndInferenceConsent(t *testing.T) {
	t.Parallel()
	var sent, followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed.Add(1) }))
	defer target.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect/models":
			http.Redirect(w, r, target.URL, 307)
		case "/v1/models":
			w.WriteHeader(405)
		case "/v1/chat/completions":
			sent.Add(1)
			var payload struct {
				Messages []struct{ Content string }
				Model    string
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "fixture" || len(payload.Messages) != 1 || payload.Messages[0].Content != "Reply only with OK." {
				t.Error("unexpected inference request")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"probe","object":"chat.completion","model":"fixture","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"OK"}}]}`)
		default:
			t.Errorf("unexpected probe path %s", r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	defer s.Close()
	a, path, mux := newSetupApp(t)
	a.singleUser = true
	d, keys := profileFixture(t)
	a.desktopSettings = d
	a.primaryCredentialStore = keys
	a.httpClient = s.Client()
	post := func(base string, consent bool) *httptest.ResponseRecorder {
		return postSetup(t, mux, fmt.Sprintf(`{"provider":"local","model":"fixture","baseUrl":%q,"allowInference":%t}`, s.URL+base, consent))
	}
	require.GreaterOrEqual(t, post("/redirect", true).Code, 400)
	require.Zero(t, followed.Load())
	require.GreaterOrEqual(t, post("/v1", false).Code, 400)
	require.Zero(t, sent.Load())
	require.NoFileExists(t, path)
	rr := post("/v1", true)
	require.Equal(t, 200, rr.Code, rr.Body.String())
	require.Equal(t, int32(1), sent.Load())
}

func TestDesktopProbeModelDiscovery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ provider, path, header, key, reply string }{
		{"openai", "/v1/models", "Authorization", "Bearer fixture", `{"data":[{"id":"z"},{"id":"a"},{"id":"a"}]}`},
		{"google", "/v1beta/models", "x-goog-api-key", "fixture", `{"models":[{"name":"models/z"},{"name":"models/a"}]}`},
		{"anthropic", "/v1/models", "x-api-key", "fixture", `{"data":[{"id":"a"},{"id":"z"}]}`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path || r.Header.Get(tc.header) != tc.key || r.URL.RawQuery != "" {
					t.Error("unexpected request")
				}
				fmt.Fprint(w, tc.reply)
			}))
			defer server.Close()
			a, path, _ := newSetupApp(t)
			a.httpClient = server.Client()
			url := server.URL
			if tc.provider == "openai" {
				url += "/v1"
			}
			rr := httptest.NewRecorder()
			body := fmt.Sprintf(`{"provider":%q,"baseUrl":%q,"apiKey":"fixture"}`, tc.provider, url)
			a.setupModelsHandler()(rr, httptest.NewRequest(http.MethodPost, "/api/setup/models", strings.NewReader(body)))
			require.Equal(t, 200, rr.Code)
			require.JSONEq(t, `{"models":["a","z"]}`, rr.Body.String())
			require.NoFileExists(t, path)
		})
	}
}

func TestDesktopVerifiedRevisionAndRelaunch(t *testing.T) {
	t.Parallel()
	a, path, mux := newSetupApp(t)
	a.singleUser = true
	d, keys := profileFixture(t)
	a.desktopSettings = d
	a.primaryCredentialStore = keys
	var probes atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		fmt.Fprint(w, `{"data":[{"id":"primary"},{"id":"second"}]}`)
	}))
	defer s.Close()
	a.httpClient = s.Client()
	a.engine = &agent.Engine{}
	post := func(model string, revision uint64) *httptest.ResponseRecorder {
		return postSetup(t, mux, fmt.Sprintf(`{"provider":"local","baseUrl":%q,"model":%q,"expectedRevision":%d,"apiKey":"fixture-secret"}`, s.URL, model, revision))
	}
	for range 2 {
		rr := post("primary", 0)
		require.Equal(t, 200, rr.Code, rr.Body.String())
		require.NotContains(t, rr.Body.String(), "fixture-secret")
		require.NotContains(t, rr.Body.String(), "keyId")
		require.Contains(t, rr.Body.String(), `"verified":true`)
		require.Contains(t, rr.Body.String(), `"revision":1`)
	}
	require.Equal(t, int32(1), probes.Load())
	require.GreaterOrEqual(t, post("second", 0).Code, 400)
	require.Equal(t, "primary", a.cloneEngine().Model)
	require.Equal(t, 200, post("second", 1).Code)
	require.Equal(t, "second", a.cloneEngine().Model)
	require.NoFileExists(t, path)
	s.Close()
	fresh, _, _ := newSetupApp(t)
	fresh.desktopSettings = &desktopSettings{dir: d.dir, keys: keys, write: writeSettingsFile}
	fresh.primaryCredentialStore = keys
	fresh.singleUser = true
	require.NoError(t, fresh.desktopSettings.restore(fresh.cfg))
	rr := httptest.NewRecorder()
	fresh.setupStatusHandler()(rr, httptest.NewRequest(http.MethodGet, "/api/setup/status", nil))
	require.Contains(t, rr.Body.String(), `"revision":2`)
	require.Contains(t, rr.Body.String(), `"ready":true`)
	require.Equal(t, "second", fresh.cfg.LLMClient.ActiveModel())
	require.Equal(t, int32(2), probes.Load())
	for _, body := range []string{`{"llmProvider":"openai","llmModel":"bypass"}`, `{"configPatch":{"llmClient":{"provider":"openai"}}}`, `{"configPatch":{"__root":{"llm_client":{"provider":"openai"}}}}`} {
		rr = httptest.NewRecorder()
		fresh.agentdConfigHandler()(rr, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(body)))
		require.Equal(t, http.StatusConflict, rr.Code)
	}
	rr = httptest.NewRecorder()
	fresh.agentdConfigHandler()(rr, httptest.NewRequest(http.MethodPut, "/api/config/agentd", strings.NewReader(`{"memoryEnabled":false}`)))
	require.Equal(t, http.StatusForbidden, rr.Code)
	// Saving unrelated preferences after relaunch must not create a YAML file
	// or serialize the restored primary credential.
	rr = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/config/agentd", strings.NewReader(`{"settingsRevision":2,"lexMinifyLevel":3}`))
	req.Header.Set(desktopauth.HeaderName, "fixture")
	desktopauth.Middleware("fixture", fresh.agentdConfigHandler()).ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	require.NoFileExists(t, fresh.cfg.ConfigPath)
	raw, err := os.ReadFile(filepath.Join(d.dir, settingsName))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-secret")
	require.Equal(t, "second", fresh.cfg.LLMClient.ActiveModel())
	require.Equal(t, "fixture-secret", fresh.cfg.LLMClient.ActiveAPIKey())
}

func TestSetupStatusTracksOnlyThePublishedConnection(t *testing.T) {
	t.Parallel()
	a, _, mux := newSetupApp(t)
	a.singleUser = true
	a.desktopSettings, a.primaryCredentialStore = profileFixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"id":"local","model":"primary","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
			return
		}
		if r.URL.Path == "/offline" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"primary"},{"id":"replacement"}]}`)
	}))
	defer server.Close()
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	a.httpClient = server.Client()
	handler := a.setupStatusHandler()
	check := func(want string, ready bool) {
		t.Helper()
		rr := httptest.NewRecorder()
		handler(rr, httptest.NewRequest(http.MethodGet, "/api/setup/status", nil))
		var status setupStatusResponse
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &status))
		require.Equal(t, want, status.State)
		require.Equal(t, ready, status.Ready)
		require.Equal(t, ready, status.Verified)
	}
	submit := func(model string, rev int) *httptest.ResponseRecorder {
		return postSetup(t, mux, fmt.Sprintf(`{"provider":"local","baseUrl":%q,"model":%q,"expectedRevision":%d}`, server.URL, model, rev))
	}
	check("needs_setup", false)
	require.Zero(t, calls.Load())
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- submit("primary", 0) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("verification did not start")
	}
	check("verifying", false)
	unblock()
	rr := <-result
	require.Equal(t, 200, rr.Code, rr.Body.String())
	check("ready", true)
	require.Equal(t, int32(1), calls.Load())
	old := a.primaryConnection
	fail := func() {
		resp, err := (&http.Client{Transport: old}).Get(server.URL + "/offline")
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	fail()
	check("degraded", true)
	reply, err := a.llm.Chat(t.Context(), []llm.Message{{Role: "user", Content: "local fixture"}}, nil, "primary")
	require.NoError(t, err)
	require.Equal(t, "ok", reply.Content)
	check("ready", true)
	require.Equal(t, 200, submit("replacement", 1).Code)
	fail()
	check("ready", true)
	require.NotSame(t, old, a.primaryConnection)
}

func TestConnectionIgnoresCancellation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code     int
		err      error
		degraded bool
	}{
		{0, context.Canceled, false}, {0, context.DeadlineExceeded, true}, {429, nil, true}, {408, nil, true}, {503, nil, true}, {400, nil, false}, {200, nil, false},
	} {
		c := &primaryConnection{base: connectionTestTransport{code: tc.code, err: tc.err}}
		_, err := c.RoundTrip(httptest.NewRequest(http.MethodPost, "/", nil))
		require.ErrorIs(t, err, tc.err)
		require.Equal(t, tc.degraded, c.degraded.Load())
	}
}

type connectionTestTransport struct {
	code int
	err  error
}

func (t connectionTestTransport) RoundTrip(*http.Request) (*http.Response, error) {
	if t.err != nil {
		return nil, t.err
	}
	return &http.Response{StatusCode: t.code, Body: http.NoBody}, nil
}
