package agent

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"manifold/internal/agent/inputrequest"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/browser"
	"manifold/internal/durable"
	"manifold/internal/graphscope"
	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	"manifold/internal/observability"
	"manifold/internal/policy"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	"manifold/internal/tools/tts"
)

func (e *Engine) ensureToolCallIDs(msgs []llm.Message, toolCalls []llm.ToolCall) []llm.ToolCall {
	used := make(map[string]struct{}, len(toolCalls))
	for _, msg := range msgs {
		if msg.Role != "assistant" {
			continue
		}
		for _, tc := range msg.ToolCalls {
			if id := strings.TrimSpace(tc.ID); id != "" {
				used[id] = struct{}{}
			}
		}
	}
	for i := range toolCalls {
		id := strings.TrimSpace(toolCalls[i].ID)
		hasSig := strings.TrimSpace(toolCalls[i].ThoughtSignature) != ""
		if id == "" {
			id = e.nextToolCallID()
		}
		if !hasSig {
			if _, ok := used[id]; ok {
				id = e.nextToolCallID()
			}
			for {
				if _, ok := used[id]; !ok {
					break
				}
				id = e.nextToolCallID()
			}
		}
		toolCalls[i].ID = id
		used[id] = struct{}{}
	}
	return toolCalls
}

func (e *Engine) nextToolCallID() string {
	seq := atomic.AddUint64(&e.toolCallSeq, 1)
	return fmt.Sprintf("engine-call-%d", seq)
}

const (
	defaultMaxRepeatedToolErrors = 6
	defaultRepeatedCallNudge     = 3
	defaultRepeatedArgsNudge     = 4
)

func (e *Engine) repeatedToolErrorLimit() int {
	if e.MaxRepeatedToolErrors == 0 {
		return defaultMaxRepeatedToolErrors
	}
	if e.MaxRepeatedToolErrors < 0 {
		return 0
	}
	return e.MaxRepeatedToolErrors
}

// isToolErrorPayload reports whether a tool result is the {"error": "..."}
// envelope produced by executeToolCallForStep on failure.
func isToolErrorPayload(content string) bool {
	var probe struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(content), &probe); err != nil {
		return false
	}
	return probe.Error != ""
}

// recordToolOutcome updates the per-signature error streak and returns the
// tripped error when the streak reaches the configured limit. A non-error
// result resets the signature's streak.
func (e *Engine) recordToolOutcome(tc llm.ToolCall, content string) error {
	limit := e.repeatedToolErrorLimit()
	if limit <= 0 {
		return nil
	}
	sig := tc.Name + "\x00" + string(tc.Args)
	if e.toolErrorMu == nil {
		e.toolErrorMu = &sync.Mutex{}
	}
	e.toolErrorMu.Lock()
	defer e.toolErrorMu.Unlock()
	if e.toolErrorStreaks == nil {
		e.toolErrorStreaks = make(map[string]int)
	}
	if !isToolErrorPayload(content) {
		delete(e.toolErrorStreaks, sig)
		return nil
	}
	e.toolErrorStreaks[sig]++
	if e.toolErrorStreaks[sig] >= limit {
		var probe struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal([]byte(content), &probe)
		return RepeatedToolErrorError{Tool: tc.Name, Count: e.toolErrorStreaks[sig], LastError: probe.Error}
	}
	return nil
}

// recordRepeatedToolResult counts identical non-error (tool, args, result)
// invocations (nudging at defaultRepeatedCallNudge) as well as identical
// (tool, args) calls whose output varies slightly such as image descriptions
// or timestamped screenshots (nudging at defaultRepeatedArgsNudge).
func (e *Engine) recordRepeatedToolResult(tc llm.ToolCall, content string) string {
	if isToolErrorPayload(content) {
		return ""
	}
	argSig := tc.Name + "\x00" + string(tc.Args)
	fullSig := argSig + "\x00" + content
	if e.toolErrorMu == nil {
		e.toolErrorMu = &sync.Mutex{}
	}
	e.toolErrorMu.Lock()
	defer e.toolErrorMu.Unlock()
	if e.toolRepeatStreaks == nil {
		e.toolRepeatStreaks = make(map[string]int)
	}
	if e.toolArgStreaks == nil {
		e.toolArgStreaks = make(map[string]int)
	}
	e.toolRepeatStreaks[fullSig]++
	e.toolArgStreaks[argSig]++
	fullCount := e.toolRepeatStreaks[fullSig]
	argCount := e.toolArgStreaks[argSig]
	if fullCount >= defaultRepeatedCallNudge {
		return fmt.Sprintf(
			"Loop detected: you called %s with the exact same arguments %d times and received the identical result each time. Do not repeat this call again. Use the information you already have, change your approach or tool, or provide your final answer.",
			tc.Name, fullCount,
		)
	}
	if argCount >= defaultRepeatedArgsNudge {
		return fmt.Sprintf(
			"Loop detected: you called %s with the exact same arguments %d times. Do not repeat this call again. Use the information you already received, change your approach or tool, or provide your final answer.",
			tc.Name, argCount,
		)
	}
	return ""
}

