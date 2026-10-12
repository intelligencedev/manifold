package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/mass"
)

func TestMassStudyLifecycleHandlers(t *testing.T) {
	t.Parallel()

	a := &app{
		cfg:         &config.Config{Workdir: t.TempDir()},
		massRuntime: newMassRuntime(),
	}

	// Defaults endpoint surfaces the reference config and phase list.
	rec := httptest.NewRecorder()
	a.massDefaultsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mass/defaults", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("defaults status = %d body=%s", rec.Code, rec.Body.String())
	}
	var defaults struct {
		Config mass.PipelineConfig `json:"config"`
		Phases []string            `json:"phases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &defaults); err != nil {
		t.Fatalf("unmarshal defaults: %v", err)
	}
	if defaults.Config.Search.MaxIterations != 15 || len(defaults.Phases) == 0 {
		t.Fatalf("defaults = %+v phases = %v", defaults.Config, defaults.Phases)
	}

	// Create a study with a default binding (no specialist needed).
	body := `{"id":"s1","task":{"id":"t1","prompt":"investigate X"},"models":{"executor":{"model":"m1"}}}`
	rec = httptest.NewRecorder()
	a.massStudiesHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mass/studies", strings.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created mass.Study
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal study: %v", err)
	}
	if created.ID != "s1" || created.Models.Executor.Model != "m1" {
		t.Fatalf("created = %+v", created)
	}
	if created.Champion == nil || len(created.Champion.Roles) != 1 {
		t.Fatalf("champion not seeded: %+v", created.Champion)
	}

	// Duplicate create conflicts.
	rec = httptest.NewRecorder()
	a.massStudiesHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mass/studies", strings.NewReader(body)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate create status = %d, want 409", rec.Code)
	}

	// Invalid create rejected.
	rec = httptest.NewRecorder()
	a.massStudiesHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mass/studies", strings.NewReader(`{"id":"","task":{"prompt":""}}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid create status = %d, want 400", rec.Code)
	}

	// Detail read returns study + report envelope.
	rec = httptest.NewRecorder()
	a.massStudyDetailHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mass/studies/s1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Study  mass.Study     `json:"study"`
		Report map[string]any `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if detail.Study.ID != "s1" || detail.Report["studyId"] != "s1" {
		t.Fatalf("detail = %+v report = %+v", detail.Study, detail.Report)
	}

	// Unknown study 404s.
	rec = httptest.NewRecorder()
	a.massStudyDetailHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mass/studies/ghost", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("ghost detail status = %d, want 404", rec.Code)
	}

	// Unknown phase rejected.
	rec = httptest.NewRecorder()
	a.massStudyDetailHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mass/studies/s1/advance?phase=nope", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad phase status = %d, want 400", rec.Code)
	}

	// Fast synchronous phase (report) works without any model calls.
	rec = httptest.NewRecorder()
	a.massStudyDetailHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mass/studies/s1/advance?phase=report", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("report phase status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Events endpoint returns feedback + judgments envelopes.
	rec = httptest.NewRecorder()
	a.massStudyDetailHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mass/studies/s1/events", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("events status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMassUnknownSpecialistRejected(t *testing.T) {
	t.Parallel()

	a := &app{
		cfg:         &config.Config{Workdir: t.TempDir()},
		massRuntime: newMassRuntime(),
	}
	body := `{"id":"s2","task":{"prompt":"p"},"models":{"executor":{"specialist":"ghost"}}}`
	rec := httptest.NewRecorder()
	a.massStudiesHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/mass/studies", strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown specialist status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}
