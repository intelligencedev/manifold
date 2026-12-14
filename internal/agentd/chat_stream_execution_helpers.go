package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	chatpkg "manifold/internal/agentd/chat"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"

	"manifold/internal/agent"
	"manifold/internal/agent/inputrequest"
	agentmemory "manifold/internal/agent/memory"
	"manifold/internal/commandexec"
	"manifold/internal/fleet"
	"manifold/internal/workspaces"
)

type streamChatErrorRequest struct {
	RunID   string
	Request chatRunRequest
	UserID  *int64
	Options chatStreamOptions
	Err     error
}

type streamChatSuccessRequest struct {
	Context    context.Context
	StoreCtx   context.Context
	RunID      string
	Request    chatRunRequest
	UserID     *int64
	Options    chatStreamOptions
	Result     string
	DurationMs int64
	Workspace  *workspaces.Workspace
}

type streamExecutionContextRequest struct {
	RunContext context.Context
	Request    chatRunRequest
	Engine     *agent.Engine
	Stream     *chatSSEWriter
	Options    chatStreamOptions
	RunID      string
	UserID     *int64
}

// A saved session setting can activate the lane without a request override.
func usesZeroMem(e *agent.Engine) bool {
	return e != nil && !e.DisableMemory && e.Memory != nil && e.Memory.ZeroMem != nil
}

func (a *app) zeroMemAnswerVerification(ctx context.Context, enabled bool, userID *int64, query, answer string, rendered []agentmemory.RenderedPassage) (map[string]any, bool) {
	if !enabled || a == nil || a.zeroMemSvc == nil || (userID == nil && (a.cfg == nil || a.cfg.Auth.Enabled)) {
		return nil, false
	}
	if len(rendered) == 0 {
		return map[string]any{"type": "answer_verification", "advisory": true, "fallback_reason": "no_rendered_evidence", "evidence_count": 0}, true
	}
	passages := make([]string, len(rendered))
	ids := make([]string, len(rendered))
	for i, p := range rendered {
		passages[i] = agentmemory.RedactMemoryText(p.Text)
		ids[i] = p.ID
	}
	owner := int64(systemUserID)
	if userID != nil {
		owner = *userID
	}
	verification, err := a.zeroMemSvc.VerifyZeroMemAnswer(ctx, owner, agentmemory.RedactMemoryText(query), agentmemory.RedactMemoryText(answer), passages)
	payload := map[string]any{
		"type":            "answer_verification",
		"advisory":        true,
		"status":          verification.Status,
		"confidence":      verification.Confidence,
		"has_confidence":  verification.HasConfidence,
		"model":           verification.Model,
		"request_id":      verification.RequestID,
		"fallback_reason": verification.FallbackReason,
		"evidence_ids":    ids, "evidence_count": len(passages),
		"verification_error": "",
	}
	if err != nil {
		payload["verification_error"] = err.Error()
	}
	return payload, true
}

func (a *app) newStreamActivityCollector(req chatRunRequest, runID string, userID *int64) *chatActivityCollector {
	if a.activityStore == nil || req.EphemeralSession {
		return nil
	}
	return newChatActivityCollector(req.SessionID, runID, userID, req.AssistantMessageID)
}

func (a *app) flushStreamActivities(ctx context.Context, req chatRunRequest, userID *int64, collector *chatActivityCollector) {
	if collector == nil {
		return
	}
	activities := collector.Snapshot()
	if len(activities) == 0 {
		return
	}
	if err := a.activityStore.UpsertSessionActivities(ctx, userID, req.SessionID, activities); err != nil {
		log.Error().Err(err).Str("session", req.SessionID).Msg("store_chat_activities")
	}
}

func (a *app) publishChatRunEvent(kind fleet.EventKind, runID string, req chatRunRequest, userID *int64, message string) {
	if a.fleetBus == nil {
		return
	}
	a.fleetBus.Publish(fleet.Event{
		Kind:        kind,
		RunID:       runID,
		SessionID:   req.SessionID,
		ProjectID:   req.ProjectID,
		ObjectiveID: req.ObjectiveID,
		UserID:      derefInputUserID(userID),
		Message:     message,
	})
}

func writeInitialSummaryEvent(stream chatpkg.StreamWriter, summary *agentmemory.SummaryResult) {
	if summary == nil || !summary.Committed {
		return
	}
	stream.Write(map[string]any{
		"type":               "summary",
		"committed":          summary.Committed,
		"input_tokens_after": summary.EstimatedTokensAfter,
		"input_tokens":       summary.EstimatedTokens,
		"token_budget":       summary.TokenBudget,
		"context_window":     summary.ContextWindowTokens,
		"reserve_tokens":     summary.ReserveBufferTokens,
		"message_count":      summary.MessageCount,
		"summarized_count":   summary.SummarizedCount,
	})
}