// dispatchToolsAtStep executes a batch of tool calls, appending their tool
// messages to msgs and invoking the appropriate callbacks/logging. A negative
// step disables tool checkpoints. On error (a durable suspension or the
// repeated-tool-error guard) msgs is returned without the batch's results, so
// callers must stop rather than send the unanswered calls to the provider.
func (e *Engine) dispatchToolsAtStep(ctx context.Context, msgs []llm.Message, toolCalls []llm.ToolCall, step int) ([]llm.Message, error) {
	if len(toolCalls) == 0 {
		return msgs, nil
	}

	results := make([]llm.Message, len(toolCalls))
	sem := make(chan struct{}, e.toolDispatchParallelism(len(toolCalls)))
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error

dispatchLoop:
	for i, tc := range toolCalls {
		if err := ctx.Err(); err != nil {
			recordFirstToolDispatchError(&errMu, &firstErr, err)
			break
		}
		if checkpoint, ok := e.checkpointedToolResult(ctx, step, tc); ok {
			results[i] = checkpoint
			continue
		}

		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			recordFirstToolDispatchError(&errMu, &firstErr, ctx.Err())
			break dispatchLoop
		}

		args := safeBrowserArgs(tc.Name, tc.Args)
		if e.OnToolStartWithTitle != nil {
			e.OnToolStartWithTitle(tc.Name, e.toolTitle(tc.Name), args, tc.ID)
		} else if e.OnToolStart != nil {
			e.OnToolStart(tc.Name, args, tc.ID)
		}

		dispatchCtx := e.toolDispatchContext(ctx, tc)
		wg.Add(1)
		go func(idx int, tc llm.ToolCall, dctx context.Context) {
			defer wg.Done()
			defer func() { <-sem }()
			toolMsg, err := e.executeToolCallForStep(dctx, tc, step)
			if err != nil {
				recordFirstToolDispatchError(&errMu, &firstErr, err)
				return
			}
			results[idx] = toolMsg
		}(i, tc, dispatchCtx)
	}

	wg.Wait()
	if firstErr != nil {
		return msgs, firstErr
	}
	if err := ctx.Err(); err != nil {
		return msgs, err
	}
	// Record repeated identical successful tool calls (same name, args, and result)
	// and inject a steering user note to break the model out without aborting the run.
	var nudges []string
	for i, tc := range toolCalls {
		if guardErr := e.recordToolOutcome(tc, results[i].Content); guardErr != nil {
			return msgs, guardErr
		}
		if note := e.recordRepeatedToolResult(tc, results[i].Content); note != "" {
			nudges = append(nudges, note)
		}
	}
	// Invoke OnTurnMessage for each tool response message
	if e.OnTurnMessage != nil {
		for _, toolMsg := range results {
			e.OnTurnMessage(browserSafeEvent(toolMsg))
		}
	}
	msgs = append(msgs, results...)
	if len(nudges) > 0 {
		msgs = append(msgs, llm.Message{
			Role:    "user",
			Content: strings.Join(nudges, "\n"),
		})
	}
	return msgs, nil
}

func (e *Engine) toolDispatchParallelism(toolCount int) int {
	maxParallel := e.MaxToolParallelism
	if maxParallel <= 0 || maxParallel > toolCount {
		maxParallel = toolCount
	}
	if maxParallel <= 0 {
		return 1
	}
	return maxParallel
}

