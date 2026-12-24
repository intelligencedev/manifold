package agentd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/prompts"
	"manifold/internal/agentd/runindex"
	"manifold/internal/computeruse"
	"manifold/internal/control"
	"manifold/internal/durable"
	"manifold/internal/externalaccess"
	"manifold/internal/fleet"
	persist "manifold/internal/persistence"
	"manifold/internal/profile"
	"manifold/internal/warpp"
)

const maxExternalFileReadBytes = 256 << 10

func (ad appControlAdapter) ownExternalPort() int {
	if ad.app != nil && ad.app.externalGateway != nil {
		st := ad.app.externalGateway.Status(context.Background())
		if st.Port > 0 {
			return st.Port
		}
	}
	return externalaccess.DefaultPort
}

// --- M3 & M4: RunManager ---

func (ad appControlAdapter) StartRun(ctx context.Context, grant control.ExecutionGrant, in control.StartRunInput) (control.RunSummary, error) {
	if ad.app == nil || !ad.app.durableChatAvailable() {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "durable run backend unavailable", nil)
	}
	uid := systemUserID
	sessionID := strings.TrimSpace(in.SessionID)
	if sessionID == "" {
		if ad.app.chatStore != nil {
			title := "External: " + strings.TrimSpace(in.TargetName)
			if grant.PrincipalLabel != "" {
				title = fmt.Sprintf("External (%s): %s", grant.PrincipalLabel, strings.TrimSpace(in.TargetName))
			}
			sess, err := ad.app.chatStore.CreateSession(ctx, &uid, title)
			if err != nil {
				return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "could not create external run session", err)
			}
			sessionID = sess.ID
		} else {
			sessionID = "ext-" + uuid.NewString()
		}
	}
	if ad.app.chatStore != nil && strings.TrimSpace(in.ProjectID) != "" {
		_, _ = ad.app.chatStore.SetSessionProject(ctx, &uid, sessionID, strings.TrimSpace(in.ProjectID))
	}

	req := chatRunRequest{
		DesktopLocal: false, // External runs are NEVER desktop-local and NEVER receive computer-use tickets.
		Prompt:       strings.TrimSpace(in.Prompt),
		SessionID:    sessionID,
		ProjectID:    strings.TrimSpace(in.ProjectID),
	}
	ad.app.ensureChatRunMessageIDs(&req)
	target := chatDispatchTarget{}
	if in.TargetType == "team" {
		target.TeamName = strings.TrimSpace(in.TargetName)
	} else {
		target.AgentName = strings.TrimSpace(in.TargetName)
	}

	task, err := ad.app.spawnDurableChatRun(ctx, durableChatSpawnRequest{
		Request:  req,
		Target:   target,
		Endpoint: "/api/v1/runs",
		Owner:    systemUserID,
		UserID:   &uid,
	})
	if err != nil {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "could not start durable run", err)
	}
	return control.RunSummary{
		RunID:      task.ID,
		SessionID:  sessionID,
		ProjectID:  req.ProjectID,
		TargetType: in.TargetType,
		TargetName: in.TargetName,
		Status:     string(task.Status),
		CreatedAt:  task.CreatedAt,
	}, nil
}

func (ad appControlAdapter) GetRun(ctx context.Context, runID string) (control.RunSummary, error) {
	if ad.app == nil || ad.app.durableStore == nil {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "durable store unavailable", nil)
	}
	task, found, err := ad.app.durableStore.GetTask(ctx, systemUserID, runID)
	if err != nil {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "could not read run", err)
	}
	if !found {
		return control.RunSummary{}, control.NewError(control.CodeNotFound, "run not found", nil)
	}
	out := control.RunSummary{
		RunID:     task.ID,
		Status:    string(task.Status),
		Error:     task.Error,
		CreatedAt: task.CreatedAt,
	}
	if !task.UpdatedAt.IsZero() {
		u := task.UpdatedAt
		out.UpdatedAt = &u
	}
	if len(task.Result) > 0 {
		var parsed map[string]any
		if json.Unmarshal(task.Result, &parsed) == nil {
			if txt, ok := parsed["result"].(string); ok {
				out.Result = txt
			} else if txt, ok := parsed["output"].(string); ok {
				out.Result = txt
			}
		}
		if out.Result == "" {
			out.Result = string(task.Result)
		}
	}
	if task.Params != nil {
		if sid, ok := task.Params["session_id"].(string); ok {
			out.SessionID = sid
		}
		if pid, ok := task.Params["project_id"].(string); ok {
			out.ProjectID = pid
		}
	}
	return out, nil
}

func (ad appControlAdapter) ListRunEvents(ctx context.Context, runID string, afterSeq int64, limit int) (control.RunEventPage, error) {
	if ad.app == nil || ad.app.durableClient == nil {
		return control.RunEventPage{}, control.NewError(control.CodeServiceUnavailable, "durable store unavailable", nil)
	}
	events, _, found, err := ad.app.durableClient.ListEvents(ctx, systemUserID, runID, afterSeq)
	if err != nil {
		return control.RunEventPage{}, control.NewError(control.CodeServiceUnavailable, "could not list run events", err)
	}
	if !found {
		return control.RunEventPage{}, control.NewError(control.CodeNotFound, "run not found", nil)
	}
	hasMore := false
	if limit > 0 && len(events) > limit {
		events = events[:limit]
		hasMore = true
	}
	projected := make([]control.RunEvent, 0, len(events))
	var nextSeq int64 = afterSeq
	for _, ev := range events {
		if ev.Sequence > nextSeq {
			nextSeq = ev.Sequence
		}
		evType := ev.Name
		summary := ""
		if ev.Payload != nil {
			if t, ok := ev.Payload["type"].(string); ok && t != "" {
				evType = t
			}
			for _, key := range []string{"question", "summary", "status", "error", "message"} {
				if s, ok := ev.Payload[key].(string); ok && strings.TrimSpace(s) != "" {
					summary = s
					break
				}
			}
		}
		projected = append(projected, control.RunEvent{
			Sequence:  ev.Sequence,
			Type:      evType,
			Summary:   summary,
			CreatedAt: ev.OccurredAt,
		})
	}
	return control.RunEventPage{
		RunID:        runID,
		Events:       projected,
		NextSequence: nextSeq,
		HasMore:      hasMore,
	}, nil
}

