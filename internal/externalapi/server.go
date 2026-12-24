package externalapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/control"
	"manifold/internal/externalaccess"
	"manifold/internal/mcpserver"
	"manifold/internal/observability"
)

const maxJSONBodyBytes = 64 << 10

// RuntimeStatus reports the live listener state to the desktop Settings UI.
type RuntimeStatus struct {
	Listening    bool   `json:"listening"`
	ListenAddr   string `json:"listen_addr,omitempty"`
	HTTPBaseURL  string `json:"http_base_url,omitempty"`
	MCPEndpoint  string `json:"mcp_endpoint,omitempty"`
	OpenAPIURL   string `json:"openapi_url,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	Paused       bool   `json:"paused"`
	Enabled      bool   `json:"enabled"`
	Port         int    `json:"port"`
	DBGeneration string `json:"db_generation,omitempty"`
	AutoDisabled bool   `json:"auto_disabled,omitempty"`
}

// Gateway manages the dedicated opt-in loopback HTTP & Streamable HTTP MCP server.
type Gateway struct {
	svc     *control.Service
	store   *externalaccess.Store
	mcpMgr  *mcpserver.Manager
	limiter *externalaccess.RateLimiter

	mu           sync.Mutex
	server       *http.Server
	listener     net.Listener
	authority    string
	lastError    string
	autoDisabled bool
	dbGeneration string
	draining     bool
}

// NewGateway constructs an inactive external gateway ready to be started on opt-in.
func NewGateway(svc *control.Service, store *externalaccess.Store) *Gateway {
	return &Gateway{
		svc:     svc,
		store:   store,
		mcpMgr:  mcpserver.NewManager(svc, store),
		limiter: externalaccess.NewRateLimiter(30, 60, 20, 40),
	}
}

// MCPManager exposes the MCP manager (useful for session invalidation and tests).
func (g *Gateway) MCPManager() *mcpserver.Manager {
	return g.mcpMgr
}

// Initialize reconciles the active DB generation and starts the listener if
// external access is enabled and unpaused. Port conflicts are recorded cleanly
// without preventing Manifold Desktop from starting.
func (g *Gateway) Initialize(ctx context.Context, activeDBGeneration string) error {
	g.mu.Lock()
	g.dbGeneration = activeDBGeneration
	g.mu.Unlock()

	disabled, err := g.store.ReconcileDBGeneration(ctx, activeDBGeneration)
	if err != nil {
		g.setLastError(err.Error())
		return err
	}
	if disabled {
		g.mu.Lock()
		g.autoDisabled = true
		g.lastError = "External access was disabled because the active database generation changed. Re-enable to reauthorize."
		g.mu.Unlock()
		return nil
	}

	cfg, err := g.store.GetConfig(ctx)
	if err != nil {
		g.setLastError(err.Error())
		return err
	}
	if cfg.Enabled && !cfg.Paused {
		if err := g.Start(cfg.Port); err != nil {
			log.Warn().Err(err).Int("port", cfg.Port).Msg("external access listener failed to bind on startup")
		}
	}
	return nil
}

// ApplyConfig updates persistent configuration and reconciles the live listener.
func (g *Gateway) ApplyConfig(ctx context.Context, enabled, paused bool, port int) (RuntimeStatus, error) {
	g.mu.Lock()
	gen := g.dbGeneration
	g.mu.Unlock()

	cfg, err := g.store.UpdateConfig(ctx, enabled, paused, port, gen)
	if err != nil {
		return g.Status(ctx), err
	}

	g.mu.Lock()
	g.autoDisabled = false
	g.lastError = ""
	g.mu.Unlock()

	if !cfg.Enabled || cfg.Paused {
		stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = g.StopListener(stopCtx)
		return g.Status(ctx), nil
	}

	if err := g.Restart(ctx, cfg.Port); err != nil {
		return g.Status(ctx), err
	}
	return g.Status(ctx), nil
}

// RevokePrincipal revokes the token in storage, cancels active externally owned runs,
// and terminates all live MCP sessions for it.
func (g *Gateway) RevokePrincipal(ctx context.Context, principalID string) error {
	if err := g.store.RevokePrincipal(ctx, principalID); err != nil {
		return err
	}
	g.mcpMgr.InvalidatePrincipal(principalID)
	if ids, err := g.store.ActivePrincipalRunIDs(ctx, principalID); err == nil {
		for _, runID := range ids {
			_ = g.svc.CancelRun(ctx, runID)
			_ = g.store.UpdateRunStatus(ctx, runID, "cancelled")
		}
	}
	return nil
}

// Start binds strictly to 127.0.0.1:<port> with no ephemeral fallback.
func (g *Gateway) Start(port int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.draining {
		return control.NewError(control.CodeServiceUnavailable, "external gateway is shutting down", nil)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if g.listener != nil && g.authority == addr {
		return nil
	}
	if g.listener != nil {
		g.stopLocked(context.Background())
	}

	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		g.lastError = "Could not bind " + addr + ": port may already be in use."
		return control.NewError(control.CodeServiceUnavailable, g.lastError, err)
	}

	actualAddr := ln.Addr().String()
	g.listener = ln
	g.authority = actualAddr
	g.lastError = ""

	srv := &http.Server{
		Handler:           g.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No short WriteTimeout so MCP Streamable HTTP SSE streams stay healthy.
	}
	g.server = srv

	go func(s *http.Server, l net.Listener) {
		log.Info().Str("addr", l.Addr().String()).Msg("external control gateway listening")
		if err := s.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn().Err(err).Msg("external control gateway stopped unexpectedly")
			g.setLastError(err.Error())
		}
	}(srv, ln)

	return nil
}

// Restart stops any existing listener and binds to the new port.
func (g *Gateway) Restart(ctx context.Context, port int) error {
	_ = g.StopListener(ctx)
	return g.Start(port)
}

// StopListener closes active MCP sessions and drains the external HTTP listener without
// marking the gateway permanently drained (used for Pause / Disable).
func (g *Gateway) StopListener(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stopLocked(ctx)
}

// Shutdown permanently drains the external gateway before shared backend stores close.
func (g *Gateway) Shutdown(ctx context.Context) error {
	g.mu.Lock()
	g.draining = true
	err := g.stopLocked(ctx)
	g.mu.Unlock()
	return err
}

func (g *Gateway) stopLocked(ctx context.Context) error {
	g.mcpMgr.CloseAll()
	srv := g.server
	ln := g.listener
	g.server = nil
	g.listener = nil
	g.authority = ""
	if srv == nil {
		if ln != nil {
			return ln.Close()
		}
		return nil
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	err := srv.Shutdown(ctx)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Status returns combined persisted settings and live listener runtime state.
func (g *Gateway) Status(ctx context.Context) RuntimeStatus {
	cfg, _ := g.store.GetConfig(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	st := RuntimeStatus{
		Listening:    g.listener != nil,
		ListenAddr:   g.authority,
		LastError:    g.lastError,
		Paused:       cfg.Paused,
		Enabled:      cfg.Enabled,
		Port:         cfg.Port,
		DBGeneration: g.dbGeneration,
		AutoDisabled: g.autoDisabled,
	}
	if g.authority != "" {
		base := "http://" + g.authority
		st.HTTPBaseURL = base + "/api/v1"
		st.MCPEndpoint = base + "/mcp"
		st.OpenAPIURL = base + "/openapi.json"
	}
	return st
}

// Handler returns the complete external HTTP handler (exposed for httptest unit tests).
func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/status", g.handleStatus)
	mux.HandleFunc("GET /api/v1/capabilities", g.handleCapabilities)
	mux.HandleFunc("GET /api/v1/agents", g.handleListAgents)
	mux.HandleFunc("GET /api/v1/agents/{name}", g.handleGetAgent)
	mux.HandleFunc("GET /api/v1/projects", g.handleListProjects)
	mux.HandleFunc("GET /api/v1/settings/pricing", g.handleGetPricing)
	mux.HandleFunc("POST /api/v1/settings/pricing/validate", g.handleValidatePricing)
	mux.HandleFunc("PUT /api/v1/settings/pricing", g.handleUpdatePricing)
	g.registerExtendedRoutes(mux)
	mux.HandleFunc("GET /openapi.json", g.handleOpenAPI)
	mux.Handle("/mcp", g.mcpMgr.HTTPHandler())

	authed := bearerAuthMiddleware(g.store, g.limiter, mux)
	limited := globalRateGuard(g.limiter, authed)
	return hostAndOriginGuard(g.expectedAuthority, g.store, limited)
}

func (g *Gateway) expectedAuthority() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.authority
}

func (g *Gateway) setLastError(msg string) {
	g.mu.Lock()
	g.lastError = msg
	g.mu.Unlock()
}

func (g *Gateway) requirePerm(w http.ResponseWriter, r *http.Request, op, resType, resID string, perm externalaccess.Permission) (*externalaccess.Principal, bool) {
	p := externalaccess.PrincipalFromContext(r.Context())
	if p == nil {
		writeControlError(w, r, control.NewError(control.CodeUnauthenticated, "unauthenticated", nil))
		return nil, false
	}
	if perm != "" && !p.Has(perm) {
		g.audit(r, p, op, resType, resID, "deny", string(control.CodePermissionDenied), 0)
		writeControlError(w, r, control.NewError(control.CodePermissionDenied, "missing required permission: "+string(perm), nil))
		return nil, false
	}
	return p, true
}

func (g *Gateway) audit(r *http.Request, p *externalaccess.Principal, op, resType, resID, decision, code string, dur time.Duration) {
	if g.store == nil {
		return
	}
	ev := externalaccess.AuditEvent{
		Operation:     op,
		Transport:     "http",
		ResourceType:  resType,
		ResourceID:    resID,
		Decision:      decision,
		ResultCode:    code,
		DurationMs:    dur.Milliseconds(),
		CorrelationID: externalaccess.CorrelationIDFromContext(r.Context()),
	}
	if p != nil {
		ev.PrincipalID = p.ID
		ev.PrincipalLabel = p.Label
	}
	_ = g.store.RecordAudit(r.Context(), ev)
}

func (g *Gateway) handleStatus(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "status.read", "system", "", externalaccess.PermStatusRead)
	if !ok {
		return
	}
	st, err := g.svc.Status(r.Context())
	if err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "status.read", "system", "", "error", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	g.audit(r, p, "status.read", "system", "", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "capabilities.read", "principal", "", "")
	if !ok {
		return
	}
	g.audit(r, p, "capabilities.read", "principal", p.ID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{
		"principal_id":   p.ID,
		"label":          p.Label,
		"preset":         p.Preset,
		"grant_revision": p.GrantRevision,
		"permissions":    p.Permissions,
		"grants":         p.Grants,
	})
}

func (g *Gateway) handleListAgents(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "agents.list", "agent", "", externalaccess.PermAgentsRead)
	if !ok {
		return
	}
	list, err := g.svc.ListAgents(r.Context(), p.Grants.Agents)
	if err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "agents.list", "agent", "", "error", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	g.audit(r, p, "agents.list", "agent", "", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{"agents": list})
}

func (g *Gateway) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	name := r.PathValue("name")
	p, ok := g.requirePerm(w, r, "agents.get", "agent", name, externalaccess.PermAgentsRead)
	if !ok {
		return
	}
	detail, err := g.svc.GetAgent(r.Context(), name, p.Grants.Agents)
	if err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "agents.get", "agent", name, "error", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	g.audit(r, p, "agents.get", "agent", name, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, detail)
}

func (g *Gateway) handleListProjects(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "projects.list", "project", "", externalaccess.PermProjectsRead)
	if !ok {
		return
	}
	list, err := g.svc.ListProjects(r.Context(), p.Grants.Projects)
	if err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "projects.list", "project", "", "error", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	g.audit(r, p, "projects.list", "project", "", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{"projects": list})
}

func (g *Gateway) handleGetPricing(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "pricing.get", "settings", "pricing", externalaccess.PermPricingRead)
	if !ok {
		return
	}
	st, err := g.svc.GetPricing(r.Context())
	if err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "pricing.get", "settings", "pricing", "error", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	g.audit(r, p, "pricing.get", "settings", "pricing", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleValidatePricing(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "pricing.validate", "settings", "pricing", externalaccess.PermPricingWrite)
	if !ok {
		return
	}
	var in control.PricingValidationInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	res := g.svc.ValidatePricing(r.Context(), in)
	g.audit(r, p, "pricing.validate", "settings", "pricing", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, res)
}

func (g *Gateway) handleUpdatePricing(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "pricing.update", "settings", "pricing", externalaccess.PermPricingWrite)
	if !ok {
		return
	}
	var in control.PricingUpdateInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.IdempotencyKey == "" {
		in.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if in.IdempotencyKey == "" {
		writeControlError(w, r, control.NewError(control.CodeInvalidRequest, "idempotency_key is required", nil))
		return
	}

	norm, err := json.Marshal(struct {
		ExpectedRevision uint64                    `json:"expected_revision"`
		Rules            []observability.PriceRule `json:"rules"`
	}{ExpectedRevision: in.ExpectedRevision, Rules: in.Rules})
	if err != nil {
		writeControlError(w, r, control.NewError(control.CodeInvalidRequest, "invalid pricing payload", err))
		return
	}
	digest := externalaccess.RequestDigest(norm)
	rec, err := g.store.LookupReceipt(r.Context(), p.ID, "pricing.update", in.IdempotencyKey)
	if err != nil {
		writeControlError(w, r, control.NewError(control.CodeServiceUnavailable, "idempotency lookup failed", err))
		return
	}
	if rec != nil {
		if rec.RequestDigest != digest {
			g.audit(r, p, "pricing.update", "settings", "pricing", "deny", string(control.CodeIdempotencyConflict), time.Since(start))
			writeControlError(w, r, control.NewError(control.CodeIdempotencyConflict, "idempotency_key already used with a different payload", nil))
			return
		}
		g.audit(r, p, "pricing.update", "settings", "pricing", "allow", "replayed", time.Since(start))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rec.ResponseJSON)
		return
	}

	state, err := g.svc.UpdatePricing(r.Context(), in)
	if err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "pricing.update", "settings", "pricing", "error", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	raw, err := json.Marshal(state)
	if err == nil {
		_ = g.store.SaveReceipt(r.Context(), p.ID, "pricing.update", in.IdempotencyKey, digest, raw)
	}
	g.audit(r, p, "pricing.update", "settings", "pricing", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, state)
}

func (g *Gateway) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "openapi.read", "system", "", "")
	if !ok {
		return
	}
	base := "http://127.0.0.1:" + strconv.Itoa(externalaccess.DefaultPort)
	if auth := g.expectedAuthority(); auth != "" {
		base = "http://" + auth
	}
	doc, err := marshalOpenAPI(base)
	if err != nil {
		writeControlError(w, r, control.NewError(control.CodeServiceUnavailable, "failed to render OpenAPI document", err))
		return
	}
	g.audit(r, p, "openapi.read", "system", "", "allow", "ok", 0)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(doc)
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) *control.Error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return control.NewError(control.CodeInvalidRequest, "invalid JSON request body", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return control.NewError(control.CodeInvalidRequest, "request body must contain a single JSON object", nil)
	}
	return nil
}
