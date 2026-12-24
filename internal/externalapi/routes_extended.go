package externalapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"manifold/internal/control"
	"manifold/internal/externalaccess"
)

func (g *Gateway) registerExtendedRoutes(mux *http.ServeMux) {
	// M3 & M4: Constrained durable execution, sessions, clarifications, and approval polling
	mux.HandleFunc("POST /api/v1/runs", g.handleStartRun)
	mux.HandleFunc("GET /api/v1/runs", g.handleListRuns)
	mux.HandleFunc("GET /api/v1/runs/{id}", g.handleGetRun)
	mux.HandleFunc("GET /api/v1/runs/{id}/events", g.handleListRunEvents)
	mux.HandleFunc("POST /api/v1/runs/{id}/wait", g.handleWaitRun)
	mux.HandleFunc("POST /api/v1/runs/{id}/cancel", g.handleCancelRun)
	mux.HandleFunc("POST /api/v1/runs/{id}/clarifications/{request_id}", g.handleAnswerClarification)
	mux.HandleFunc("GET /api/v1/sessions", g.handleListSessions)
	mux.HandleFunc("GET /api/v1/sessions/{id}/messages", g.handleGetSessionMessages)
	mux.HandleFunc("GET /api/v1/approvals/{id}", g.handleGetApproval)

	// M5: Teams & Workflows
	mux.HandleFunc("GET /api/v1/teams", g.handleListTeams)
	mux.HandleFunc("PUT /api/v1/teams", g.handleUpsertTeam)
	mux.HandleFunc("DELETE /api/v1/teams/{name}", g.handleDeleteTeam)
	mux.HandleFunc("GET /api/v1/workflows", g.handleListWorkflows)
	mux.HandleFunc("PUT /api/v1/workflows", g.handleUpsertWorkflow)
	mux.HandleFunc("DELETE /api/v1/workflows/{id}", g.handleDeleteWorkflow)
	mux.HandleFunc("POST /api/v1/workflows/{id}/run", g.handleRunWorkflow)

	// M6: Settings domains, agents CRUD, Pulse schedules, memory/beliefs, project files
	mux.HandleFunc("GET /api/v1/settings/logging", g.handleGetLogging)
	mux.HandleFunc("PUT /api/v1/settings/logging", g.handleUpdateLogging)
	mux.HandleFunc("GET /api/v1/settings/execution", g.handleGetExecution)
	mux.HandleFunc("POST /api/v1/settings/execution/validate", g.handleValidateExecution)
	mux.HandleFunc("PUT /api/v1/settings/execution", g.handleUpdateExecution)
	mux.HandleFunc("GET /api/v1/settings/prompts", g.handleGetPrompts)
	mux.HandleFunc("PUT /api/v1/settings/prompts", g.handleUpdatePrompts)
	mux.HandleFunc("POST /api/v1/settings/prompts/preview", g.handlePreviewPrompt)
	mux.HandleFunc("GET /api/v1/settings/domains/{domain}", g.handleGetDomainSettings)
	mux.HandleFunc("POST /api/v1/settings/rollback", g.handleRollbackSettings)

	mux.HandleFunc("PUT /api/v1/agents", g.handleUpsertAgent)
	mux.HandleFunc("DELETE /api/v1/agents/{name}", g.handleDeleteAgent)

	mux.HandleFunc("GET /api/v1/pulse/tasks", g.handleListPulseTasks)
	mux.HandleFunc("PUT /api/v1/pulse/tasks", g.handleUpsertPulseTask)
	mux.HandleFunc("DELETE /api/v1/pulse/tasks/{id}", g.handleDeletePulseTask)
	mux.HandleFunc("POST /api/v1/pulse/tasks/{id}/trigger", g.handleTriggerPulseTask)

	mux.HandleFunc("GET /api/v1/memory/beliefs", g.handleSearchBeliefs)
	mux.HandleFunc("PUT /api/v1/memory/beliefs", g.handleUpsertBelief)
	mux.HandleFunc("DELETE /api/v1/memory/beliefs/{id}", g.handleDeleteBelief)

	mux.HandleFunc("GET /api/v1/projects/{id}/tree", g.handleListProjectTree)
	mux.HandleFunc("GET /api/v1/projects/{id}/file", g.handleReadProjectFile)
	mux.HandleFunc("POST /api/v1/projects/{id}/undo", g.handleUndoFileChange)
	mux.HandleFunc("POST /api/v1/projects/mount-requests", g.handleRequestProjectMount)

	// M7: Secrets (write-only + destination bindings), MCP servers, decisions, observability, computer-use read-only, relaunch
	mux.HandleFunc("GET /api/v1/secrets", g.handleListSecrets)
	mux.HandleFunc("PUT /api/v1/secrets", g.handleUpsertSecret)
	mux.HandleFunc("DELETE /api/v1/secrets/{name}", g.handleDeleteSecret)
	mux.HandleFunc("POST /api/v1/secrets/bindings", g.handleBindSecretDestination)

	mux.HandleFunc("GET /api/v1/mcp/servers", g.handleListMCPServers)
	mux.HandleFunc("POST /api/v1/mcp/servers/validate-schema", g.handleValidateMCPServerSchema)
	mux.HandleFunc("PUT /api/v1/mcp/servers", g.handleUpsertMCPServer)
	mux.HandleFunc("DELETE /api/v1/mcp/servers/{name}", g.handleDeleteMCPServer)

	mux.HandleFunc("GET /api/v1/decisions/defaults", g.handleDecisionDefaults)
	mux.HandleFunc("POST /api/v1/decisions/run", g.handleRunDecision)

	mux.HandleFunc("GET /api/v1/observability/snapshot", g.handleObservabilitySnapshot)
	mux.HandleFunc("GET /api/v1/settings/computer-use", g.handleComputerUseState)
	mux.HandleFunc("POST /api/v1/admin/relaunch", g.handleRequestRelaunch)
}