func (ad appControlAdapter) CancelRun(ctx context.Context, runID string) error {
	if ad.app == nil || ad.app.durableStore == nil {
		return control.NewError(control.CodeServiceUnavailable, "durable store unavailable", nil)
	}
	if err := ad.app.cancelDurableTask(ctx, systemUserID, runID); err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not cancel run", err)
	}
	return nil
}

func (ad appControlAdapter) AnswerClarification(ctx context.Context, runID, requestID, answer string, choiceIDs []string) error {
	if ad.app == nil || ad.app.durableClient == nil {
		return control.NewError(control.CodeServiceUnavailable, "durable client unavailable", nil)
	}
	payload := map[string]any{
		"request_id":   strings.TrimSpace(requestID),
		"answer":       strings.TrimSpace(answer),
		"choice_ids":   choiceIDs,
		"responded_at": time.Now().UTC(),
	}
	if _, err := ad.app.durableClient.EmitEvent(ctx, systemUserID, durableChatQueue, durableChatInputAnswerEvent(requestID), payload); err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not deliver clarification answer", err)
	}
	if ad.app.fleetBus != nil {
		ad.app.fleetBus.Publish(fleet.Event{
			Kind:   fleet.EventInputAnswered,
			RunID:  runID,
			UserID: systemUserID,
			Data: map[string]any{
				"request_id": strings.TrimSpace(requestID),
				"answer":     strings.TrimSpace(answer),
				"choice_ids": choiceIDs,
			},
		})
	}
	return nil
}

// --- M3 & M4: SessionReader ---

func (ad appControlAdapter) ListSessions(ctx context.Context, sessionIDs []string) ([]control.SessionSummary, error) {
	if ad.app == nil || ad.app.chatStore == nil {
		return []control.SessionSummary{}, nil
	}
	uid := systemUserID
	out := make([]control.SessionSummary, 0, len(sessionIDs))
	for _, id := range sessionIDs {
		sess, err := ad.app.chatStore.GetSession(ctx, &uid, id)
		if err != nil {
			continue
		}
		out = append(out, control.SessionSummary{
			ID:        sess.ID,
			Name:      sess.Name,
			ProjectID: sess.ProjectID,
			UpdatedAt: sess.UpdatedAt,
		})
	}
	return out, nil
}

func (ad appControlAdapter) GetMessages(ctx context.Context, sessionID string, limit int) ([]control.SessionMessage, error) {
	if ad.app == nil || ad.app.chatStore == nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "chat store unavailable", nil)
	}
	uid := systemUserID
	msgs, err := ad.app.chatStore.ListMessages(ctx, &uid, sessionID, limit)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not load session messages", err)
	}
	out := make([]control.SessionMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, control.SessionMessage{
			ID:        m.ID,
			Role:      m.Role,
			Content:   m.Content,
			CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

// --- M5: TeamManager ---

func (ad appControlAdapter) ListTeams(ctx context.Context) ([]control.TeamSummary, error) {
	if ad.app == nil || ad.app.teamStore == nil {
		return []control.TeamSummary{}, nil
	}
	teams, err := ad.app.listTeamsForUser(ctx, systemUserID)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not list teams", err)
	}
	out := make([]control.TeamSummary, 0, len(teams))
	for _, t := range teams {
		members := t.Members
		if members == nil {
			members = []string{}
		}
		out = append(out, control.TeamSummary{
			Name:        t.Name,
			Description: t.Description,
			Members:     members,
		})
	}
	return out, nil
}

func (ad appControlAdapter) UpsertTeam(ctx context.Context, in control.TeamUpsertInput) (control.TeamSummary, error) {
	if ad.app == nil || ad.app.teamStore == nil {
		return control.TeamSummary{}, control.NewError(control.CodeServiceUnavailable, "team store unavailable", nil)
	}
	team := persist.AgentTeam{
		UserID:      systemUserID,
		Name:        strings.TrimSpace(in.Name),
		Description: strings.TrimSpace(in.Description),
		Members:     in.Members,
	}
	saved, err := ad.app.teamStore.Upsert(ctx, systemUserID, team)
	if err != nil {
		return control.TeamSummary{}, control.NewError(control.CodeValidationFailed, "could not save team", err)
	}
	members := saved.Members
	if members == nil {
		members = []string{}
	}
	return control.TeamSummary{
		Name:        saved.Name,
		Description: saved.Description,
		Members:     members,
	}, nil
}

func (ad appControlAdapter) DeleteTeam(ctx context.Context, name string) error {
	if ad.app == nil || ad.app.teamStore == nil {
		return control.NewError(control.CodeServiceUnavailable, "team store unavailable", nil)
	}
	if err := ad.app.deleteTeamForUser(ctx, systemUserID, name); err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not delete team", err)
	}
	return nil
}

// --- M5: WorkflowManager ---

func (ad appControlAdapter) ListWorkflows(ctx context.Context) ([]control.WorkflowSummary, error) {
	if ad.app == nil || ad.app.warppState() == nil {
		return []control.WorkflowSummary{}, nil
	}
	items, err := ad.app.warppState().ListWorkflowSummaries(ctx, systemUserID)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not list workflows", err)
	}
	out := make([]control.WorkflowSummary, 0, len(items))
	for _, w := range items {
		out = append(out, control.WorkflowSummary{
			ID:          w.ID,
			Intent:      w.Name,
			Description: w.Description,
		})
	}
	return out, nil
}

func (ad appControlAdapter) UpsertWorkflow(ctx context.Context, in control.WorkflowUpsertInput) (control.WorkflowSummary, error) {
	if ad.app == nil || ad.app.warppState() == nil {
		return control.WorkflowSummary{}, control.NewError(control.CodeServiceUnavailable, "workflow service unavailable", nil)
	}
	var doc warpp.Document
	if err := json.Unmarshal(in.Definition, &doc); err != nil {
		return control.WorkflowSummary{}, control.NewError(control.CodeValidationFailed, "invalid workflow JSON document", err)
	}
	if strings.TrimSpace(doc.ID) == "" {
		doc.ID = strings.TrimSpace(in.ID)
	}
	diags := warpp.Validate(doc, ad.app.warppResolver(ctx, systemUserID))
	diags = append(diags, ad.app.checkSubflowCycles(ctx, systemUserID, doc)...)
	if warpp.HasErrors(diags) {
		return control.WorkflowSummary{}, control.NewError(control.CodeValidationFailed, "workflow validation failed", nil)
	}
	saved, _, err := ad.app.warppState().UpsertWorkflow(ctx, systemUserID, doc, warpp.Canvas{})
	if err != nil {
		return control.WorkflowSummary{}, control.NewError(control.CodeServiceUnavailable, "could not save workflow", err)
	}
	ad.app.syncPublishedWorkflowTools(ctx)
	return control.WorkflowSummary{
		ID:          saved.Document.ID,
		Intent:      saved.Document.Name,
		Description: saved.Document.Description,
		StepCount:   len(saved.Document.Nodes),
	}, nil
}

