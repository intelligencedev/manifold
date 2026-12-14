package agentd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/mass"
)

func TestMassDecisionTransport(t *testing.T) {
	for _, status := range []int{200, 302, 400} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/systemone" || r.Header.Get("Cookie") != "" {
					t.Error("wrong request")
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"answers":{"preference":{"type":"choice","choice":"A"}}}`))
			}))
			defer server.Close()
			c := mass.DefaultDecisionConfig()
			c.Mode = "shadow"
			c.Endpoint = server.URL + "/v1/systemone"
			a := &app{}
			raw, err := a.massDecisionCall(42)(context.Background(), c, json.RawMessage(`{"model":"test"}`))
			if status == 200 && (err != nil || !json.Valid(raw)) {
				t.Fatal(string(raw), err)
			}
			if status != 200 && err == nil {
				t.Fatal("accepted upstream failure")
			}
			c.APIKeySecret = "missing"
			if _, err := a.massDecisionCall(42)(context.Background(), c, []byte(`{}`)); err == nil {
				t.Fatal("missing secret accepted")
			}
		})
	}
}

func TestMassDecisionConfiguration(t *testing.T) {
	a := &app{cfg: &config.Config{Workdir: t.TempDir()}, massRuntime: newMassRuntime()}
	rec := httptest.NewRecorder()
	a.massStudiesHandler().ServeHTTP(rec, httptest.NewRequest("POST", "/api/mass/studies", strings.NewReader(`{"id":"s","task":{"prompt":"test"}}`)))
	if rec.Code != 201 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	c := mass.DefaultDecisionConfig()
	c.Mode = "shadow"
	data, _ := json.Marshal(c)
	save := func() *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		a.massStudyDetailHandler().ServeHTTP(r, httptest.NewRequest("POST", "/api/mass/studies/s/decision", strings.NewReader(string(data))))
		return r
	}
	if r := save(); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	store := a.massStoreFor(systemUserID)
	study, err := store.LoadStudy(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCheckpoint(t.Context(), study, []mass.RunRecord{{ID: "saved", StudyID: "s"}}); err != nil {
		t.Fatal(err)
	}
	a.massRuntime = newMassRuntime()
	p, err := a.massPipelineFor(context.Background(), systemUserID, "s")
	if err != nil || p.Config.Decision != c || len(p.Runs) != 1 {
		t.Fatal(p, err)
	}
	a.massRuntime.running[massKey(systemUserID, "s")] = "search"
	if r := save(); r.Code != 409 {
		t.Fatal(r.Code, r.Body.String())
	}
	c.Endpoint = "http://example.com/v1/systemone"
	if validateMassDecision(c) == nil {
		t.Fatal("insecure endpoint accepted")
	}
}

func TestMassDecisionLocalModel(t *testing.T) {
	if os.Getenv("MANIFOLD_TEST_D3") != "1" {
		t.Skip("opt-in live local model")
	}
	a := &app{}
	c := mass.DefaultDecisionConfig()
	c.Mode = "shadow"
	raw, err := a.massDecisionCall(systemUserID)(context.Background(), c, json.RawMessage(`{"model":"vllm-sr/d3-mini","state":"Task: answer 2+2. A: 4. B: 5.","questions":{"preference":{"type":"choice","instructions":"Select the correct workspace.","criteria":{"A":"A is correct","B":"B is correct","tie":"Equal"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Answers map[string]struct {
			Choice string `json:"choice"`
		} `json:"answers"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Answers["preference"].Choice != "A" {
		t.Fatal(string(raw))
	}
}

func TestMassDecisionSecretIsolation(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer test-value" {
			t.Error("credential was not resolved")
		}
		_, _ = w.Write([]byte(`{"answers":{}}`))
	}))
	defer server.Close()
	a := &app{namedSecretsStore: newTestSecretsStore(t, "decision-key", "test-value")}
	c := mass.DefaultDecisionConfig()
	c.APIKeySecret = "decision-key"
	c.Endpoint = server.URL + "/v1/systemone"
	if _, err := a.massDecisionCall(systemUserID)(context.Background(), c, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.massDecisionCall(systemUserID+1)(context.Background(), c, []byte(`{}`)); err == nil {
		t.Fatal("cross-user secret was available")
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
