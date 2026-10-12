package mass

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// API is the agentd-facing JSON surface for MASS studies (plan §5):
//
//	POST /api/mass/studies            create study
//	GET  /api/mass/studies/{id}       champion, iterations, judgments, budgets
//	POST /api/mass/studies/{id}/advance?phase=search|collect|rank|select|render|export
//	GET  /api/mass/studies/{id}/export  training bundle manifest
//	GET  /api/mass/studies/{id}/events  recent judgments (SSE-ready stream)
//
// Handlers are stdlib-only so agentd can mount them behind its auth middleware.
type API struct {
	Pipelines map[string]*Pipeline
	Factory   func(studyID string) (*Pipeline, error)
}

// NewAPI constructs an empty API registry.
func NewAPI(factory func(studyID string) (*Pipeline, error)) *API {
	return &API{Pipelines: map[string]*Pipeline{}, Factory: factory}
}

// Handler returns the http.Handler for the /api/mass routes.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/mass/studies", a.handleCreate)
	mux.HandleFunc("GET /api/mass/studies/", a.handleStudy)
	mux.HandleFunc("POST /api/mass/studies/", a.handleAdvance)
	return mux
}

type createStudyRequest struct {
	ID     string          `json:"id"`
	Task   Task            `json:"task"`
	Config *PipelineConfig `json:"config,omitempty"`
}

func (a *API) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req createStudyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.Task.Prompt) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("mass: id and task.prompt are required"))
		return
	}
	if a.Factory != nil {
		p, err := a.Factory(req.ID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		a.Pipelines[req.ID] = p
		writeJSON(w, http.StatusCreated, p.Study)
		return
	}
	cfg := DefaultPipelineConfig()
	if req.Config != nil {
		cfg = *req.Config
	}
	study := &Study{
		ID:        req.ID,
		Task:      req.Task,
		Models:    ModelRoles{Executor: ModelBinding{Model: "default"}, Optimizer: ModelBinding{Model: "default"}, Evaluator: ModelBinding{Model: "default"}},
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	champion := SeedWorkflow()
	study.Champion = &champion
	p := NewPipeline(study, SearchDeps{}, cfg)
	a.Pipelines[req.ID] = p
	writeJSON(w, http.StatusCreated, study)
}

func (a *API) handleStudy(w http.ResponseWriter, r *http.Request) {
	id, rest := splitStudyPath(r.URL.Path)
	p := a.pipelineFor(id)
	if p == nil {
		writeErr(w, http.StatusNotFound, errors.New("mass: study not found"))
		return
	}
	if strings.Trim(rest, "/") == "events" {
		writeJSON(w, http.StatusOK, p.Study.Feedback)
		return
	}
	if strings.Trim(rest, "/") == "export" {
		writeJSON(w, http.StatusOK, p.Manifest)
		return
	}
	writeJSON(w, http.StatusOK, p.Study)
}

func (a *API) handleAdvance(w http.ResponseWriter, r *http.Request) {
	id, rest := splitStudyPath(r.URL.Path)
	if strings.Trim(rest, "/") != "advance" {
		writeErr(w, http.StatusNotFound, errors.New("mass: unknown route"))
		return
	}
	p := a.pipelineFor(id)
	if p == nil {
		writeErr(w, http.StatusNotFound, errors.New("mass: study not found"))
		return
	}
	phase := r.URL.Query().Get("phase")
	if phase == "" {
		phase = "search"
	}
	var (
		result any
		err    error
	)
	switch phase {
	case "search":
		if p.Study.Champion == nil {
			writeErr(w, http.StatusBadRequest, errors.New("mass: study has no champion workflow"))
			return
		}
		result, err = p.SearchStage(r.Context(), *p.Study.Champion)
	case "collect":
		result, err = p.CollectStage(r.Context())
	case "rank":
		result, err = p.RankStage(r.Context())
	case "select":
		result = p.SelectStage()
	case "render":
		train, val := p.RenderStage()
		result = map[string]any{"train": len(train), "val": len(val)}
	case "export":
		result, err = p.ExportStage("mass-export/" + id)
	case "report":
		result = p.Report()
	default:
		writeErr(w, http.StatusBadRequest, errors.New("mass: unknown phase "+phase))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) pipelineFor(id string) *Pipeline {
	if p, ok := a.Pipelines[id]; ok {
		return p
	}
	if a.Factory != nil {
		p, err := a.Factory(id)
		if err != nil {
			return nil
		}
		a.Pipelines[id] = p
		return p
	}
	return nil
}

// splitStudyPath splits "/api/mass/studies/{id}/..." into id and the rest.
func splitStudyPath(path string) (string, string) {
	trimmed := strings.TrimPrefix(path, "/api/mass/studies/")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], parts[1]
}

// SeedWorkflow is the starting champion for new studies: a single solver role
// with one required contract.
func SeedWorkflow() WorkflowSpec {
	return WorkflowSpec{
		ID:      "seed",
		Version: 1,
		Roles: []Role{{
			Name:        "solver",
			Instruction: "Solve the task and produce a report.",
			Contracts:   []ContractCheck{{Name: "has_report", Kind: ContractBool, Required: true}},
		}},
		Hops: []Hop{
			{From: "orchestrator", To: "solver"},
			{From: "solver", To: "orchestrator"},
		},
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