func (ad appControlAdapter) DeleteWorkflow(ctx context.Context, id string) error {
	if ad.app == nil || ad.app.warppState() == nil {
		return control.NewError(control.CodeServiceUnavailable, "workflow service unavailable", nil)
	}
	deleted, err := ad.app.warppState().DeleteWorkflow(ctx, systemUserID, id)
	if err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not delete workflow", err)
	}
	if !deleted {
		return control.NewError(control.CodeNotFound, "workflow not found", nil)
	}
	ad.app.syncPublishedWorkflowTools(ctx)
	return nil
}

func (ad appControlAdapter) RunWorkflow(ctx context.Context, _ control.ExecutionGrant, in control.RunWorkflowInput) (control.RunSummary, error) {
	if ad.app == nil || ad.app.warppState() == nil {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "workflow service unavailable", nil)
	}
	doc, _, found, err := ad.app.warppState().GetWorkflow(ctx, systemUserID, in.WorkflowID)
	if err != nil {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "could not load workflow", err)
	}
	if !found {
		return control.RunSummary{}, control.NewError(control.CodeNotFound, "workflow not found", nil)
	}
	diags := warpp.Validate(doc, ad.app.warppResolver(ctx, systemUserID))
	if warpp.HasErrors(diags) {
		return control.RunSummary{}, control.NewError(control.CodeValidationFailed, "workflow has validation errors", nil)
	}
	if ad.app.durableClient != nil {
		spawn, err := ad.app.durableClient.Spawn(ctx, durable.SpawnRequest{
			Queue:          warppDurableQueue,
			Name:           warppDurableRunTaskName,
			UserID:         systemUserID,
			IdempotencyKey: in.IdempotencyKey,
			Params: map[string]any{
				"workflow_id": doc.ID,
				"input":       cloneMap(in.Input),
				"project_id":  strings.TrimSpace(doc.ProjectID),
			},
			Headers:     map[string]any{runindex.TitleHeader: doc.Name},
			RetryPolicy: durable.RetryPolicy{MaxAttempts: 3, Backoff: "exponential", BaseDelaySeconds: 1, MaxDelaySeconds: 30},
		})
		if err != nil {
			return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "could not spawn workflow run", err)
		}
		_ = ad.app.warppState().CreateRunWithID(systemUserID, doc.ID, spawn.TaskID, in.Input)
		return control.RunSummary{
			RunID:      spawn.TaskID,
			ProjectID:  doc.ProjectID,
			TargetType: "workflow",
			TargetName: doc.ID,
			Status:     string(durable.TaskStatusQueued),
			CreatedAt:  time.Now().UTC(),
		}, nil
	}
	runID := ad.app.startLocalWorkflow(ctx, systemUserID, doc, in.Input)
	if runID == "" {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "workflow runner is stopping", nil)
	}
	return control.RunSummary{
		RunID:      runID,
		ProjectID:  doc.ProjectID,
		TargetType: "workflow",
		TargetName: doc.ID,
		Status:     warpp.StatusRunning,
		CreatedAt:  time.Now().UTC(),
	}, nil
}

// --- M6: PulseManager ---

func (ad appControlAdapter) ListTasks(ctx context.Context) ([]control.PulseTaskSummary, error) {
	if ad.app == nil {
		return []control.PulseTaskSummary{}, nil
	}
	items, err := ad.app.pulseTaskResponses(ctx)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not list pulse tasks", err)
	}
	out := make([]control.PulseTaskSummary, 0, len(items))
	for _, t := range items {
		out = append(out, control.PulseTaskSummary{
			ID:            t.ID,
			Title:         t.Title,
			Schedule:      t.ScheduleLabel,
			Enabled:       t.Enabled,
			Agent:         t.RouteTarget,
			LastRunID:     t.LastRunID,
			LastRunStatus: t.LastRunStatus,
		})
	}
	return out, nil
}

