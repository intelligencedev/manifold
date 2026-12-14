package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	llmpkg "manifold/internal/llm"
	"manifold/internal/mass"
	"manifold/internal/specialists"
)

// massAsyncPhases are the LLM-heavy stages that run in the background so long
// searches never hold an HTTP request open (the UI polls study detail until the
// running phase clears). Fast, deterministic stages stay synchronous.
var massAsyncPhases = map[string]bool{"search": true, "collect": true, "rank": true}

const massPhaseTimeout = 45 * time.Minute

var (
	errMassNoChampion           = errors.New("mass: study has no champion workflow")
	errMassUnknownPhase         = errors.New("mass: unknown phase")
	errMassUnknownSpecialist    = errors.New("mass: unknown specialist")
	errMassSpecialistNoProvider = errors.New("mass: specialist has no usable provider")
)

// massRuntime tracks per-user MASS study state: file stores, live pipelines,
// and which phase is currently running for a study.
type massRuntime struct {
	ctx       context.Context
	cancel    context.CancelFunc
	phases    sync.WaitGroup
	snapshots map[string]massSnapshot
	mu        sync.Mutex
	stores    map[int64]*mass.FileStore
	pipelines map[string]*mass.Pipeline // key: userID/studyID
	running   map[string]string         // key: userID/studyID -> phase
	lastPhase map[string]string
	lastErr   map[string]string
	lastRes   map[string]any
}

func newMassRuntime() *massRuntime {
	ctx, cancel := context.WithCancel(context.Background())
	return &massRuntime{
		ctx: ctx, cancel: cancel, snapshots: map[string]massSnapshot{},
		stores:    map[int64]*mass.FileStore{},
		pipelines: map[string]*mass.Pipeline{},
		running:   map[string]string{},
		lastPhase: map[string]string{},
		lastErr:   map[string]string{},
		lastRes:   map[string]any{},
	}
}

func (m *massRuntime) close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.phases.Wait()
}

// A stage owns its mutable pipeline from admission through completion.
// While it runs, polling reads the last complete study instead.
type massSnapshot struct {
	detail   json.RawMessage
	feedback json.RawMessage
	manifest mass.ExportManifest
}

func massKey(userID int64, studyID string) string {
	return strconv.FormatInt(userID, 10) + "/" + studyID
}

func (a *app) massStoreFor(userID int64) *mass.FileStore {
	a.massRuntime.mu.Lock()
	defer a.massRuntime.mu.Unlock()
	if store, ok := a.massRuntime.stores[userID]; ok {
		return store
	}
	store := mass.NewFileStore(filepath.Join(a.cfg.Workdir, "users", strconv.FormatInt(userID, 10), "mass-studies"))
	a.massRuntime.stores[userID] = store
	return store
}

// massDefaultsHandler returns the reference PipelineConfig and the phase list
// so the UI can pre-fill its configuration form.
func (a *app) massDefaultsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		setChatCORSHeaders(w, r, "GET, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if _, err := a.requireUserID(r); err != nil {
			if a.cfg.Auth.Enabled {
				w.Header().Set("WWW-Authenticate", `Bearer realm="sio"`)
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		writeWarppJSON(w, http.StatusOK, map[string]any{
			"config": a.massPipelineDefaults(),
			"phases": []string{"plan", "search", "collect", "rank", "select", "render", "export", "report"},
		})
	}
}

type massModelBindingRequest struct {
	Specialist string `json:"specialist,omitempty"`
	Model      string `json:"model,omitempty"`
}

type massModelRolesRequest struct {
	Executor      massModelBindingRequest `json:"executor"`
	Optimizer     massModelBindingRequest `json:"optimizer"`
	Evaluator     massModelBindingRequest `json:"evaluator"`
	ExternalJudge massModelBindingRequest `json:"externalJudge"`
}

type massCreateStudyRequest struct {
	ID     string                 `json:"id"`
	Task   mass.Task              `json:"task"`
	Config *mass.PipelineConfig   `json:"config,omitempty"`
	Models *massModelRolesRequest `json:"models,omitempty"`
}