func (e *Engine) checkpointedToolResult(ctx context.Context, step int, tc llm.ToolCall) (llm.Message, bool) {
	if step < 0 {
		return llm.Message{}, false
	}
	var checkpoint llm.Message
	found, err := e.loadCheckpoint(ctx, toolCheckpointKey(step, tc.ID), &checkpoint)
	if err != nil {
		observability.LoggerWithTrace(ctx).Warn().Err(err).Str("tool", tc.Name).Str("tool_id", tc.ID).Int("step", step).Msg("engine_tool_checkpoint_load_failed")
		return llm.Message{}, false
	}
	if found && browserCall(tc.Name, tc.Args) {
		// Older checkpoints may contain observations. A retry must use neither
		// their payload nor their image archive, even if the grant is still live.
		checkpoint.Content = expiredBrowserResult
		checkpoint.Images = nil
		checkpoint.BrowserEvidence = true
		return checkpoint, true
	}
	if found && e.Checkpointer != nil && tc.Name == "run_cli" {
		var checks []memory.CheckEvidence
		if restored, err := e.loadCheckpoint(ctx, toolCheckpointKey(step, tc.ID)+"/checks", &checks); restored && err == nil {
			if log, _ := ctx.Value(checkLogKey{}).(*runCheckLog); log != nil {
				log.mu.Lock()
				for _, c := range checks {
					if len(log.checks) < 64 {
						log.checks = append(log.checks, c)
					}
				}
				log.mu.Unlock()
			}
		}
	}
	if found && len(checkpoint.Images) == 0 && tc.Name != resultReadName && archiveFrom(ctx) != nil {
		var r archivedResult
		if ok, err := e.loadCheckpoint(ctx, "result-archive:"+tc.ID, &r); ok && err == nil {
			archiveFrom(ctx).put(tc.ID, r)
		}
	}
	if found && tc.Name == "tool_search" {
		names := tools.LoadedToolNames([]byte(checkpoint.Content))
		if names == nil {
			_, _ = e.loadCheckpoint(ctx, toolCheckpointKey(step, tc.ID)+"/loaded", &names)
		}
		tools.RestoreDiscovery(e.Tools, names)
	}
	return checkpoint, found
}

func (e *Engine) toolDispatchContext(ctx context.Context, tc llm.ToolCall) context.Context {
	dispatchCtx := ctx
	if e.LLM != nil {
		dispatchCtx = tools.WithProvider(ctx, e.LLM)
	}
	dispatchCtx = tools.WithNestedToolDispatcher(dispatchCtx, e.nestedToolDispatcher())
	// Tools that build per-user paths read the user from here, never from
	// model-supplied arguments.
	dispatchCtx = sandbox.WithUserID(dispatchCtx, e.UserID)
	dispatchCtx = graphscope.WithTenant(dispatchCtx, graphscope.Tenant(e.UserID, e.ProjectID, e.SessionID))
	return e.withStreamingTTSCallback(dispatchCtx, tc)
}

// nestedToolDispatcher handles tools invoked by composite tools such as
// multi_tool_use_parallel. Every nested call goes through the same policy
// check as a top-level call; allowed non-delegation tools fall through to the
// composite tool's own registry dispatch.
func (e *Engine) nestedToolDispatcher() tools.NestedToolDispatcher {
	return func(childCtx context.Context, name string, raw json.RawMessage, toolCallID string) ([]byte, bool) {
		id := strings.TrimSpace(toolCallID)
		if id == "" {
			id = e.nextToolCallID()
		}
		tc := llm.ToolCall{ID: id, Name: name, Args: raw}
		if decision := e.evaluateToolPolicy(childCtx, tc); !decision.Allowed {
			return policyBlockedPayload(decision), true
		}
		if !e.canHandleNestedDelegation(name) {
			return nil, false
		}
		return e.runDelegatedTool(childCtx, tc), true
	}
}

func policyBlockedPayload(decision policy.Decision) []byte {
	payload, _ := json.Marshal(map[string]any{"ok": false, "error": "tool call blocked by policy", "policy_id": decision.RecordID, "message": decision.Message})
	return payload
}