func (ad appControlAdapter) UpsertTask(ctx context.Context, in control.PulseTaskUpsertInput) (control.PulseTaskSummary, error) {
	if ad.app == nil || ad.app.pulseRuntime == nil {
		return control.PulseTaskSummary{}, control.NewError(control.CodeServiceUnavailable, "pulse runtime unavailable", nil)
	}
	enabled := in.Enabled
	req := pulseTaskUpsertRequest{
		RouteTarget: strings.TrimSpace(in.Agent),
		Title:       strings.TrimSpace(in.Title),
		Prompt:      strings.TrimSpace(in.Prompt),
		Enabled:     &enabled,
	}
	sched := strings.TrimSpace(in.Schedule)
	if sec, err := strconv.Atoi(sched); err == nil && sec > 0 {
		req.ScheduleType = "interval"
		req.IntervalSeconds = sec
	} else if strings.Contains(sched, ":") && len(sched) <= 8 {
		req.ScheduleType = "daily"
		req.SpecificTime = sched
	} else {
		req.ScheduleType = "interval"
		req.IntervalSeconds = 3600
	}
	saved, err := ad.app.upsertPulseTask(ctx, strings.TrimSpace(in.ID), req)
	if err != nil {
		return control.PulseTaskSummary{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	return control.PulseTaskSummary{
		ID:            saved.ID,
		Title:         saved.Title,
		Schedule:      saved.ScheduleLabel,
		Enabled:       saved.Enabled,
		Agent:         saved.RouteTarget,
		LastRunID:     saved.LastRunID,
		LastRunStatus: saved.LastRunStatus,
	}, nil
}

func (ad appControlAdapter) DeleteTask(ctx context.Context, id string) error {
	if ad.app == nil || ad.app.pulseRuntime == nil {
		return control.NewError(control.CodeServiceUnavailable, "pulse runtime unavailable", nil)
	}
	if err := ad.app.deletePulseTask(ctx, id); err != nil {
		return control.NewError(control.CodeServiceUnavailable, err.Error(), err)
	}
	return nil
}

func (ad appControlAdapter) TriggerTask(ctx context.Context, id string) (control.RunSummary, error) {
	if ad.app == nil || ad.app.pulseRuntime == nil {
		return control.RunSummary{}, control.NewError(control.CodeServiceUnavailable, "pulse runtime unavailable", nil)
	}
	res, err := ad.app.forcePulseTaskRunNow(ctx, id, "")
	if err != nil {
		return control.RunSummary{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	runID := res.ActiveRunID
	if runID == "" {
		runID = res.LastRunID
	}
	status := res.ActiveRunStatus
	if status == "" {
		status = "queued"
	}
	return control.RunSummary{
		RunID:      runID,
		TargetType: "pulse",
		TargetName: res.Title,
		Status:     status,
		CreatedAt:  time.Now().UTC(),
	}, nil
}

// --- M6: MemoryManager (Beliefs) ---

func (ad appControlAdapter) SearchBeliefs(ctx context.Context, query string, limit int) ([]control.BeliefSummary, error) {
	if ad.app == nil || ad.app.mgr == nil || ad.app.mgr.Belief == nil {
		return []control.BeliefSummary{}, nil
	}
	results, err := ad.app.mgr.Belief.SearchBeliefs(ctx, belief.SearchQuery{
		TenantID: systemUserID,
		Query:    strings.TrimSpace(query),
		Statuses: []belief.BeliefStatus{belief.BeliefStatusActive},
		Limit:    limit,
	})
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not search beliefs", err)
	}
	out := make([]control.BeliefSummary, 0, len(results))
	for _, r := range results {
		key := r.Belief.ID
		if r.Belief.Metadata != nil {
			if k, ok := r.Belief.Metadata["key"].(string); ok && k != "" {
				key = k
			}
		}
		out = append(out, control.BeliefSummary{
			ID:         r.Belief.ID,
			Key:        key,
			Content:    r.Belief.Statement,
			Confidence: r.Belief.Confidence,
			UpdatedAt:  r.Belief.UpdatedAt,
		})
	}
	return out, nil
}

func (ad appControlAdapter) UpsertBelief(ctx context.Context, key, content string) (control.BeliefSummary, error) {
	if ad.app == nil || ad.app.mgr == nil || ad.app.mgr.Belief == nil {
		return control.BeliefSummary{}, control.NewError(control.CodeServiceUnavailable, "belief store unavailable", nil)
	}
	scope, err := ad.app.mgr.Belief.EnsureScope(ctx, belief.Scope{
		ID:       "user:0",
		TenantID: systemUserID,
		Kind:     belief.ScopeKindUser,
		Path:     "user/0",
		Label:    "Default User",
	})
	if err != nil {
		return control.BeliefSummary{}, control.NewError(control.CodeServiceUnavailable, "could not resolve belief scope", err)
	}
	now := time.Now().UTC()
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	item := belief.Belief{
		ID:            uuid.NewSHA1(uuid.NameSpaceOID, []byte("external-belief:"+strings.TrimSpace(key))).String(),
		TenantID:      systemUserID,
		ScopeID:       scope.ID,
		Statement:     strings.TrimSpace(content),
		StatementHash: hex.EncodeToString(sum[:]),
		Kind:          belief.BeliefKindFact,
		Enforcement:   belief.EnforcementPrompt,
		ReviewState:   belief.ReviewStateOperatorApproved,
		Confidence:    0.85,
		Status:        belief.BeliefStatusActive,
		Metadata:      map[string]any{"key": strings.TrimSpace(key), "source": "external_control"},
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	saved, err := ad.app.mgr.Belief.UpsertBelief(ctx, item)
	if err != nil {
		return control.BeliefSummary{}, control.NewError(control.CodeServiceUnavailable, "could not save belief", err)
	}
	return control.BeliefSummary{
		ID:         saved.ID,
		Key:        strings.TrimSpace(key),
		Content:    saved.Statement,
		Confidence: saved.Confidence,
		UpdatedAt:  saved.UpdatedAt,
	}, nil
}

func (ad appControlAdapter) DeleteBelief(ctx context.Context, id string) error {
	if ad.app == nil || ad.app.mgr == nil || ad.app.mgr.Belief == nil {
		return control.NewError(control.CodeServiceUnavailable, "belief store unavailable", nil)
	}
	item, found, err := ad.app.mgr.Belief.GetBelief(ctx, systemUserID, id)
	if err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not read belief", err)
	}
	if !found {
		return control.NewError(control.CodeNotFound, "belief not found", nil)
	}
	item.Status = belief.BeliefStatusRetracted
	item.UpdatedAt = time.Now().UTC()
	if _, err := ad.app.mgr.Belief.UpsertBelief(ctx, item); err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not retract belief", err)
	}
	return nil
}

// --- M6: ProjectFileManager ---

func (ad appControlAdapter) ListTree(ctx context.Context, projectID, relPath string) ([]control.ProjectFileEntry, error) {
	if ad.app == nil || ad.app.projectsService == nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "project service unavailable", nil)
	}
	entries, err := ad.app.projectsService.ListTree(ctx, systemUserID, projectID, relPath)
	if err != nil {
		return nil, control.NewError(control.CodeNotFound, "could not list project directory", err)
	}
	out := make([]control.ProjectFileEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, control.ProjectFileEntry{
			Path: e.Path,
			Name: e.Name,
			Type: e.Type,
			Size: e.Size,
		})
	}
	return out, nil
}

func (ad appControlAdapter) ReadFile(ctx context.Context, projectID, relPath string) (control.ProjectFileContent, error) {
	if ad.app == nil || ad.app.projectsService == nil {
		return control.ProjectFileContent{}, control.NewError(control.CodeServiceUnavailable, "project service unavailable", nil)
	}
	rc, err := ad.app.projectsService.ReadFile(ctx, systemUserID, projectID, relPath)
	if err != nil {
		return control.ProjectFileContent{}, control.NewError(control.CodeNotFound, "project file not found", err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxExternalFileReadBytes+1))
	if err != nil {
		return control.ProjectFileContent{}, control.NewError(control.CodeServiceUnavailable, "could not read project file", err)
	}
	truncated := false
	if len(data) > maxExternalFileReadBytes {
		data = data[:maxExternalFileReadBytes]
		truncated = true
	}
	if !utf8.Valid(data) {
		return control.ProjectFileContent{}, control.NewError(control.CodeValidationFailed, "file is not valid UTF-8 text", nil)
	}
	sum := sha256.Sum256(data)
	return control.ProjectFileContent{
		ProjectID: projectID,
		Path:      relPath,
		Content:   string(data),
		SHA256:    hex.EncodeToString(sum[:]),
		Truncated: truncated,
	}, nil
}