// massStudiesHandler lists studies and creates new ones. Study creation takes
// the task, an optional PipelineConfig, and per-role model bindings — each
// binding names an existing specialist to reuse, or an explicit model.
func (a *app) massStudiesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		setChatCORSHeaders(w, r, "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		userID, err := a.requireUserID(r)
		if err != nil {
			if a.cfg.Auth.Enabled {
				w.Header().Set("WWW-Authenticate", `Bearer realm="sio"`)
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		store := a.massStoreFor(userID)
		switch r.Method {
		case http.MethodGet:
			studies, err := store.ListStudies(r.Context())
			if err != nil {
				log.Error().Err(err).Int64("user_id", userID).Msg("mass_list_studies_failed")
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			writeWarppJSON(w, http.StatusOK, map[string]any{"studies": studies})
		case http.MethodPost:
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			defer r.Body.Close()
			var req massCreateStudyRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			req.ID = strings.TrimSpace(req.ID)
			req.Task.Prompt = strings.TrimSpace(req.Task.Prompt)
			if req.ID == "" || req.Task.Prompt == "" {
				http.Error(w, "id and task.prompt are required", http.StatusBadRequest)
				return
			}
			if !filepath.IsLocal(req.ID) || strings.ContainsAny(req.ID, `/\:`) || strings.HasSuffix(req.ID, ".") {
				http.Error(w, "invalid study id", http.StatusBadRequest)
				return
			}
			if _, err := store.LoadStudy(r.Context(), req.ID); err == nil {
				http.Error(w, "study already exists", http.StatusConflict)
				return
			} else if !errors.Is(err, os.ErrNotExist) {
				http.Error(w, "could not read existing study", http.StatusInternalServerError)
				return
			}
			cfg := a.massPipelineDefaults()
			if req.Config != nil {
				cfg = *req.Config
				cfg.Decision = a.massDecisionDefaults(cfg.Decision)
			}
			if err := validateMassDecision(cfg.Decision); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Task.ID == "" {
				req.Task.ID = "task-1"
			}
			models, err := a.resolveMassModelRoles(r.Context(), userID, req.Models)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			now := time.Now().UTC()
			champion := mass.SeedWorkflow()
			study := &mass.Study{
				ID:        req.ID,
				Task:      req.Task,
				Models:    models,
				Champion:  &champion,
				CreatedAt: now,
				UpdatedAt: now,
			}
			p, err := a.buildMassPipeline(r.Context(), userID, study, cfg)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			payload, err := json.Marshal(study)
			if err != nil {
				http.Error(w, "could not encode study", http.StatusInternalServerError)
				return
			}
			m := a.massRuntime
			m.mu.Lock()
			err = store.CreateStudy(r.Context(), *study)
			if err == nil {
				m.pipelines[massKey(userID, req.ID)] = p
			}
			m.mu.Unlock()
			if errors.Is(err, os.ErrExist) {
				http.Error(w, "study already exists", http.StatusConflict)
				return
			}
			if err != nil {
				log.Error().Msg("mass_save_study_failed")
				http.Error(w, "could not save study", http.StatusInternalServerError)
				return
			}
			writeWarppJSON(w, http.StatusCreated, json.RawMessage(payload))
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// massStudyDetailHandler serves per-study reads and stage advancement:
//
//	GET  /api/mass/studies/{id}            study + report + run state
//	POST /api/mass/studies/{id}/advance    run one pipeline stage (?phase=)
//	GET  /api/mass/studies/{id}/export     training bundle manifest
//	GET  /api/mass/studies/{id}/events     feedback + judgments
func (a *app) massStudyDetailHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		setChatCORSHeaders(w, r, "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		userID, err := a.requireUserID(r)
		if err != nil {
			if a.cfg.Auth.Enabled {
				w.Header().Set("WWW-Authenticate", `Bearer realm="sio"`)
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/mass/studies/"), "/")
		if rest == "" {
			http.NotFound(w, r)
			return
		}
		studyID, suffix, _ := strings.Cut(rest, "/")
		if studyID == "" || strings.Contains(studyID, "/") {
			http.NotFound(w, r)
			return
		}
		switch {
		case suffix == "" && r.Method == http.MethodGet:
			a.serveMassStudyDetail(w, r, userID, studyID)
		case suffix == "decision" && r.Method == http.MethodPost:
			a.serveMassDecisionConfig(w, r, userID, studyID)
		case suffix == "advance" && r.Method == http.MethodPost:
			a.serveMassAdvance(w, r, userID, studyID)
		case suffix == "export" && r.Method == http.MethodGet:
			p, err := a.massPipelineFor(r.Context(), userID, studyID)
			if err != nil {
				http.Error(w, "study not found", http.StatusNotFound)
				return
			}
			m := a.massRuntime
			m.mu.Lock()
			snap, busy := m.snapshots[massKey(userID, studyID)]
			manifest := snap.manifest
			if !busy {
				manifest = p.Manifest
			}
			m.mu.Unlock()
			writeWarppJSON(w, http.StatusOK, manifest)
		case suffix == "events" && r.Method == http.MethodGet:
			a.serveMassEvents(w, r, userID, studyID)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func (a *app) serveMassStudyDetail(w http.ResponseWriter, r *http.Request, userID int64, studyID string) {
	p, err := a.massPipelineFor(r.Context(), userID, studyID)
	if err != nil {
		http.Error(w, "study not found", http.StatusNotFound)
		return
	}
	key := massKey(userID, studyID)
	m := a.massRuntime
	m.mu.Lock()
	snap, busy := m.snapshots[key]
	var encodeErr error
	if !busy {
		snap, encodeErr = m.snapshotLocked(key, p)
	}
	m.mu.Unlock()
	if encodeErr != nil {
		http.Error(w, "could not read study", 500)
		return
	}
	writeWarppJSON(w, http.StatusOK, snap.detail)
}

func (m *massRuntime) snapshotLocked(key string, p *mass.Pipeline) (massSnapshot, error) {
	resp := map[string]any{"study": p.Study, "report": p.Report()}
	if phase := m.running[key]; phase != "" {
		resp["running"] = phase
	}
	if phase := m.lastPhase[key]; phase != "" {
		resp["lastPhase"] = phase
	}
	if msg := m.lastErr[key]; msg != "" {
		resp["lastError"] = msg
	}
	if res := m.lastRes[key]; res != nil {
		resp["lastResult"] = res
	}
	if p.Manifest.StudyID != "" {
		resp["manifest"] = p.Manifest
	}
	detail, err := json.Marshal(resp)
	if err != nil {
		return massSnapshot{}, err
	}
	feedback, err := json.Marshal(p.Study.Feedback)
	return massSnapshot{detail: detail, feedback: feedback, manifest: p.Manifest}, err
}

func (a *app) serveMassAdvance(w http.ResponseWriter, r *http.Request, userID int64, studyID string) {
	p, err := a.massPipelineFor(r.Context(), userID, studyID)
	if err != nil {
		http.Error(w, "study not found", http.StatusNotFound)
		return
	}
	phase := strings.TrimSpace(r.URL.Query().Get("phase"))
	if phase == "" {
		phase = "search"
	}
	if !massValidPhase(phase) {
		http.Error(w, "unknown phase "+phase, http.StatusBadRequest)
		return
	}
	key := massKey(userID, studyID)
	m := a.massRuntime
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		http.Error(w, "app is closing", http.StatusServiceUnavailable)
		return
	}
	if running := m.running[key]; running != "" {
		m.mu.Unlock()
		http.Error(w, "study is already running phase "+running, http.StatusConflict)
		return
	}
	m.running[key] = phase
	snapshot, err := m.snapshotLocked(key, p)
	if err != nil {
		delete(m.running, key)
		m.mu.Unlock()
		http.Error(w, "could not prepare study", 500)
		return
	}
	m.snapshots[key] = snapshot
	m.phases.Add(1)
	m.mu.Unlock()

	run := func(ctx context.Context) (json.RawMessage, error) {
		defer m.phases.Done()
		ctx, cancel := context.WithTimeout(ctx, massPhaseTimeout)
		defer cancel()
		stop := context.AfterFunc(m.ctx, cancel)
		defer stop()
		result, err := runMassPhase(ctx, p, phase, a.massExportDir(userID, studyID))
		var encoded json.RawMessage
		if err == nil {
			encoded, err = json.Marshal(result)
		}
		m.mu.Lock()
		delete(m.snapshots, key)
		delete(m.running, key)
		m.lastPhase[key] = phase
		if err != nil {
			m.lastErr[key] = err.Error()
			delete(m.lastRes, key)
		} else {
			delete(m.lastErr, key)
			m.lastRes[key] = encoded
		}
		m.mu.Unlock()
		return encoded, err
	}
	if massAsyncPhases[phase] {
		go func() {
			if _, err := run(m.ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Error().Str("phase", phase).Msg("mass_phase_failed")
			}
		}()
		writeWarppJSON(w, http.StatusAccepted, map[string]any{"phase": phase, "status": "running"})
		return
	}
	result, err := run(r.Context())
	if err != nil {
		writeWarppJSON(w, http.StatusInternalServerError, map[string]any{"phase": phase, "error": err.Error()})
		return
	}
	writeWarppJSON(w, http.StatusOK, map[string]any{"phase": phase, "result": result})
}

func (a *app) serveMassEvents(w http.ResponseWriter, r *http.Request, userID int64, studyID string) {
	p, err := a.massPipelineFor(r.Context(), userID, studyID)
	if err != nil {
		http.Error(w, "study not found", http.StatusNotFound)
		return
	}
	m := a.massRuntime
	m.mu.Lock()
	feedback := m.snapshots[massKey(userID, studyID)].feedback
	if feedback == nil {
		feedback, err = json.Marshal(p.Study.Feedback)
	}
	m.mu.Unlock()
	if err != nil {
		http.Error(w, "could not read study feedback", 500)
		return
	}
	judgments, err := a.massStoreFor(userID).ListJudgments(r.Context(), studyID)
	if err != nil {
		http.Error(w, "could not read study judgments", 500)
		return
	}
	writeWarppJSON(w, http.StatusOK, map[string]any{
		"studyId":   studyID,
		"feedback":  json.RawMessage(feedback),
		"judgments": judgments,
	})
}

func massValidPhase(phase string) bool {
	switch phase {
	case "plan", "search", "collect", "rank", "select", "render", "export", "report":
		return true
	}
	return false
}

// runMassPhase executes one action chosen in the study view.
func runMassPhase(ctx context.Context, p *mass.Pipeline, phase, expDir string) (any, error) {
	switch phase {
	case "plan":
		return p.Plan()
	case "search":
		if p.Study.Champion == nil {
			return nil, errMassNoChampion
		}
		return p.SearchStage(ctx, *p.Study.Champion)
	case "collect":
		return p.CollectStage(ctx)
	case "rank":
		return p.RankStage(ctx)
	case "select":
		return p.SelectStage(), nil
	case "render":
		train, val := p.RenderStage()
		return map[string]any{"train": len(train), "val": len(val)}, nil
	case "export":
		return p.ExportStage(expDir)
	case "report":
		return p.Report(), nil
	}
	return nil, errMassUnknownPhase
}

// massExportDir is the per-study training bundle destination.
func (a *app) massExportDir(userID int64, studyID string) string {
	return filepath.Join(a.cfg.Workdir, "users", strconv.FormatInt(userID, 10), "mass-exports", studyID)
}

// massPipelineFor returns the live pipeline for a study, rebuilding it from the
// persisted bundle (specialist-backed model bindings re-resolve on rebuild) when
// the process has not seen the study yet.
func (a *app) massPipelineFor(ctx context.Context, userID int64, studyID string) (*mass.Pipeline, error) {
	key := massKey(userID, studyID)
	a.massRuntime.mu.Lock()
	if p, ok := a.massRuntime.pipelines[key]; ok {
		a.massRuntime.mu.Unlock()
		return p, nil
	}
	a.massRuntime.mu.Unlock()
	store := a.massStoreFor(userID)
	study, err := store.LoadStudy(ctx, studyID)
	if err != nil {
		return nil, err
	}
	cfg := a.massPipelineDefaults()
	cfg.Decision = a.massDecisionDefaults(study.Decision)
	cfg.Search, cfg.Collect, cfg.Select, cfg.Budget = study.Search, study.Collect, study.Select, study.Budget
	p, err := a.buildMassPipeline(ctx, userID, &study, cfg)
	if err != nil {
		return nil, err
	}
	p.Runs, err = store.ListRuns(ctx, studyID)
	if err != nil {
		return nil, err
	}
	a.massRuntime.mu.Lock()
	if existing := a.massRuntime.pipelines[key]; existing != nil {
		p = existing
	} else {
		a.massRuntime.pipelines[key] = p
	}
	a.massRuntime.mu.Unlock()
	return p, nil
}

// buildMassPipeline wires a study's loop roles to resolved providers.
func (a *app) buildMassPipeline(ctx context.Context, userID int64, study *mass.Study, cfg mass.PipelineConfig) (*mass.Pipeline, error) {
	store := a.massStoreFor(userID)
	execProv, execModel, err := a.resolveMassModel(ctx, userID, study.Models.Executor)
	if err != nil {
		return nil, err
	}
	evalProv, evalModel, err := a.resolveMassModel(ctx, userID, study.Models.Evaluator)
	if err != nil {
		return nil, err
	}
	optProv, optModel, err := a.resolveMassModel(ctx, userID, study.Models.Optimizer)
	if err != nil {
		return nil, err
	}
	deps := mass.SearchDeps{
		Decision: a.massDecisionCall(userID),
		Executor: &mass.TeamExecutor{
			Runner:    &mass.ProviderRunner{Provider: execProv, Model: execModel},
			HopPolicy: cfg.Search.HopPolicy,
		},
		Evaluator: &mass.ChatEvaluator{Provider: evalProv, Model: evalModel},
		Optimizer: &mass.LLMOptimizer{Provider: optProv, Model: optModel, Retries: cfg.Search.MaxOptimizerRetries},
		Store:     store,
		Audit:     mass.StoreAudit{Store: store},
	}
	// The external judge is audit-only: judgments feed agreement telemetry and
	// promotion gates, never the search loop's decisions.
	if ext := study.Models.ExternalJudge; ext.Specialist != "" || ext.Model != "" {
		extProv, extModel, err := a.resolveMassModel(ctx, userID, ext)
		if err != nil {
			return nil, err
		}
		deps.External = &mass.ExternalJudgeEvaluator{
			Inner: &mass.ChatEvaluator{Provider: extProv, Model: extModel, NameTag: "external"},
			Sink:  mass.StoreAudit{Store: store},
			Study: study.ID,
		}
	}
	return mass.NewPipeline(study, deps, cfg), nil
}

// resolveMassModelRoles normalizes the create-request model bindings.
func (a *app) resolveMassModelRoles(ctx context.Context, userID int64, req *massModelRolesRequest) (mass.ModelRoles, error) {
	roles := mass.ModelRoles{}
	if req == nil {
		return roles, nil
	}
	var err error
	if roles.Executor, err = a.normalizeMassBinding(ctx, userID, req.Executor); err != nil {
		return roles, err
	}
	if roles.Optimizer, err = a.normalizeMassBinding(ctx, userID, req.Optimizer); err != nil {
		return roles, err
	}
	if roles.Evaluator, err = a.normalizeMassBinding(ctx, userID, req.Evaluator); err != nil {
		return roles, err
	}
	if roles.ExternalJudge, err = a.normalizeMassBinding(ctx, userID, req.ExternalJudge); err != nil {
		return roles, err
	}
	return roles, nil
}

// normalizeMassBinding validates a binding (specialist must exist) and records
// the resolved model name so the study bundle is self-describing.
func (a *app) normalizeMassBinding(ctx context.Context, userID int64, b massModelBindingRequest) (mass.ModelBinding, error) {
	b.Specialist = strings.TrimSpace(b.Specialist)
	b.Model = strings.TrimSpace(b.Model)
	if b.Specialist == "" && b.Model == "" {
		return mass.ModelBinding{}, nil
	}
	out := mass.ModelBinding{Model: b.Model, Specialist: b.Specialist}
	if b.Specialist != "" {
		agent, err := a.massSpecialistFor(ctx, userID, b.Specialist)
		if err != nil {
			return out, err
		}
		out.Model = agent.Model
		if b.Model != "" {
			out.Model = b.Model
		}
	}
	return out, nil
}

func (a *app) massSpecialistFor(ctx context.Context, userID int64, name string) (*specialists.Agent, error) {
	reg, err := a.specialistsRegistryForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if reg == nil {
		return nil, errMassUnknownSpecialist
	}
	agent, ok := reg.Get(name)
	if !ok {
		return nil, errMassUnknownSpecialist
	}
	return agent, nil
}

// resolveMassModel turns a stored binding into a live provider + model. A
// specialist binding reuses that specialist's provider configuration; otherwise
// the app's default LLM serves the role.
func (a *app) resolveMassModel(ctx context.Context, userID int64, b mass.ModelBinding) (llmpkg.Provider, string, error) {
	model := strings.TrimSpace(b.Model)
	if b.Specialist != "" {
		agent, err := a.massSpecialistFor(ctx, userID, b.Specialist)
		if err != nil {
			return nil, "", err
		}
		if model == "" {
			model = agent.Model
		}
		provider := agent.Provider()
		if provider == nil {
			return nil, "", errMassSpecialistNoProvider
		}
		return provider, model, nil
	}
	if model == "" {
		model = resolveLLMClientModel(a.cfg.LLMClient)
	}
	return a.llm, model, nil
}