func (g *Gateway) handleStartRun(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "runs.start", "run", "", externalaccess.PermRunsCreate)
	if !ok {
		return
	}
	var in control.StartRunInput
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
	if in.SessionID != "" {
		owned, err := g.store.PrincipalOwnsSession(r.Context(), p.ID, in.SessionID)
		if err != nil || !owned {
			writeControlError(w, r, control.NewError(control.CodePermissionDenied, "session_id is not owned by this external token", nil))
			return
		}
	}

	norm, _ := json.Marshal(in)
	digest := externalaccess.RequestDigest(norm)
	if rec, err := g.store.LookupReceipt(r.Context(), p.ID, "runs.start", in.IdempotencyKey); err == nil && rec != nil {
		if rec.RequestDigest != digest {
			g.audit(r, p, "runs.start", "run", "", "deny", string(control.CodeIdempotencyConflict), time.Since(start))
			writeControlError(w, r, control.NewError(control.CodeIdempotencyConflict, "idempotency_key already used with a different payload", nil))
			return
		}
		g.audit(r, p, "runs.start", "run", "", "allow", "replayed", time.Since(start))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rec.ResponseJSON)
		return
	}

	activeCount, err := g.store.ActiveRunCount(r.Context(), p.ID)
	if err == nil && activeCount >= p.Grants.EffectiveMaxConcurrentRuns() {
		g.audit(r, p, "runs.start", "run", "", "deny", string(control.CodeRateLimited), time.Since(start))
		writeControlError(w, r, control.NewError(control.CodeRateLimited, "max_concurrent_runs limit reached for this token", nil))
		return
	}

	grant := control.ExecutionGrant{
		PrincipalID:        p.ID,
		PrincipalLabel:     p.Label,
		GrantRevision:      p.GrantRevision,
		MaxSteps:           p.Grants.EffectiveMaxSteps(),
		AllowDelegation:    p.Grants.AllowDelegation,
		MaxDelegationDepth: p.Grants.EffectiveMaxDelegationDepth(),
	}
	summary, err := g.svc.StartRun(r.Context(), grant, in, p.Grants.Agents, p.Grants.Teams, p.Grants.Projects)
	if err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "runs.start", "run", "", "error", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	_ = g.store.RecordRun(r.Context(), externalaccess.RunOwnership{
		RunID:         summary.RunID,
		PrincipalID:   p.ID,
		PrincipalName: p.Label,
		TargetType:    summary.TargetType,
		TargetName:    summary.TargetName,
		SessionID:     summary.SessionID,
		ProjectID:     summary.ProjectID,
		GrantRevision: p.GrantRevision,
		Permissions:   p.Permissions,
		Grants:        p.Grants,
		Status:        summary.Status,
	})
	if raw, err := json.Marshal(summary); err == nil {
		_ = g.store.SaveReceipt(r.Context(), p.ID, "runs.start", in.IdempotencyKey, digest, raw)
	}
	g.audit(r, p, "runs.start", "run", summary.RunID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusCreated, summary)
}