func (e *Engine) withStreamingTTSCallback(ctx context.Context, tc llm.ToolCall) context.Context {
	if tc.Name != "text_to_speech" || e.OnTool == nil {
		return ctx
	}
	var raw map[string]any
	if err := json.Unmarshal(tc.Args, &raw); err != nil {
		return ctx
	}
	if stream, ok := raw["stream"].(bool); !ok || !stream {
		return ctx
	}
	cb := func(chunk []byte) {
		meta := map[string]any{"event": "chunk", "bytes": len(chunk), "b64": base64.StdEncoding.EncodeToString(chunk)}
		b, _ := json.Marshal(meta)
		if e.OnTool != nil {
			e.OnTool("text_to_speech_chunk", tc.Args, b, tc.ID)
		}
	}
	return tts.WithStreamChunkCallback(ctx, cb)
}

func (e *Engine) executeToolCallForStep(ctx context.Context, tc llm.ToolCall, step int) (llm.Message, error) {
	if err := ctx.Err(); err != nil {
		return llm.Message{}, err
	}
	payload, err := e.executeToolCallPayload(ctx, tc)
	if err != nil {
		if errors.Is(err, durable.ErrSuspended) {
			return llm.Message{}, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Message{}, ctxErr
		}
		payload = fmt.Appendf(nil, `{"error":%q}`, err.Error())
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return llm.Message{}, ctxErr
	}
	toolMsg := e.toolResultMessage(ctx, tc, payload)
	if step >= 0 {
		if e.Checkpointer != nil && tc.Name == "run_cli" {
			var own []memory.CheckEvidence
			for _, c := range runChecks(ctx) {
				if c.CallID == tc.ID {
					own = append(own, c)
				}
			}
			if len(own) > 0 {
				if err := e.saveCheckpoint(ctx, toolCheckpointKey(step, tc.ID)+"/checks", own); err != nil {
					return llm.Message{}, err
				}
			}
		}
		if e.Checkpointer != nil && tc.Name == "tool_search" && toolMsg.Content != string(payload) {
			if err := e.saveCheckpoint(ctx, toolCheckpointKey(step, tc.ID)+"/loaded", tools.LoadedToolNames(payload)); err != nil {
				return llm.Message{}, err
			}
		}
		saved := toolMsg
		if browserCall(tc.Name, tc.Args) {
			saved.Content = expiredBrowserResult
			saved.Images = nil
		}
		if err := e.saveCheckpoint(ctx, toolCheckpointKey(step, tc.ID), saved); err != nil {
			observability.LoggerWithTrace(ctx).Warn().Err(err).Str("tool", tc.Name).Str("tool_id", tc.ID).Int("step", step).Msg("engine_tool_checkpoint_save_failed")
		}
	}
	e.emitToolResult(tc.Name, tc.Args, payload, tc.ID)
	return toolMsg, nil
}

func recordFirstToolDispatchError(mu *sync.Mutex, target *error, err error) {
	mu.Lock()
	defer mu.Unlock()
	if *target == nil {
		*target = err
	}
}

func (e *Engine) executeToolCall(ctx context.Context, tc llm.ToolCall) llm.Message {
	payload, err := e.executeToolCallPayload(ctx, tc)
	if err != nil {
		payload = fmt.Appendf(nil, `{"error":%q}`, err.Error())
	}
	e.emitToolResult(tc.Name, tc.Args, payload, tc.ID)
	return e.toolResultMessage(ctx, tc, payload)
}

// toolResultMessage wraps a tool payload as the history message the model
// sees. This is the single place tool output is truncated: oversized results
// keep their head and tail within ToolOutputTokenLimit. file_read is exempt
// because it bounds and paginates its own output and a character cut would
// corrupt its JSON and next_offset_bytes contract. Downstream budget passes
// and provider adapters rely on this bound and do not clip tool results again.
func (e *Engine) toolResultMessage(ctx context.Context, tc llm.ToolCall, payload []byte) llm.Message {
	payload, images := splitRunImages(ctx, tc.Name, payload)
	if tc.Name == resultReadName {
		images = restoredScreenshot(ctx, payload)
	}
	content := string(payload)
	archived := !browserCall(tc.Name, tc.Args) && len(images) == 0 && e.archiveResult(ctx, tc, content)
	if e.ToolOutputTokenLimit >= 0 && tc.Name != "file_read" && tc.Name != resultReadName {
		if clipped, ok := budget.ClipToolOutput(content, e.ToolOutputTokenLimit); ok {
			observability.LoggerWithTrace(ctx).Info().
				Str("tool", tc.Name).
				Str("tool_id", tc.ID).
				Int("bytes_before", len(content)).
				Int("bytes_after", len(clipped)).
				Int("token_limit", budget.ToolOutputCharBudget(e.ToolOutputTokenLimit)/budget.ApproxCharsPerToken).
				Msg("tool_output_clipped")
			content = clipped
			if archived {
				content += fmt.Sprintf("\n[Read exact text with tool_result_read call_id=%q]", tc.ID)
			}
		}
	}
	return llm.Message{Role: "tool", Content: content, ToolID: tc.ID, Images: images, BrowserEvidence: browserCall(tc.Name, tc.Args)}
}