func (ad appControlAdapter) MountProject(ctx context.Context, name, rootPath string) (control.ProjectSummary, error) {
	if ad.app == nil || ad.app.projectsService == nil {
		return control.ProjectSummary{}, control.NewError(control.CodeServiceUnavailable, "project service unavailable", nil)
	}
	p, err := ad.app.projectsService.MountProject(ctx, systemUserID, name, rootPath)
	if err != nil {
		return control.ProjectSummary{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	return control.ProjectSummary{
		ID:        p.ID,
		Name:      p.Name,
		Mounted:   p.Mounted,
		UpdatedAt: p.UpdatedAt,
	}, nil
}

func (ad appControlAdapter) UndoFileChange(ctx context.Context, in control.FileUndoInput) (control.FileUndoResult, error) {
	if ad.app == nil || ad.app.projectsService == nil {
		return control.FileUndoResult{}, control.NewError(control.CodeServiceUnavailable, "project service unavailable", nil)
	}
	// Guarded backend undo: verify the current file SHA-256 matches expected_sha256 before writing.
	rc, err := ad.app.projectsService.ReadFile(ctx, systemUserID, in.ProjectID, in.Path)
	if err != nil {
		return control.FileUndoResult{}, control.NewError(control.CodeNotFound, "target file not found for undo", err)
	}
	cur, readErr := io.ReadAll(rc)
	_ = rc.Close()
	if readErr != nil {
		return control.FileUndoResult{}, control.NewError(control.CodeServiceUnavailable, "could not read target file", readErr)
	}
	curSum := sha256.Sum256(cur)
	if !strings.EqualFold(hex.EncodeToString(curSum[:]), strings.TrimSpace(in.ExpectedSHA256)) {
		return control.FileUndoResult{}, control.NewError(control.CodeRevisionConflict, "file has changed since expected_sha256; refusing undo", nil)
	}
	dir := path.Dir(in.Path)
	if dir == "" || dir == "/" {
		dir = "."
	}
	base := path.Base(in.Path)
	if err := ad.app.projectsService.UploadFile(ctx, systemUserID, in.ProjectID, dir, base, strings.NewReader(in.RestoreContent)); err != nil {
		return control.FileUndoResult{}, control.NewError(control.CodeServiceUnavailable, "could not restore file contents", err)
	}
	newSum := sha256.Sum256([]byte(in.RestoreContent))
	return control.FileUndoResult{
		ProjectID: in.ProjectID,
		Path:      in.Path,
		NewSHA256: hex.EncodeToString(newSum[:]),
		Restored:  true,
	}, nil
}

// --- M6: ExtendedSettingsManager ---

func (ad appControlAdapter) GetLogging(_ context.Context) (control.LoggingState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.LoggingState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	active := zerolog.GlobalLevel().String()
	if !validLogLevel(active) {
		active = "info"
	}
	saved := ad.app.desktopSettings.current.LogLevel
	if saved == "" {
		saved = active
	}
	return control.LoggingState{
		Domain:          "logging",
		Revision:        ad.app.desktopSettings.current.Revision,
		ActiveLevel:     active,
		SavedLevel:      saved,
		RestartRequired: false,
		RestartFields:   []string{},
		CommitStatus:    control.CommitStatusCommitted,
	}, nil
}

func (ad appControlAdapter) UpdateLogging(_ context.Context, expectedRevision uint64, level string) (control.LoggingState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.LoggingState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	parsed, err := zerolog.ParseLevel(level)
	if err != nil || !validLogLevel(level) {
		return control.LoggingState{}, control.NewError(control.CodeValidationFailed, "invalid log level", err)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	if err := ad.app.desktopSettings.commitPreferences(expectedRevision, func(doc *settingsDocument) {
		doc.LogLevel = level
	}); err != nil {
		if errors.Is(err, errStaleRevision) {
			return control.LoggingState{}, control.NewError(control.CodeRevisionConflict, "stale settings revision", err)
		}
		return control.LoggingState{}, control.NewError(control.CodeServiceUnavailable, "could not save log level", err)
	}
	zerolog.SetGlobalLevel(parsed)
	return control.LoggingState{
		Domain:          "logging",
		Revision:        ad.app.desktopSettings.current.Revision,
		ActiveLevel:     level,
		SavedLevel:      level,
		RestartRequired: false,
		RestartFields:   []string{},
		CommitStatus:    control.CommitStatusCommitted,
	}, nil
}

func (ad appControlAdapter) GetExecution(_ context.Context) (control.ExecutionSettingsState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.ExecutionSettingsState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	active := control.ExecutionSettingsSnapshot{
		MaxSteps: ad.app.cfg.MaxSteps,
		Sandbox:  ad.app.cfg.Exec.Sandbox.EffectiveMode().String(),
	}
	saved := active
	cur := ad.app.desktopSettings.current.Execution
	if cur.valid() {
		saved = control.ExecutionSettingsSnapshot{
			MaxSteps:           cur.MaxSteps,
			Sandbox:            cur.Sandbox,
			MaxToolParallelism: cur.MaxToolParallelism,
		}
	}
	restartFields := []string{}
	if saved.MaxSteps != active.MaxSteps {
		restartFields = append(restartFields, "max_steps")
	}
	if saved.Sandbox != active.Sandbox {
		restartFields = append(restartFields, "sandbox")
	}
	status := control.CommitStatusCommitted
	return control.ExecutionSettingsState{
		Domain:          "execution",
		Revision:        ad.app.desktopSettings.current.Revision,
		Active:          active,
		Saved:           saved,
		RestartRequired: len(restartFields) > 0,
		RestartFields:   restartFields,
		CommitStatus:    status,
	}, nil
}

func (ad appControlAdapter) UpdateExecution(_ context.Context, in control.ExecutionSettingsUpdateInput) (control.ExecutionSettingsState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.ExecutionSettingsState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	prefs := executionPreferences{
		MaxSteps:           in.MaxSteps,
		Sandbox:            strings.TrimSpace(in.Sandbox),
		MaxToolParallelism: in.MaxToolParallelism,
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	if err := ad.app.desktopSettings.commitExecution(in.ExpectedRevision, prefs); err != nil {
		if errors.Is(err, errStaleRevision) {
			return control.ExecutionSettingsState{}, control.NewError(control.CodeRevisionConflict, "stale settings revision", err)
		}
		return control.ExecutionSettingsState{}, control.NewError(control.CodeValidationFailed, "invalid execution preferences", err)
	}
	active := control.ExecutionSettingsSnapshot{
		MaxSteps: ad.app.cfg.MaxSteps,
		Sandbox:  ad.app.cfg.Exec.Sandbox.EffectiveMode().String(),
	}
	saved := control.ExecutionSettingsSnapshot{
		MaxSteps:           prefs.MaxSteps,
		Sandbox:            prefs.Sandbox,
		MaxToolParallelism: prefs.MaxToolParallelism,
	}
	return control.ExecutionSettingsState{
		Domain:          "execution",
		Revision:        ad.app.desktopSettings.current.Revision,
		Active:          active,
		Saved:           saved,
		RestartRequired: true,
		RestartFields:   []string{"max_steps", "sandbox"},
		CommitStatus:    control.CommitStatusCommitted,
	}, nil
}

func (ad appControlAdapter) GetPrompts(_ context.Context) (control.PromptsState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.PromptsState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	base := ad.app.cfg.PromptOverrides.BaseSystem
	summary := ad.app.cfg.Summary.Instructions
	if p := ad.app.desktopSettings.current.Prompts; p != nil {
		base = p.Overrides.BaseSystem
		summary = p.Summary
	}
	return control.PromptsState{
		Domain:          "prompts",
		Revision:        ad.app.desktopSettings.current.Revision,
		BaseSystem:      base,
		SummaryPrompt:   summary,
		RestartRequired: false,
		CommitStatus:    control.CommitStatusCommitted,
	}, nil
}

func (ad appControlAdapter) UpdatePrompts(_ context.Context, in control.PromptsUpdateInput) (control.PromptsState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.PromptsState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	next := promptPreferences{Overrides: ad.app.cfg.PromptOverrides, Summary: ad.app.cfg.Summary.Instructions}
	if active := ad.app.desktopSettings.current.Prompts; active != nil {
		next = *active
	}
	restart := false
	if in.BaseSystem != nil {
		next.Overrides.BaseSystem = prompts.BasePromptOverride(*in.BaseSystem)
		restart = true
	}
	if in.SummaryPrompt != nil {
		next.Summary = normalizedSummaryInstructions(*in.SummaryPrompt)
	}
	if !next.valid() {
		return control.PromptsState{}, control.NewError(control.CodeValidationFailed, "invalid prompt text", nil)
	}
	if err := ad.app.desktopSettings.commitPreferences(in.ExpectedRevision, func(doc *settingsDocument) {
		doc.Prompts = &next
	}); err != nil {
		if errors.Is(err, errStaleRevision) {
			return control.PromptsState{}, control.NewError(control.CodeRevisionConflict, "stale settings revision", err)
		}
		return control.PromptsState{}, control.NewError(control.CodeServiceUnavailable, "could not save prompt overrides", err)
	}
	ad.app.summaryInstructions.Store(&next.Summary)
	status := control.CommitStatusCommitted
	return control.PromptsState{
		Domain:          "prompts",
		Revision:        ad.app.desktopSettings.current.Revision,
		BaseSystem:      next.Overrides.BaseSystem,
		SummaryPrompt:   next.Summary,
		RestartRequired: restart,
		CommitStatus:    status,
	}, nil
}

func (ad appControlAdapter) PreviewPrompt(_ context.Context, _ string) (string, error) {
	if ad.app == nil {
		return "", control.NewError(control.CodeServiceUnavailable, "app unavailable", nil)
	}
	preview := ad.app.composePromptPreview()
	return preview.SystemPrompt, nil
}

func (ad appControlAdapter) GetDomainSettings(_ context.Context, domain string) (control.DomainSettingsState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.DomainSettingsState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	doc := ad.app.desktopSettings.current
	out := control.DomainSettingsState{
		Domain:        domain,
		Revision:      doc.Revision,
		Settings:      map[string]any{},
		RestartFields: []string{},
		CommitStatus:  control.CommitStatusCommitted,
	}
	switch domain {
	case "connections":
		conns := make([]map[string]any, 0, len(doc.Connections))
		for _, c := range doc.Connections {
			conns = append(conns, map[string]any{
				"id":       c.ID,
				"name":     c.Name,
				"provider": c.Provider,
				"address":  c.Address,
			})
		}
		out.Settings = map[string]any{
			"primary_provider": doc.Primary.Provider,
			"primary_endpoint": doc.Primary.Endpoint,
			"primary_model":    doc.Primary.Model,
			"connections":      conns,
		}
	case "embeddings":
		out.Settings = map[string]any{
			"enabled":  doc.Embedding.Enabled,
			"endpoint": doc.Embedding.Endpoint,
			"model":    doc.Embedding.Model,
			"key_name": doc.Embedding.KeyName,
		}
	case "browser":
		if doc.Chrome != nil {
			out.Settings = map[string]any{"configured": true}
		}
	case "speech":
		out.Settings = map[string]any{
			"tts_configured": doc.Speech != nil,
			"stt_configured": doc.Transcription != nil,
		}
	case "memory":
		out.Settings = map[string]any{
			"enabled": ad.app.cfg.Memory.Enabled,
		}
		if doc.Memory != nil {
			out.Settings["preferences"] = doc.Memory
		}
	}
	return out, nil
}

func (ad appControlAdapter) RollbackSettings(_ context.Context, expectedRevision uint64) (control.DomainSettingsState, error) {
	if ad.app == nil || ad.app.desktopSettings == nil {
		return control.DomainSettingsState{}, control.NewError(control.CodeServiceUnavailable, "desktop settings unavailable", nil)
	}
	ad.app.settingsMu.Lock()
	defer ad.app.settingsMu.Unlock()
	active, previous, err := ad.app.desktopSettings.load()
	if err != nil {
		return control.DomainSettingsState{}, control.NewError(control.CodeServiceUnavailable, "could not load settings journal", err)
	}
	if active.Revision != expectedRevision {
		return control.DomainSettingsState{}, control.NewError(control.CodeRevisionConflict, "stale settings revision", errStaleRevision)
	}
	if previous.Revision == 0 {
		return control.DomainSettingsState{}, control.NewError(control.CodeNotFound, "no previous settings revision available for rollback", nil)
	}
	restored := previous
	restored.Revision = active.Revision + 1
	restored.Version = 1
	if err := ad.app.desktopSettings.publish(active, restored); err != nil {
		return control.DomainSettingsState{}, control.NewError(control.CodeServiceUnavailable, "could not publish rolled back settings", err)
	}
	return control.DomainSettingsState{
		Domain:          "rollback",
		Revision:        ad.app.desktopSettings.current.Revision,
		Settings:        map[string]any{"rolled_back_from_revision": active.Revision, "restored_snapshot_revision": previous.Revision},
		RestartRequired: true,
		RestartFields:   []string{"settings"},
		CommitStatus:    control.CommitStatusCommitted,
	}, nil
}

// --- M6: AgentMutator ---

func (ad appControlAdapter) UpsertAgent(ctx context.Context, in control.AgentUpsertInput) (control.AgentDetail, error) {
	if ad.app == nil || ad.app.specStore == nil {
		return control.AgentDetail{}, control.NewError(control.CodeServiceUnavailable, "agent store unavailable", nil)
	}
	sp := persist.Agent{
		UserID:         systemUserID,
		Name:           strings.TrimSpace(in.Name),
		Description:    strings.TrimSpace(in.Description),
		Provider:       strings.TrimSpace(in.Provider),
		Model:          strings.TrimSpace(in.Model),
		BaseURL:        strings.TrimSpace(in.BaseURL),
		APIKeySecret:   strings.TrimSpace(in.APIKeySecret),
		System:         in.System,
		EnableTools:    in.EnableTools,
		AllowTools:     in.AllowTools,
		Paused:         in.Paused,
		DesktopControl: false, // Computer Use enablement remains strictly desktop-only.
	}
	saved, err := ad.app.saveAgentForUser(ctx, systemUserID, sp.Name, sp)
	if err != nil {
		return control.AgentDetail{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	return control.AgentDetail{
		Name:           saved.Name,
		Description:    saved.Description,
		Provider:       saved.Provider,
		Model:          saved.Model,
		Paused:         saved.Paused,
		EnableTools:    saved.EnableTools,
		AllowTools:     saved.AllowTools,
		DesktopControl: saved.DesktopControl,
	}, nil
}

func (ad appControlAdapter) DeleteAgent(ctx context.Context, name string) error {
	if ad.app == nil || ad.app.specStore == nil {
		return control.NewError(control.CodeServiceUnavailable, "agent store unavailable", nil)
	}
	if err := ad.app.deleteAgentForUser(ctx, systemUserID, name); err != nil {
		return control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	return nil
}

// --- M7: SecretManager (strictly write-only) ---

func (ad appControlAdapter) ListSecrets(ctx context.Context) ([]control.SecretMetadata, error) {
	if ad.app == nil || ad.app.namedSecretsStore == nil {
		return []control.SecretMetadata{}, nil
	}
	items, err := ad.app.namedSecretsStore.List(ctx, systemUserID)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not list secrets", err)
	}
	out := make([]control.SecretMetadata, 0, len(items))
	for _, s := range items {
		out = append(out, control.SecretMetadata{
			Name:        s.Name,
			Description: s.Description,
			HasValue:    s.HasValue,
		})
	}
	return out, nil
}

func (ad appControlAdapter) UpsertSecret(ctx context.Context, in control.SecretUpsertInput) (control.SecretMetadata, error) {
	if ad.app == nil || ad.app.namedSecretsStore == nil {
		return control.SecretMetadata{}, control.NewError(control.CodeServiceUnavailable, "named secrets store unavailable", nil)
	}
	saved, err := ad.app.namedSecretsStore.Upsert(ctx, systemUserID, persist.NamedSecret{
		Name:        strings.TrimSpace(in.Name),
		Description: strings.TrimSpace(in.Description),
	}, in.Value)
	if err != nil {
		return control.SecretMetadata{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	ad.app.invalidateAgentsCache(ctx)
	return control.SecretMetadata{
		Name:        saved.Name,
		Description: saved.Description,
		HasValue:    saved.HasValue,
	}, nil
}

func (ad appControlAdapter) DeleteSecret(ctx context.Context, name string) error {
	if ad.app == nil || ad.app.namedSecretsStore == nil {
		return control.NewError(control.CodeServiceUnavailable, "named secrets store unavailable", nil)
	}
	if err := ad.app.namedSecretsStore.Delete(ctx, systemUserID, name); err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not delete secret", err)
	}
	ad.app.invalidateAgentsCache(ctx)
	return nil
}

// --- M7: MCPServerManager (anti-self-recursion enforced) ---

func (ad appControlAdapter) ListServers(ctx context.Context) ([]control.MCPServerMetadata, error) {
	if ad.app == nil || ad.app.mcpStore == nil {
		return []control.MCPServerMetadata{}, nil
	}
	items, err := ad.app.mcpStore.List(ctx, systemUserID)
	if err != nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "could not list MCP servers", err)
	}
	out := make([]control.MCPServerMetadata, 0, len(items))
	for _, s := range items {
		transport := "stdio"
		if strings.TrimSpace(s.URL) != "" {
			transport = "http"
		}
		out = append(out, control.MCPServerMetadata{
			Name:      s.Name,
			Transport: transport,
			URL:       s.URL,
			Command:   s.Command,
			Disabled:  s.Disabled,
			HasToken:  strings.TrimSpace(s.BearerToken) != "" || strings.TrimSpace(s.OAuthAccessToken) != "",
		})
	}
	return out, nil
}

func (ad appControlAdapter) UpsertServer(ctx context.Context, in control.MCPServerUpsertInput) (control.MCPServerMetadata, error) {
	if ad.app == nil || ad.app.mcpStore == nil {
		return control.MCPServerMetadata{}, control.NewError(control.CodeServiceUnavailable, "MCP store unavailable", nil)
	}
	if err := externalaccess.ValidateNotSelfMCP(in.URL, in.Command, in.Args, ad.ownExternalPort()); err != nil {
		return control.MCPServerMetadata{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	saved, err := ad.app.mcpStore.Upsert(ctx, systemUserID, persist.MCPServer{
		UserID:   systemUserID,
		Name:     strings.TrimSpace(in.Name),
		URL:      strings.TrimSpace(in.URL),
		Command:  strings.TrimSpace(in.Command),
		Args:     in.Args,
		Disabled: in.Disabled,
	})
	if err != nil {
		return control.MCPServerMetadata{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	transport := "stdio"
	if strings.TrimSpace(saved.URL) != "" {
		transport = "http"
	}
	return control.MCPServerMetadata{
		Name:      saved.Name,
		Transport: transport,
		URL:       saved.URL,
		Command:   saved.Command,
		Disabled:  saved.Disabled,
		HasToken:  strings.TrimSpace(saved.BearerToken) != "",
	}, nil
}

func (ad appControlAdapter) DeleteServer(ctx context.Context, name string) error {
	if ad.app == nil || ad.app.mcpStore == nil {
		return control.NewError(control.CodeServiceUnavailable, "MCP store unavailable", nil)
	}
	if err := ad.app.mcpStore.Delete(ctx, systemUserID, name); err != nil {
		return control.NewError(control.CodeServiceUnavailable, "could not delete MCP server", err)
	}
	if ad.app.mcpManager != nil {
		ad.app.mcpManager.RemoveOne(name, ad.app.baseToolRegistry)
		ad.app.refreshToolDiscoveryIndex()
	}
	return nil
}

// --- M7: DecisionRunner ---

func (ad appControlAdapter) Defaults(_ context.Context) (map[string]any, error) {
	if ad.app == nil {
		return nil, control.NewError(control.CodeServiceUnavailable, "app unavailable", nil)
	}
	presets := ad.app.decisionPresets()
	return map[string]any{
		"presets": presets,
	}, nil
}

func (ad appControlAdapter) RunDecision(ctx context.Context, in control.DecisionRunInput) (control.DecisionRunResult, error) {
	if ad.app == nil {
		return control.DecisionRunResult{}, control.NewError(control.CodeServiceUnavailable, "app unavailable", nil)
	}
	preset := ad.app.decisionPreset(in.Protocol, in.Endpoint)
	protocol := strings.TrimSpace(in.Protocol)
	if protocol == "" {
		protocol = preset.Protocol
	}
	endpointRaw := strings.TrimSpace(in.Endpoint)
	secretName := strings.TrimSpace(in.APIKeySecret)
	if endpointRaw == "" {
		endpointRaw = preset.Endpoint
		if secretName == "" {
			secretName = preset.APIKeySecret
		}
	}
	endpoint, err := decisionURL(endpointRaw, protocol)
	if err != nil {
		return control.DecisionRunResult{}, control.NewError(control.CodeValidationFailed, err.Error(), err)
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(in.Payload, &payload) != nil || payload == nil {
		return control.DecisionRunResult{}, control.NewError(control.CodeValidationFailed, "payload must be a JSON object", nil)
	}
	if _, supplied := payload["model"]; !supplied {
		payload["model"], _ = json.Marshal(preset.Model)
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return control.DecisionRunResult{}, control.NewError(control.CodeInvalidRequest, "invalid decision payload", err)
	}
	key := ""
	if secretName != "" {
		if ad.app.namedSecretsStore == nil {
			return control.DecisionRunResult{}, control.NewError(control.CodeServiceUnavailable, "named secrets unavailable", nil)
		}
		var ok bool
		key, ok = ad.app.namedSecretValue(ctx, systemUserID, secretName)
		if !ok {
			return control.DecisionRunResult{}, control.NewError(control.CodeValidationFailed, "selected API key secret is unavailable", nil)
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return control.DecisionRunResult{}, control.NewError(control.CodeValidationFailed, "could not construct decision request", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{Timeout: 120 * time.Second}
	if ad.app.httpClient != nil {
		client.Transport = ad.app.httpClient.Transport
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return control.DecisionRunResult{}, control.NewError(control.CodeServiceUnavailable, "could not reach decision endpoint", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return control.DecisionRunResult{}, control.NewError(control.CodeServiceUnavailable, "could not read decision response", err)
	}
	var raw json.RawMessage
	if json.Valid(respBody) {
		raw = json.RawMessage(respBody)
	} else {
		raw, _ = json.Marshal(map[string]string{"raw": string(respBody)})
	}
	return control.DecisionRunResult{
		Status: resp.StatusCode,
		Body:   raw,
	}, nil
}

// --- M7: ObservabilityReader & ComputerUseReader ---

func (ad appControlAdapter) Snapshot(ctx context.Context) (control.ObservabilitySnapshot, error) {
	snap := control.ObservabilitySnapshot{
		ActiveDBGeneration: activeDBGeneration(),
	}
	if agents, err := ad.ListAgents(ctx); err == nil {
		snap.AgentCount = len(agents)
	}
	if projs, err := ad.ListProjects(ctx); err == nil {
		snap.ProjectCount = len(projs)
	}
	if wfs, err := ad.ListWorkflows(ctx); err == nil {
		snap.WorkflowCount = len(wfs)
	}
	if tasks, err := ad.ListTasks(ctx); err == nil {
		snap.PulseTaskCount = len(tasks)
	}
	return snap, nil
}

func (ad appControlAdapter) State(_ context.Context) (control.ComputerUseRuntimeState, error) {
	dir, err := profile.Directory()
	if err != nil {
		return control.ComputerUseRuntimeState{}, control.NewError(control.CodeServiceUnavailable, "could not resolve profile directory", err)
	}
	s, err := computeruse.LoadSettings(filepath.Join(dir, computeruse.SettingsFileName))
	if err != nil {
		return control.ComputerUseRuntimeState{}, control.NewError(control.CodeServiceUnavailable, "could not load computer-use settings", err)
	}
	return control.ComputerUseRuntimeState{
		Enabled:         s.Enabled,
		Foreground:      s.Foreground,
		VirtualDisplay:  s.VirtualDisplay,
		AllowSelf:       s.AllowSelf,
		DecisionsFirst:  s.DecisionsFirst,
		RestartRequired: false,
		DesktopOnlyNote: "Enabling or modifying Computer Use is strictly desktop-only.",
	}, nil
}

func (ad appControlAdapter) RequestRelaunch(_ context.Context) error {
	// Relaunch is recorded as approved; the desktop host handles restarting cleanly.
	return nil
}