func (g *Gateway) handleListRuns(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "runs.list", "run", "", externalaccess.PermRunsRead)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := g.store.ListPrincipalRuns(r.Context(), p.ID, limit)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "runs.list", "run", "", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{"runs": runs})
}

func (g *Gateway) handleGetRun(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	runID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "runs.get", "run", runID, externalaccess.PermRunsRead)
	if !ok {
		return
	}
	if _, err := g.store.GetRunOwner(r.Context(), p.ID, runID); err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "runs.get", "run", runID, "deny", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	summary, err := g.svc.GetRun(r.Context(), runID)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	_ = g.store.UpdateRunStatus(r.Context(), runID, summary.Status)
	g.audit(r, p, "runs.get", "run", runID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, summary)
}

func (g *Gateway) handleListRunEvents(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	runID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "runs.events", "run", runID, externalaccess.PermRunsRead)
	if !ok {
		return
	}
	if _, err := g.store.GetRunOwner(r.Context(), p.ID, runID); err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	page, err := g.svc.ListRunEvents(r.Context(), runID, after, limit)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "runs.events", "run", runID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, page)
}

func (g *Gateway) handleWaitRun(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	runID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "runs.wait", "run", runID, externalaccess.PermRunsRead)
	if !ok {
		return
	}
	if _, err := g.store.GetRunOwner(r.Context(), p.ID, runID); err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	var in struct {
		TimeoutSeconds int `json:"timeout_seconds"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeStrictJSON(w, r, &in)
	}
	timeout := 30 * time.Second
	if in.TimeoutSeconds > 0 && in.TimeoutSeconds <= 120 {
		timeout = time.Duration(in.TimeoutSeconds) * time.Second
	}
	summary, err := g.waitRunBounded(r.Context(), runID, timeout, nil)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "runs.wait", "run", runID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, summary)
}

func (g *Gateway) waitRunBounded(ctx context.Context, runID string, timeout time.Duration, onTick func(status string, elapsedSec int)) (control.RunSummary, error) {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	start := time.Now()
	for {
		summary, err := g.svc.GetRun(ctx, runID)
		if err != nil {
			return control.RunSummary{}, err
		}
		_ = g.store.UpdateRunStatus(ctx, runID, summary.Status)
		if isTerminalRunStatus(summary.Status) || time.Now().After(deadline) {
			return summary, nil
		}
		if onTick != nil {
			onTick(summary.Status, int(time.Since(start).Seconds()))
		}
		select {
		case <-ctx.Done():
			return summary, ctx.Err()
		case <-ticker.C:
		}
	}
}

func isTerminalRunStatus(status string) bool {
	switch strings.ToLower(status) {
	case "completed", "failed", "cancelled", "canceled":
		return true
	}
	return false
}

func (g *Gateway) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	runID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "runs.cancel", "run", runID, externalaccess.PermRunsCancel)
	if !ok {
		return
	}
	if _, err := g.store.GetRunOwner(r.Context(), p.ID, runID); err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	if err := g.svc.CancelRun(r.Context(), runID); err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	_ = g.store.UpdateRunStatus(r.Context(), runID, "cancelled")
	g.audit(r, p, "runs.cancel", "run", runID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{"run_id": runID, "status": "cancelled"})
}

func (g *Gateway) handleAnswerClarification(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	runID := r.PathValue("id")
	reqID := r.PathValue("request_id")
	p, ok := g.requirePerm(w, r, "runs.clarification", "input_request", reqID, externalaccess.PermRunsCreate)
	if !ok {
		return
	}
	var in struct {
		Answer    string   `json:"answer"`
		ChoiceIDs []string `json:"choice_ids"`
	}
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if err := g.store.ValidateAndClaimClarification(r.Context(), p.ID, runID, reqID); err != nil {
		ce := control.AsError(err)
		g.audit(r, p, "runs.clarification", "input_request", reqID, "deny", string(ce.Code), time.Since(start))
		writeControlError(w, r, ce)
		return
	}
	if err := g.svc.AnswerClarification(r.Context(), control.ClarificationAnswerInput{
		RunID:     runID,
		RequestID: reqID,
		Answer:    in.Answer,
		ChoiceIDs: in.ChoiceIDs,
	}); err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "runs.clarification", "input_request", reqID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{"answered": true, "request_id": reqID})
}

func (g *Gateway) handleListSessions(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "sessions.list", "session", "", externalaccess.PermSessionsRead)
	if !ok {
		return
	}
	runs, err := g.store.ListPrincipalRuns(r.Context(), p.ID, 100)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	seen := make(map[string]struct{})
	var sessionIDs []string
	for _, run := range runs {
		if run.SessionID != "" {
			if _, dup := seen[run.SessionID]; !dup {
				seen[run.SessionID] = struct{}{}
				sessionIDs = append(sessionIDs, run.SessionID)
			}
		}
	}
	sessions, err := g.svc.ListSessions(r.Context(), sessionIDs)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "sessions.list", "session", "", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (g *Gateway) handleGetSessionMessages(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sessionID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "sessions.messages", "session", sessionID, externalaccess.PermSessionsRead)
	if !ok {
		return
	}
	owned, err := g.store.PrincipalOwnsSession(r.Context(), p.ID, sessionID)
	if err != nil || !owned {
		writeControlError(w, r, control.NewError(control.CodeNotFound, "session not found", nil))
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	msgs, err := g.svc.GetMessages(r.Context(), sessionID, limit)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "sessions.messages", "session", sessionID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, map[string]any{"session_id": sessionID, "messages": msgs})
}

func (g *Gateway) handleGetApproval(w http.ResponseWriter, r *http.Request) {
	approvalID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "approvals.get", "approval", approvalID, "")
	if !ok {
		return
	}
	rec, err := g.store.GetApproval(r.Context(), approvalID, p.ID)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	// Never echo raw secret values back inside polled approval payload.
	sanitized := *rec
	sanitized.PayloadJSON = nil
	writeJSONResponse(w, http.StatusOK, sanitized)
}

// --- M5: Teams & Workflows ---

func (g *Gateway) handleListTeams(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "teams.list", "team", "", externalaccess.PermTeamsRead)
	if !ok {
		return
	}
	list, err := g.svc.ListTeams(r.Context(), p.Grants.Teams)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"teams": list})
}

func (g *Gateway) handleUpsertTeam(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "teams.upsert", "team", "", externalaccess.PermTeamsWrite)
	if !ok {
		return
	}
	var in control.TeamUpsertInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, "team name is required", nil))
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "teams.upsert", "team", in.Name, "Create or update team "+in.Name, 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, ok := g.requirePerm(w, r, "teams.delete", "team", name, externalaccess.PermTeamsWrite)
	if !ok {
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "teams.delete", "team", name, "Delete team "+name, 0, NameTargetPayload{Name: name})
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "workflows.list", "workflow", "", externalaccess.PermWorkflowsRead)
	if !ok {
		return
	}
	list, err := g.svc.ListWorkflows(r.Context(), p.Grants.Workflows)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"workflows": list})
}

func (g *Gateway) handleUpsertWorkflow(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "workflows.upsert", "workflow", "", externalaccess.PermWorkflowsWrite)
	if !ok {
		return
	}
	var in control.WorkflowUpsertInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if strings.TrimSpace(in.ID) == "" {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, "workflow id is required", nil))
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "workflows.upsert", "workflow", in.ID, "Create or update workflow "+in.ID, 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "workflows.delete", "workflow", id, externalaccess.PermWorkflowsWrite)
	if !ok {
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "workflows.delete", "workflow", id, "Delete workflow "+id, 0, NameTargetPayload{Name: id})
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleRunWorkflow(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	wfID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "workflows.run", "workflow", wfID, externalaccess.PermWorkflowsRun)
	if !ok {
		return
	}
	var in control.RunWorkflowInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	in.WorkflowID = wfID
	if in.IdempotencyKey == "" {
		in.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if in.IdempotencyKey == "" {
		writeControlError(w, r, control.NewError(control.CodeInvalidRequest, "idempotency_key is required", nil))
		return
	}
	norm, _ := json.Marshal(in)
	digest := externalaccess.RequestDigest(norm)
	if rec, err := g.store.LookupReceipt(r.Context(), p.ID, "workflows.run", in.IdempotencyKey); err == nil && rec != nil {
		if rec.RequestDigest != digest {
			writeControlError(w, r, control.NewError(control.CodeIdempotencyConflict, "idempotency_key already used with a different payload", nil))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rec.ResponseJSON)
		return
	}
	grant := control.ExecutionGrant{
		PrincipalID:        p.ID,
		PrincipalLabel:     p.Label,
		GrantRevision:      p.GrantRevision,
		MaxSteps:           p.Grants.EffectiveMaxSteps(),
		AllowDelegation:    p.Grants.AllowDelegation,
		MaxDelegationDepth: p.Grants.EffectiveMaxDelegationDepth(),
	}
	res, err := g.svc.RunWorkflow(r.Context(), grant, in, p.Grants.Workflows)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	_ = g.store.RecordRun(r.Context(), externalaccess.RunOwnership{
		RunID:         res.RunID,
		PrincipalID:   p.ID,
		PrincipalName: p.Label,
		TargetType:    "workflow",
		TargetName:    wfID,
		GrantRevision: p.GrantRevision,
		Permissions:   p.Permissions,
		Grants:        p.Grants,
		Status:        res.Status,
	})
	if raw, err := json.Marshal(res); err == nil {
		_ = g.store.SaveReceipt(r.Context(), p.ID, "workflows.run", in.IdempotencyKey, digest, raw)
	}
	g.audit(r, p, "workflows.run", "workflow", wfID, "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusCreated, res)
}

// --- M6: Settings Parity, Agents CRUD, Pulse, Memory, Project Files ---

func (g *Gateway) handleGetLogging(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "logging.get", "settings", "logging", externalaccess.PermLoggingRead)
	if !ok {
		return
	}
	st, err := g.svc.GetLogging(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "logging.get", "settings", "logging", "allow", "ok", 0)
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleUpdateLogging(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "logging.update", "settings", "logging", externalaccess.PermLoggingWrite)
	if !ok {
		return
	}
	var in control.LoggingUpdateInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if in.IdempotencyKey == "" {
		in.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if in.IdempotencyKey == "" {
		writeControlError(w, r, control.NewError(control.CodeInvalidRequest, "idempotency_key is required", nil))
		return
	}
	norm, _ := json.Marshal(struct {
		ExpectedRevision uint64 `json:"expected_revision"`
		Level            string `json:"level"`
	}{in.ExpectedRevision, in.Level})
	digest := externalaccess.RequestDigest(norm)
	if rec, err := g.store.LookupReceipt(r.Context(), p.ID, "logging.update", in.IdempotencyKey); err == nil && rec != nil {
		if rec.RequestDigest != digest {
			writeControlError(w, r, control.NewError(control.CodeIdempotencyConflict, "idempotency_key already used with a different payload", nil))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rec.ResponseJSON)
		return
	}
	st, err := g.svc.UpdateLogging(r.Context(), in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	if raw, err := json.Marshal(st); err == nil {
		_ = g.store.SaveReceipt(r.Context(), p.ID, "logging.update", in.IdempotencyKey, digest, raw)
	}
	g.audit(r, p, "logging.update", "settings", "logging", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleGetExecution(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "execution.get", "settings", "execution", externalaccess.PermExecutionRead); !ok {
		return
	}
	st, err := g.svc.GetExecution(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleValidateExecution(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "execution.validate", "settings", "execution", externalaccess.PermExecutionWrite); !ok {
		return
	}
	var in control.ExecutionSettingsUpdateInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	writeJSONResponse(w, http.StatusOK, g.svc.ValidateExecution(r.Context(), in))
}

func (g *Gateway) handleUpdateExecution(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "execution.update", "settings", "execution", externalaccess.PermExecutionWrite)
	if !ok {
		return
	}
	var in control.ExecutionSettingsUpdateInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if res := g.svc.ValidateExecution(r.Context(), in); !res.Valid {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, res.Error, nil))
		return
	}
	// Execution/sandbox updates always require desktop approval.
	summary := "Update execution settings (sandbox=" + in.Sandbox + ", max_steps=" + strconv.Itoa(in.MaxSteps) + ")"
	resp, err := g.QueueApproval(r.Context(), *p, "execution.update", "settings", "execution", summary, in.ExpectedRevision, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleGetPrompts(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "prompts.get", "settings", "prompts", externalaccess.PermPromptsRead); !ok {
		return
	}
	st, err := g.svc.GetPrompts(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleUpdatePrompts(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "prompts.update", "settings", "prompts", externalaccess.PermPromptsWrite)
	if !ok {
		return
	}
	var in control.PromptsUpdateInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "prompts.update", "settings", "prompts", "Update built-in system/summary prompts", in.ExpectedRevision, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handlePreviewPrompt(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "prompts.preview", "settings", "prompts", externalaccess.PermPromptsRead); !ok {
		return
	}
	var in struct {
		Agent string `json:"agent"`
	}
	_ = decodeStrictJSON(w, r, &in)
	text, err := g.svc.PreviewPrompt(r.Context(), in.Agent)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"agent": in.Agent, "prompt": text})
}

func (g *Gateway) handleGetDomainSettings(w http.ResponseWriter, r *http.Request) {
	domain := r.PathValue("domain")
	if _, ok := g.requirePerm(w, r, "settings.domain.get", "settings", domain, externalaccess.PermSettingsRead); !ok {
		return
	}
	st, err := g.svc.GetDomainSettings(r.Context(), domain)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleRollbackSettings(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "settings.rollback", "settings", "rollback", externalaccess.PermSettingsWrite)
	if !ok {
		return
	}
	var in RollbackApprovalPayload
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "settings.rollback", "settings", "rollback", "Rollback desktop settings to previous revision", in.ExpectedRevision, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleUpsertAgent(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "agents.upsert", "agent", "", externalaccess.PermAgentsWrite)
	if !ok {
		return
	}
	var in control.AgentUpsertInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, "agent name is required", nil))
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "agents.upsert", "agent", in.Name, "Create or update agent "+in.Name, 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, ok := g.requirePerm(w, r, "agents.delete", "agent", name, externalaccess.PermAgentsWrite)
	if !ok {
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "agents.delete", "agent", name, "Delete agent "+name, 0, NameTargetPayload{Name: name})
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleListPulseTasks(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "pulse.list", "pulse", "", externalaccess.PermPulseRead); !ok {
		return
	}
	list, err := g.svc.ListPulseTasks(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"tasks": list})
}

func (g *Gateway) handleUpsertPulseTask(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "pulse.upsert", "pulse", "", externalaccess.PermPulseWrite)
	if !ok {
		return
	}
	var in control.PulseTaskUpsertInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Schedule) == "" {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, "title and schedule are required", nil))
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "pulse.upsert", "pulse", in.Title, "Create or update scheduled Pulse task "+in.Title, 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleDeletePulseTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "pulse.delete", "pulse", id, externalaccess.PermPulseWrite)
	if !ok {
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "pulse.delete", "pulse", id, "Delete scheduled Pulse task "+id, 0, NameTargetPayload{Name: id})
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleTriggerPulseTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "pulse.trigger", "pulse", id, externalaccess.PermPulseWrite)
	if !ok {
		return
	}
	res, err := g.svc.TriggerPulseTask(r.Context(), id)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "pulse.trigger", "pulse", id, "allow", "ok", 0)
	writeJSONResponse(w, http.StatusCreated, res)
}

func (g *Gateway) handleSearchBeliefs(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "memory.search", "memory", "", externalaccess.PermMemoryRead); !ok {
		return
	}
	q := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := g.svc.SearchBeliefs(r.Context(), q, limit)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"beliefs": list})
}

func (g *Gateway) handleUpsertBelief(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "memory.upsert", "memory", "", externalaccess.PermMemoryWrite)
	if !ok {
		return
	}
	var in struct {
		Key     string `json:"key"`
		Content string `json:"content"`
	}
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	res, err := g.svc.UpsertBelief(r.Context(), in.Key, in.Content)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "memory.upsert", "memory", res.ID, "allow", "ok", 0)
	writeJSONResponse(w, http.StatusOK, res)
}

func (g *Gateway) handleDeleteBelief(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "memory.delete", "memory", id, externalaccess.PermMemoryWrite)
	if !ok {
		return
	}
	if err := g.svc.DeleteBelief(r.Context(), id); err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "memory.delete", "memory", id, "allow", "ok", 0)
	writeJSONResponse(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (g *Gateway) handleListProjectTree(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "files.list", "project", projectID, externalaccess.PermFilesRead)
	if !ok {
		return
	}
	entries, err := g.svc.ListProjectTree(r.Context(), projectID, r.URL.Query().Get("path"), p.Grants.Projects)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"project_id": projectID, "entries": entries})
}

func (g *Gateway) handleReadProjectFile(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "files.read", "project", projectID, externalaccess.PermFilesRead)
	if !ok {
		return
	}
	file, err := g.svc.ReadProjectFile(r.Context(), projectID, r.URL.Query().Get("path"), p.Grants.Projects)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, file)
}

func (g *Gateway) handleUndoFileChange(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	p, ok := g.requirePerm(w, r, "files.undo", "project", projectID, externalaccess.PermFilesWrite)
	if !ok {
		return
	}
	var in control.FileUndoInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	in.ProjectID = projectID
	res, err := g.svc.UndoFileChange(r.Context(), in, p.Grants.Projects)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "files.undo", "project", projectID, "allow", "ok", 0)
	writeJSONResponse(w, http.StatusOK, res)
}

func (g *Gateway) handleRequestProjectMount(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "projects.mount", "project", "", externalaccess.PermProjectsMount)
	if !ok {
		return
	}
	var in control.ProjectMountRequestInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.RootPath) == "" {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, "name and root_path are required", nil))
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "projects.mount", "project", in.Name, "Mount host folder "+in.RootPath+" as project "+in.Name, 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

// --- M7: Secrets, MCP Servers, Decisions, Observability, Computer Use, Relaunch ---

func (g *Gateway) handleListSecrets(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "secrets.list", "secret", "", externalaccess.PermSecretsReadMeta); !ok {
		return
	}
	list, err := g.svc.ListSecrets(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	bindings, _ := g.store.ListSecretBindings(r.Context())
	writeJSONResponse(w, http.StatusOK, map[string]any{"secrets": list, "bindings": bindings})
}

func (g *Gateway) handleUpsertSecret(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "secrets.upsert", "secret", "", externalaccess.PermSecretsWrite)
	if !ok {
		return
	}
	var in control.SecretUpsertInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" || in.Value == "" {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, "name and non-empty value are required", nil))
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "secrets.upsert", "secret", in.Name, "Create or rotate named secret "+in.Name+" (value hidden)", 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, ok := g.requirePerm(w, r, "secrets.delete", "secret", name, externalaccess.PermSecretsWrite)
	if !ok {
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "secrets.delete", "secret", name, "Delete named secret "+name, 0, NameTargetPayload{Name: name})
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleBindSecretDestination(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "secrets.bind", "secret", "", externalaccess.PermSecretsBind)
	if !ok {
		return
	}
	var in SecretBindApprovalPayload
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	origin, err := externalaccess.CanonicalOrigin(in.AllowedOrigin)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	in.AllowedOrigin = origin
	summary := "Authorize sending secret " + in.SecretName + " to " + origin + " (" + in.Purpose + ")"
	resp, err := g.QueueApproval(r.Context(), *p, "secrets.bind", "secret", in.SecretName, summary, 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "mcp.list", "mcp_server", "", externalaccess.PermMCPRead); !ok {
		return
	}
	list, err := g.svc.ListMCPServers(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"servers": list})
}

func (g *Gateway) handleValidateMCPServerSchema(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "mcp.validate_schema", "mcp_server", "", externalaccess.PermMCPManage); !ok {
		return
	}
	var in control.MCPServerUpsertInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	cfg, _ := g.store.GetConfig(r.Context())
	if err := externalaccess.ValidateNotSelfMCP(in.URL, in.Command, in.Args, cfg.Port); err != nil {
		writeJSONResponse(w, http.StatusOK, control.MCPServerSchemaValidation{Valid: false, Error: err.Error()})
		return
	}
	writeJSONResponse(w, http.StatusOK, g.svc.ValidateMCPServerSchema(r.Context(), in))
}

func (g *Gateway) handleUpsertMCPServer(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "mcp.upsert", "mcp_server", "", externalaccess.PermMCPManage)
	if !ok {
		return
	}
	var in control.MCPServerUpsertInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	cfg, _ := g.store.GetConfig(r.Context())
	if err := externalaccess.ValidateNotSelfMCP(in.URL, in.Command, in.Args, cfg.Port); err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	if res := g.svc.ValidateMCPServerSchema(r.Context(), in); !res.Valid {
		writeControlError(w, r, control.NewError(control.CodeValidationFailed, res.Error, nil))
		return
	}
	summary := "Configure upstream MCP server " + in.Name
	if in.Command != "" {
		summary += " (local command: " + in.Command + ")"
	}
	resp, err := g.QueueApproval(r.Context(), *p, "mcp.upsert", "mcp_server", in.Name, summary, 0, in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	p, ok := g.requirePerm(w, r, "mcp.delete", "mcp_server", name, externalaccess.PermMCPManage)
	if !ok {
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "mcp.delete", "mcp_server", name, "Delete upstream MCP server "+name, 0, NameTargetPayload{Name: name})
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}

func (g *Gateway) handleDecisionDefaults(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "decisions.defaults", "decision", "", externalaccess.PermDecisionsRead); !ok {
		return
	}
	res, err := g.svc.DecisionDefaults(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, res)
}

func (g *Gateway) handleRunDecision(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := g.requirePerm(w, r, "decisions.run", "decision", "", externalaccess.PermDecisionsRun)
	if !ok {
		return
	}
	var in control.DecisionRunInput
	if err := decodeStrictJSON(w, r, &in); err != nil {
		writeControlError(w, r, err)
		return
	}
	// Enforce destination binding whenever an external caller specifies BOTH endpoint and api_key_secret.
	if strings.TrimSpace(in.Endpoint) != "" && strings.TrimSpace(in.APIKeySecret) != "" {
		origin, err := externalaccess.CanonicalOrigin(in.Endpoint)
		if err != nil {
			writeControlError(w, r, control.AsError(err))
			return
		}
		approved, err := g.store.IsSecretDestinationApproved(r.Context(), in.APIKeySecret, "decisions", origin)
		if err != nil || !approved {
			g.audit(r, p, "decisions.run", "secret", in.APIKeySecret, "deny", string(control.CodePermissionDenied), time.Since(start))
			writeControlError(w, r, control.NewError(control.CodePermissionDenied, "secret "+in.APIKeySecret+" is not bound to destination "+origin+"; request a secret binding first", nil))
			return
		}
	}
	res, err := g.svc.RunDecision(r.Context(), in)
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	g.audit(r, p, "decisions.run", "decision", "", "allow", "ok", time.Since(start))
	writeJSONResponse(w, http.StatusOK, res)
}

func (g *Gateway) handleObservabilitySnapshot(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "observability.snapshot", "observability", "", externalaccess.PermObservabilityRead); !ok {
		return
	}
	snap, err := g.svc.ObservabilitySnapshot(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, snap)
}

func (g *Gateway) handleComputerUseState(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.requirePerm(w, r, "computer_use.get", "settings", "computer_use", externalaccess.PermComputerUseRead); !ok {
		return
	}
	st, err := g.svc.ComputerUseState(r.Context())
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusOK, st)
}

func (g *Gateway) handleRequestRelaunch(w http.ResponseWriter, r *http.Request) {
	p, ok := g.requirePerm(w, r, "relaunch.request", "system", "relaunch", externalaccess.PermRelaunchRequest)
	if !ok {
		return
	}
	resp, err := g.QueueApproval(r.Context(), *p, "relaunch.request", "system", "relaunch", "Relaunch Manifold Desktop", 0, map[string]any{})
	if err != nil {
		writeControlError(w, r, control.AsError(err))
		return
	}
	writeJSONResponse(w, http.StatusAccepted, resp)
}