func (e *Engine) executeToolCallPayload(ctx context.Context, tc llm.ToolCall) (payload []byte, err error) {
	// Registries already recover tool panics; this also covers delegation and
	// any registry that calls tools directly. Callers report err as the tool
	// result, so the run continues.
	defer func() {
		if r := recover(); r != nil {
			observability.LoggerWithTrace(ctx).Error().Str("tool", tc.Name).Interface("panic", r).Str("stack", string(debug.Stack())).Msg("engine_tool_panic")
			payload, err = nil, fmt.Errorf("tool %s panicked: %v", tc.Name, r)
		}
	}()
	meta := inputrequest.RunMetadataFromContext(ctx)
	if strings.TrimSpace(meta.ToolID) == "" && strings.TrimSpace(tc.ID) != "" {
		meta.ToolID = strings.TrimSpace(tc.ID)
		ctx = inputrequest.WithRunMetadata(ctx, meta)
	}
	decision := e.evaluateToolPolicy(ctx, tc)
	if !decision.Allowed {
		return policyBlockedPayload(decision), nil
	}
	// Composite tools dispatch nested calls through this dispatcher, which
	// applies the same policy check. Attach it here so no entry point can run
	// a composite tool without it.
	if tools.NestedToolDispatcherFromContext(ctx) == nil {
		ctx = tools.WithNestedToolDispatcher(ctx, e.nestedToolDispatcher())
	}
	if len(decision.Annotations) > 0 {
		observability.LoggerWithTrace(ctx).Info().Str("tool", tc.Name).Strs("policy_annotations", decision.Annotations).Strs("policy_ids", decision.MatchedIDs).Msg("policy_tool_call_annotated")
	}

	// Handle delegation as a first-class engine feature (not a tool).
	if e.canHandleNestedDelegation(tc.Name) {
		return e.runDelegatedTool(ctx, tc), nil
	}

	ctx = browser.WithCall(ctx, tc.ID)
	redactedArgs := observability.RedactJSON(tc.Args)
	if browserCall(tc.Name, tc.Args) {
		redactedArgs = []byte("{}")
	}
	event := observability.LoggerWithTrace(ctx).Info().Str("tool", tc.Name)
	if json.Valid(redactedArgs) {
		event = event.RawJSON("args", redactedArgs)
	} else {
		event = event.Str("args", string(redactedArgs)).Bool("args_json_valid", false)
	}
	event.Msg("engine_tool_call")
	registry := e.Tools
	if tc.Name == resultReadName {
		registry = e.resultRegistry(ctx)
	}
	payload, err = registry.Dispatch(ctx, tc.Name, tc.Args)
	if err == nil {
		recordToolChecks(ctx, e.ProjectID, tc, payload)
	}
	return payload, err
}

func (e *Engine) evaluateToolPolicy(ctx context.Context, tc llm.ToolCall) policy.Decision {
	if e == nil || e.PolicyEnforcer == nil {
		return policy.Decision{Allowed: true}
	}
	decision, err := e.PolicyEnforcer.Evaluate(ctx, policy.EvaluationRequest{
		TenantID:    e.UserID,
		UserID:      e.UserID,
		ProjectID:   e.ProjectID,
		ObjectiveID: e.ObjectiveID,
		Role:        e.AgentRole,
		ToolName:    tc.Name,
		Args:        tc.Args,
	})
	if err != nil {
		observability.LoggerWithTrace(ctx).Warn().Err(err).Str("tool", tc.Name).Msg("policy_tool_call_evaluation_failed")
		if tc.Name == "browser" || isAgentCall(tc.Name) || isTeamCall(tc.Name) {
			return policy.Decision{Allowed: false, Message: "Tool policy unavailable"}
		}
		return policy.Decision{Allowed: true}
	}
	if !decision.Allowed {
		observability.LoggerWithTrace(ctx).Warn().Str("tool", tc.Name).Str("policy_id", decision.RecordID).Str("message", decision.Message).Msg("policy_tool_call_blocked")
	}
	return decision
}