func (a *app) streamExecutionContext(req streamExecutionContextRequest) (context.Context, context.CancelFunc, time.Duration) {
	ctx, cancel, dur := withMaybeTimeout(req.RunContext, a.streamTimeoutSeconds(req.Options))
	ctx = applyChatImagePrompt(ctx, req.RunContext, req.Request, req.Options.InheritImagePrompt)
	ctx = inputRequestContext(ctx, newStreamInputRequester(a.activeInputRequestBroker(), req.Stream, req.Request.SessionID, req.RunID, req.UserID, a.fleetBus), inputrequest.RunMetadata{
		Agent: streamAgentName(req.Engine),
		Model: req.Engine.Model,
		Depth: req.Engine.AgentDepth,
	})
	ctx = commandexec.WithCommandSessionScope(ctx, commandPolicySessionScope(req.UserID, req.Request.SessionID))
	ctx = commandexec.WithApprovalController(ctx, commandPolicyApprovalController{app: a})
	return ctx, cancel, dur
}

func (a *app) streamTimeoutSeconds(opts chatStreamOptions) int {
	if opts.TimeoutSeconds > 0 {
		return opts.TimeoutSeconds
	}
	if a.cfg.StreamRunTimeoutSeconds > 0 {
		return a.cfg.StreamRunTimeoutSeconds
	}
	return a.cfg.AgentRunTimeoutSeconds
}

func streamAgentName(eng *agent.Engine) string {
	if eng.AgentRole != "" {
		return eng.AgentRole
	}
	return "orchestrator"
}

func startStreamKeepalive(ctx context.Context, stream *chatSSEWriter, enabled bool) func() {
	if !enabled {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ctx.Err() != nil {
					return
				}
				stream.WriteText(": keepalive\n\n")
			}
		}
	}()
	// A handler must not return its ResponseWriter while a flush is in flight.
	return func() { cancel(); <-done }
}

func (a *app) handleStreamChatError(ctx context.Context, r *http.Request, stream *chatSSEWriter, workspace *workspaces.Workspace, req streamChatErrorRequest) {
	logStreamContextDone(req.Err, r, req.Options.Endpoint, req.Request.SessionID, req.Request.ProjectID, "")
	logChatRunError(req.Err)
	writeStreamChatError(stream, req.Err, req.Options.StructuredErrors)
	a.runs.updateStatus(req.RunID, "failed", 0)
	a.publishChatRunEvent(fleet.EventRunFailed, req.RunID, req.Request, req.UserID, req.Err.Error())
	a.commitWorkspace(ctx, workspace)
}

func logChatRunError(err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		log.Warn().Err(err).Msg("agent run cancelled")
		return
	}
	log.Error().Err(err).Msg("agent run error")
}

func writeStreamChatError(stream *chatSSEWriter, err error, structured bool) {
	if structured {
		stream.Write(map[string]string{"type": "error", "data": "(error) " + err.Error()})
		return
	}
	if b, err2 := json.Marshal("(error) " + err.Error()); err2 == nil {
		stream.WriteText(fmt.Sprintf("data: %s\n\n", b))
		return
	}
	stream.WriteText(fmt.Sprintf("data: %q\n\n", "(error)"))
}

func (a *app) finishStreamChatSuccess(stream *chatSSEWriter, collector *chatTurnCollector, eng *agent.Engine, req streamChatSuccessRequest) error {
	result := collector.resultText(req.Result)
	verificationPayload, hasVerification := a.zeroMemAnswerVerification(req.Context, usesZeroMem(eng), req.UserID, req.Request.Prompt, result, collector.rendered)
	if err := a.storeStreamChatTurn(req.StoreCtx, collector, eng, req, result); err != nil {
		log.Error().Err(err).Str("session", req.Request.SessionID).Msg("store_chat_turn_stream")
		stream.Write(map[string]any{"type": "error", "data": "(error) failed to save completed chat turn"})
		a.runs.updateStatus(req.RunID, "failed", 0)
		a.publishChatRunEvent(fleet.EventRunFailed, req.RunID, req.Request, req.UserID, err.Error())
		a.commitWorkspace(req.Context, req.Workspace)
		return err
	}
	if hasVerification {
		stream.Write(verificationPayload)
	}
	stream.Write(buildChatStreamFinalPayload(result, req.DurationMs))
	a.runs.updateStatus(req.RunID, "completed", 0)
	a.publishChatRunEvent(fleet.EventRunFinished, req.RunID, req.Request, req.UserID, result)
	a.commitWorkspace(req.Context, req.Workspace)
	return nil
}

func (a *app) storeStreamChatTurn(ctx context.Context, collector *chatTurnCollector, eng *agent.Engine, req streamChatSuccessRequest, result string) error {
	durationMs := req.DurationMs
	return storeChatTurnWithHistory(ctx, a.chatStore, chatTurnHistoryRecord{Rendered: collector.rendered, ProjectID: req.Request.ProjectID,
		UserID:             req.UserID,
		SessionID:          req.Request.SessionID,
		UserMessageID:      req.Request.UserMessageID,
		UserContent:        req.Request.Prompt,
		TurnMessages:       collector.turnMessages,
		FinalContent:       result,
		AssistantMessageID: req.Request.AssistantMessageID,
		DurationMs:         &durationMs,
		Model:              chatStoreModel(eng, req.Options.StoreModel),
	})
}