func isAgentCall(name string) bool {
	return name == "agent_call" || name == "ask_agent"
}

func isTeamCall(name string) bool {
	return name == "delegate_to_team"
}

func (e *Engine) canHandleNestedDelegation(name string) bool {
	if e == nil {
		return false
	}
	if isAgentCall(name) {
		return e.Delegator != nil
	}
	if isTeamCall(name) {
		return e.TeamDelegator != nil
	}
	return false
}

// DelegateTool routes calls originating outside the engine loop through the
// same scoped policy check and typed delegation as a nested tool call.
func (e *Engine) DelegateTool(ctx context.Context, tc llm.ToolCall) ([]byte, error) {
	if !e.canHandleNestedDelegation(tc.Name) {
		return nil, errors.New("delegation unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	payload, _ := e.nestedToolDispatcher()(ctx, tc.Name, tc.Args, tc.ID)
	return payload, nil
}

func (e *Engine) runDelegatedTool(ctx context.Context, tc llm.ToolCall) []byte {
	if !tools.AllowsDelegation(e.Tools, tc.Name) {
		return []byte(`{"ok":false,"error":"tool not allowed"}`)
	}
	if isTeamCall(tc.Name) {
		return e.runDelegatedTeam(ctx, tc)
	}
	return e.runDelegatedAgent(ctx, tc)
}

// delegatedProjectID resolves the project a delegated run is scoped to. A
// delegated run always executes as the engine's own user; a model-supplied
// project_id may only name the engine's current project, or pick one when the
// engine has none. Rejecting a mismatch, rather than silently replacing it,
// tells the model why the call did not run where it asked.
//
// A chat without a project carries memory's placeholder instead of an ID. No
// directory belongs to it, so the delegated run has no project either and keeps
// the caller's sandbox.
func (e *Engine) delegatedProjectID(ctx context.Context, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	current := strings.TrimSpace(e.ProjectID)
	if current == "" {
		return requested, nil
	}
	if requested != "" && requested != current {
		return "", fmt.Errorf("project_id %q does not match the current project; delegated runs stay in the current project", requested)
	}
	if checkedOut, _ := sandbox.ProjectIDFromContext(ctx); current == belief.DefaultProjectID && checkedOut != current {
		return "", nil
	}
	return current, nil
}

// Resolve both tool spellings before dispatch, including nested calls.
// A requested timeout may tighten the parent's deadline, never extend it.
func delegationContext(parent context.Context, ms, seconds int) (context.Context, context.CancelFunc, error) {
	if ms < 0 || seconds < 0 || int64(ms) > math.MaxInt64/int64(time.Millisecond) || int64(seconds) > math.MaxInt64/int64(time.Second) {
		return nil, nil, errors.New("invalid timeout")
	}
	limit := time.Duration(ms) * time.Millisecond
	if d := time.Duration(seconds) * time.Second; d > 0 && (limit == 0 || d < limit) {
		limit = d
	}
	if limit == 0 {
		return parent, func() {}, nil
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	return ctx, cancel, nil
}

// runDelegatedAgent executes an agent-to-agent handoff using the configured
// Delegator and wraps the output in the legacy tool payload shape so the
// parent loop can continue unchanged.
func (e *Engine) runDelegatedAgent(ctx context.Context, tc llm.ToolCall) []byte {
	var args struct {
		AgentName      string        `json:"agent_name"`
		To             string        `json:"to"`
		Prompt         string        `json:"prompt"`
		History        []llm.Message `json:"history"`
		EnableTools    *bool         `json:"enable_tools"`
		MaxSteps       int           `json:"max_steps"`
		TimeoutMS      int           `json:"timeout_ms"`
		TimeoutSeconds int           `json:"timeout_seconds"`
		ProjectID      string        `json:"project_id"`
	}
	if err := json.Unmarshal(tc.Args, &args); err != nil {
		return fmt.Appendf(nil, `{"ok":false,"error":%q}`, err.Error())
	}
	// Support both `agent_name` (internal) and `to` (ask_agent tool)
	if strings.TrimSpace(args.AgentName) == "" && strings.TrimSpace(args.To) != "" {
		args.AgentName = strings.TrimSpace(args.To)
	}
	if strings.TrimSpace(args.Prompt) == "" {
		return []byte(`{"ok":false,"error":"prompt is required"}`)
	}
	projectID, err := e.delegatedProjectID(ctx, args.ProjectID)
	if err != nil {
		return fmt.Appendf(nil, `{"ok":false,"error":%q}`, err.Error())
	}
	callID := tc.ID
	if strings.TrimSpace(callID) == "" {
		callID = fmt.Sprintf("agent-%d", time.Now().UnixNano())
	}
	req := DelegateRequest{
		AgentName:             strings.TrimSpace(args.AgentName),
		Prompt:                args.Prompt,
		History:               args.History,
		EnableTools:           args.EnableTools,
		MaxSteps:              args.MaxSteps,
		TimeoutSeconds:        args.TimeoutSeconds,
		ProjectID:             projectID,
		ObjectiveID:           strings.TrimSpace(e.ObjectiveID),
		SessionID:             e.SessionID,
		UserID:                e.UserID,
		CallID:                callID,
		ParentCallID:          tc.ID,
		Depth:                 e.AgentDepth + 1,
		DisableEvolvingMemory: e.DisableEvolvingMemory,
		DisableBeliefMemory:   e.DisableBeliefMemory,
	}
	ctx, cancel, err := delegationContext(ctx, args.TimeoutMS, args.TimeoutSeconds)
	if err != nil {
		return fmt.Appendf(nil, `{"ok":false,"error":%q}`, err.Error())
	}
	defer cancel()
	result, err := e.Delegator.Run(ctx, req, e.AgentTracer)
	if err != nil {
		return delegatedRunErrorJSON("agent", req.AgentName, err)
	}
	out := map[string]any{"ok": true, "agent": req.AgentName, "output": result}
	if b, err := json.Marshal(out); err == nil {
		return b
	}
	return []byte(result)
}

// runDelegatedTeam executes a team handoff using the configured TeamDelegator
// and wraps the output in the legacy delegate_to_team payload shape so the
// parent loop can continue unchanged.
func (e *Engine) runDelegatedTeam(ctx context.Context, tc llm.ToolCall) []byte {
	var args struct {
		Team           string        `json:"team"`
		Prompt         string        `json:"prompt"`
		History        []llm.Message `json:"history"`
		TimeoutMS      int           `json:"timeout_ms"`
		TimeoutSeconds int           `json:"timeout_seconds"`
		ProjectID      string        `json:"project_id"`
		ObjectiveID    string        `json:"objective_id"`
		SessionID      string        `json:"session_id"`
	}
	if err := json.Unmarshal(tc.Args, &args); err != nil {
		return fmt.Appendf(nil, `{"ok":false,"error":%q}`, err.Error())
	}
	teamName := strings.TrimSpace(args.Team)
	if teamName == "" {
		return []byte(`{"ok":false,"error":"team is required"}`)
	}
	if strings.TrimSpace(args.Prompt) == "" {
		return []byte(`{"ok":false,"error":"prompt is required"}`)
	}
	projectID, err := e.delegatedProjectID(ctx, args.ProjectID)
	if err != nil {
		return fmt.Appendf(nil, `{"ok":false,"error":%q}`, err.Error())
	}
	// The engine's own scope wins; arguments only fill values it lacks.
	objectiveID := cmp.Or(strings.TrimSpace(e.ObjectiveID), strings.TrimSpace(args.ObjectiveID))
	sessionID := cmp.Or(strings.TrimSpace(e.SessionID), strings.TrimSpace(args.SessionID))
	callID := strings.TrimSpace(tc.ID)
	if callID == "" {
		callID = fmt.Sprintf("team-%d", time.Now().UnixNano())
	}
	req := TeamDelegateRequest{
		TeamName:              teamName,
		Prompt:                args.Prompt,
		History:               args.History,
		TimeoutSeconds:        args.TimeoutSeconds,
		TimeoutMS:             args.TimeoutMS,
		ProjectID:             projectID,
		ObjectiveID:           objectiveID,
		SessionID:             sessionID,
		UserID:                e.UserID,
		CallID:                callID,
		ParentCallID:          tc.ID,
		Depth:                 e.AgentDepth + 1,
		DisableEvolvingMemory: e.DisableEvolvingMemory,
		DisableBeliefMemory:   e.DisableBeliefMemory,
	}
	ctx, cancel, err := delegationContext(ctx, args.TimeoutMS, args.TimeoutSeconds)
	if err != nil {
		return fmt.Appendf(nil, `{"ok":false,"error":%q}`, err.Error())
	}
	defer cancel()
	result, err := e.TeamDelegator.RunTeam(ctx, req, e.AgentTracer)
	if err != nil {
		return delegatedRunErrorJSON("team", req.TeamName, err)
	}
	out := map[string]any{
		"ok":   true,
		"team": req.TeamName,
		"response": map[string]any{
			"result": result,
		},
	}
	if b, err := json.Marshal(out); err == nil {
		return b
	}
	return []byte(result)
}

func delegatedRunErrorJSON(kind, name string, err error) []byte {
	payload := map[string]any{
		"ok":    false,
		kind:    name,
		"error": err.Error(),
	}
	switch {
	case errors.Is(err, context.Canceled):
		payload["error"] = "delegated run cancelled"
		payload["error_code"] = "delegated_run_cancelled"
		payload["cancelled"] = true
	case errors.Is(err, context.DeadlineExceeded):
		payload["error_code"] = "delegated_run_timeout"
		payload["timed_out"] = true
	case errors.Is(err, ErrMaxStepsExceeded):
		payload["error_code"] = "delegated_run_max_steps"
		payload["max_steps_exceeded"] = true
	}
	if b, marshalErr := json.Marshal(payload); marshalErr == nil {
		return b
	}
	return fmt.Appendf(nil, `{"ok":false,%q:%q,"error":%q}`, kind, name, payload["error"])
}

func (e *Engine) toolTitle(name string) string {
	return tools.ToolTitle(e.Tools, name)
}

func browserCall(name string, args []byte) bool {
	if name == "browser" {
		return true
	}
	if name != "multi_tool_use_parallel" && name != "multi_tool_use.parallel" {
		return false
	}
	var uses struct {
		Tools []struct {
			Name string `json:"recipient_name"`
		} `json:"tool_uses"`
	}
	if json.Unmarshal(args, &uses) != nil || len(uses.Tools) == 0 {
		return true
	}
	for _, u := range uses.Tools {
		// Other accepted spellings (name, tool and tool_name) have no
		// recipient_name. Keep ambiguous batches private as well.
		if u.Name == "" || strings.Contains(u.Name, "browser") {
			return true
		}
	}
	return false
}

// Never pass page observations, images, or draft arguments to persistence
// callbacks. The provider receives the unmodified run-local message.
func browserSafeEvent(m llm.Message) llm.Message {
	if m.BrowserEvidence {
		m.Content = `{"browser":"private observation"}`
		m.Images = nil
	}
	for _, c := range m.ToolCalls {
		if browserCall(c.Name, c.Args) {
			m.ToolCalls = append([]llm.ToolCall(nil), m.ToolCalls...)
			for i, call := range m.ToolCalls {
				m.ToolCalls[i].Args = safeBrowserArgs(call.Name, call.Args)
			}
			break
		}
	}
	return m
}
func safeBrowserArgs(name string, args []byte) []byte {
	if browserCall(name, args) {
		return []byte("{}")
	}
	return args
}

func (e *Engine) emitToolResult(name string, args []byte, result []byte, toolID string) {
	if browserCall(name, args) {
		args = []byte("{}")
		if isToolErrorPayload(string(result)) {
			result = []byte(`{"error":"browser operation failed"}`)
		} else {
			result = []byte(`{"browser":"private observation"}`)
		}
	}
	if e.OnToolWithTitle != nil {
		e.OnToolWithTitle(name, e.toolTitle(name), args, result, toolID)
		return
	}
	if e.OnTool != nil {
		e.OnTool(name, args, result, toolID)
	}
}
