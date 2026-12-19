package observability

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/trace"

	"manifold/internal/signals"
)

const maxLogInput = 64 << 10

// Only values in this struct can cross the diagnostics boundary. In particular,
// model names, exception text, raw data, browser state and HTTP fields never do.
type logRecord struct {
	charge      charge   // aggregate only, never serialized
	Active      *float64 `json:"active_ms,omitempty"`
	QueueWait   *float64 `json:"queue_wait_ms,omitempty"`
	HumanWait   *float64 `json:"human_wait_ms,omitempty"`
	Interrupted *float64 `json:"interrupted_ms,omitempty"`
	Resumed     bool     `json:"resumed,omitempty"`

	Driver    signals.BrowserDriver `json:"browser_driver,omitempty"`
	Action    signals.BrowserAction `json:"browser_action,omitempty"`
	Partial   bool                  `json:"partial,omitempty"`
	Stale     bool                  `json:"stale,omitempty"`
	Tool      signals.ToolClass     `json:"tool_class,omitempty"`
	Usage     signals.UsageState    `json:"usage_state,omitempty"`
	Input     int64                 `json:"input_tokens,omitempty"`
	Output    int64                 `json:"output_tokens,omitempty"`
	Cached    int64                 `json:"cached_tokens,omitempty"`
	Reasoning int64                 `json:"reasoning_tokens,omitempty"`
	Decision  string                `json:"decision,omitempty"`
	// Cost is the estimate made when the attempt was recorded, using the
	// rates then in effect. It is never recomputed.
	Cost      *float64               `json:"estimated_cost,omitempty"`
	Currency  string                 `json:"cost_currency,omitempty"`
	Request   *requestEstimate       `json:"request_estimates,omitempty"`
	Schema    int                    `json:"schema_version"`
	Time      time.Time              `json:"time"`
	Level     string                 `json:"level"`
	Event     signals.Name           `json:"event"`
	Component string                 `json:"component"`
	Message   string                 `json:"message"`
	EventID   string                 `json:"event_id"`
	Version   string                 `json:"app_version"`
	BootID    string                 `json:"boot_id"`
	Run       string                 `json:"run_id,omitempty"`
	Task      string                 `json:"task_id,omitempty"`
	Attempt   int                    `json:"attempt,omitempty"`
	Operation signals.Operation      `json:"operation,omitempty"`
	Trace     string                 `json:"trace_id,omitempty"`
	Span      string                 `json:"span_id,omitempty"`
	Parent    string                 `json:"parent_span_id,omitempty"`
	Outcome   signals.Outcome        `json:"outcome,omitempty"`
	Duration  *float64               `json:"duration_ms,omitempty"`
	Error     signals.ErrorCode      `json:"error_code,omitempty"`
	Retryable bool                   `json:"retryable,omitempty"`
	Recovery  signals.RecoveryAction `json:"recovery_action,omitempty"`
	Phase     signals.LaunchPhase    `json:"phase,omitempty"`
	Step      signals.SetupStep      `json:"step,omitempty"`
	State     signals.RunState       `json:"state,omitempty"`
	Provider  signals.ProviderFamily `json:"provider,omitempty"`
	Slot      signals.ModelSlot      `json:"model_slot,omitempty"`
	Call      string                 `json:"call_id,omitempty"`
	Try       int                    `json:"provider_try,omitempty"`
	// Attempt detail: sizes and fixed categories only.
	LogicalStep  int                      `json:"logical_step,omitempty"`
	StepTry      int                      `json:"step_try,omitempty"`
	VisibleChars int64                    `json:"visible_chars,omitempty"`
	PendingCalls int64                    `json:"pending_tool_calls,omitempty"`
	ArgBytes     int64                    `json:"tool_argument_bytes,omitempty"`
	Terminal     signals.TerminalEvent    `json:"terminal_event,omitempty"`
	Stop         signals.StopReason       `json:"stop_reason,omitempty"`
	Limit        signals.OutputLimitKind  `json:"output_limit_kind,omitempty"`
	Strategy     signals.RecoveryStrategy `json:"recovery_strategy,omitempty"`
	Idle         *float64                 `json:"provider_idle_ms,omitempty"`
	Reason       signals.InterruptReason  `json:"interrupt_reason,omitempty"`
}

var (
	bootID         = signals.NewID("b")
	versionPattern = regexp.MustCompile(`^v?[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}(?:-(?:alpha|beta|rc)[.0-9]{0,8})?$`)
	appVersion     = buildVersion()
	opaquePattern  = regexp.MustCompile(`^(?:(?:ev|b|run|r|task|t|call)_[0-9a-f]{16,32}|[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12})$`)
)

func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && versionPattern.MatchString(info.Main.Version) {
		return info.Main.Version
	}
	return "dev"
}

// Keep a join key for older identifiers without repeating user-selected names.
func opaque(prefix, id string) string {
	if id == "" || opaquePattern.MatchString(id) {
		return id
	}
	digest := sha256.Sum256([]byte(id))
	return prefix + "_" + hex.EncodeToString(digest[:16])
}

func logCorrelation(ctx context.Context) signals.Correlation {
	c := signals.CorrelationFrom(ctx)
	if ctx != nil && c.TraceID == "" {
		if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
			c.TraceID, c.SpanID = sc.TraceID().String(), sc.SpanID().String()
		}
	}
	return c
}

type description struct{ component, message string }

var descriptions = map[signals.Name]description{
	"browser.unavailable":           {"browser", "Managed browsing unavailable"},
	signals.NameBrowserEnded:        {"browser", "Browser activity ended."},
	signals.NameToolEnded:           {"tools", "Tool dispatch ended."},
	"mcp.auth.required":             {"mcp", "Sign in to connect the MCP server."},
	"mcp.refresh.failed":            {"mcp", "MCP credential refresh failed."},
	"mcp.register.failed":           {"mcp", "MCP server registration failed."},
	"mcp.registered":                {"mcp", "MCP server registered."},
	"mcp.cleanup.failed":            {"mcp", "MCP server cleanup failed."},
	signals.NameWindowHidden:        {"desktop", "Window hidden."},
	signals.NameWindowShown:         {"desktop", "Window shown."},
	signals.NameLaunchForwarded:     {"desktop", "Another launch reached this app."},
	signals.NameTrayUnavailable:     {"desktop", "System tray unavailable."},
	signals.NameShutdownStarted:     {"desktop", "Shutting down the app."},
	signals.NameSleepStarted:        {"desktop", "System going to sleep."},
	signals.NameWakeObserved:        {"desktop", "System woke up."},
	signals.NameLaunchStarted:       {"desktop", "Starting the app."},
	signals.NameLaunchPhaseEnded:    {"desktop", "Startup phase ended."},
	signals.NameLaunchEnded:         {"desktop", "Startup ended."},
	signals.NameSetupStepEnded:      {"setup", "Setup step ended."},
	signals.NameRunStarted:          {"agent", "Run accepted."},
	signals.NameRunStateChanged:     {"agent", "Run state changed."},
	signals.NameRunFirstVisible:     {"ui", "First response displayed."},
	signals.NameRunEnded:            {"agent", "Run ended."},
	signals.NameRunInterrupted:      {"agent", "Run interrupted; it will continue from its last checkpoint."},
	signals.NameAttemptStarted:      {"llm", "Provider request sent."},
	signals.NameAttemptFirstContent: {"llm", "First provider content received."},
	signals.NameAttemptEnded:        {"llm", "Provider attempt ended."},
	"app.profile.busy":              {"desktop", "Manifold is starting or quitting. Try opening it again shortly."},
	"app.host.panic":                {"desktop", "The desktop host stopped unexpectedly. Restart Manifold and review diagnostics."},
	"app.start.failed":              {"desktop", "Manifold could not start. Open recovery to check storage and settings."},
	"diagnostics.legacy":            {"runtime", "Runtime activity recorded."},
	"diagnostics.library":           {"runtime", "Library activity sampled. Message content omitted."},
	"diagnostics.invalid":           {"runtime", "Discarded an unreadable diagnostic record."},
	"diagnostics.file.failed":       {"diagnostics", "The log file is unavailable. Using fallback logging."},
	"runtime.listening":             {"runtime", "Private runtime started."},
	"runtime.export.failed":         {"diagnostics", "Telemetry export is unavailable. Local diagnostics remain available."},
	"runtime.summary.failed":        {"agent", "Conversation summary failed."},
	"runtime.request":               {"llm", "Model request recorded."},
	"media.save.failed":             {"storage", "Generated media could not be saved. Check the workspace folder and available space."},
	"runtime.capture.failed":        {"llm", "The request inspector could not save a snapshot. The model request can continue."},
	"runtime.evaluation":            {"memory", "Memory evaluation recorded."},
}

// Only explicitly reviewed, fixed legacy messages get a specific description.
var legacyEvents = map[string]signals.Name{
	"agentd listening": "runtime.listening",
	"otel init failed, continuing without observability": "runtime.export.failed",
	"summary_failed":              "runtime.summary.failed",
	"llm_request":                 "runtime.request",
	"build_llm_request_payload":   "runtime.capture.failed",
	"store_llm_request":           "runtime.capture.failed",
	"save_generated_media_failed": "media.save.failed",
	"jev_evaluation":              "runtime.evaluation",
}

// requestEstimate is the estimated make-up of one provider request. The keys
// match request_token_estimates in the chat stream. It is never added to
// measured usage, and SavedToolResults is never subtracted from it.
type requestEstimate struct {
	Images              int64 `json:"images"`
	ToolSchemas         int64 `json:"tool_schemas"`
	ToolArguments       int64 `json:"tool_arguments"`
	FreshToolResults    int64 `json:"fresh_tool_results"`
	ReplayedToolResults int64 `json:"replayed_tool_results"`
	SavedToolResults    int64 `json:"saved_tool_result_tokens"`
}

// maxEstimate bounds a single request estimate. Larger values are corrupt.
const maxEstimate = 1 << 40

func newRequestEstimate(c signals.Composition) *requestEstimate {
	if !c.Estimated {
		return nil
	}
	return &requestEstimate{c.Images, c.ToolSchemas, c.ToolArguments, c.FreshToolResults, c.ReplayedToolResults, c.SavedToolResults}
}

func (e *requestEstimate) valid() bool {
	for _, n := range []int64{e.Images, e.ToolSchemas, e.ToolArguments, e.FreshToolResults, e.ReplayedToolResults, e.SavedToolResults} {
		if n < 0 || n > maxEstimate {
			return false
		}
	}
	return true
}

// setCharge publishes the estimate frozen at record time.
func (r *logRecord) setCharge(c charge) {
	r.charge = c
	r.Cost, r.Currency = nil, ""
	if c.currency != "" {
		r.Cost, r.Currency = new(c.amount), c.currency
	}
}

func (r *logRecord) classify() {
	d, ok := descriptions[r.Event]
	if !ok {
		r.Event = "diagnostics.legacy"
		d = descriptions[r.Event]
	}
	if r.Event != "runtime.evaluation" || (r.Decision != "keep" && r.Decision != "discard") {
		r.Decision = ""
	}
	r.Component, r.Message = d.component, d.message
	r.Schema = signals.SchemaVersion
	r.Recovery = r.Error.RecoveryAction()
}

func (r *logRecord) finish(outcome signals.Outcome, code signals.ErrorCode, retry bool, d time.Duration) {
	r.Outcome, r.Error, r.Retryable = outcome, code, retry
	r.elapsed(d)
	if outcome == signals.OutcomeFailed || outcome == signals.OutcomeTimeout {
		r.Level = "error"
		if retry {
			r.Level = "warn"
		}
	}
}

// Older or interrupted runs may have no breakdown. An omitted part is
// unavailable and must not be presented as a measured zero.
func partMilliseconds(d time.Duration) *float64 {
	if d <= 0 {
		return nil
	}
	return new(float64(d) / float64(time.Millisecond))
}

func (r *logRecord) validPart(ms *float64) *float64 {
	if r.Event != signals.NameRunEnded || r.Duration == nil || ms == nil || *ms <= 0 || *ms > *r.Duration {
		return nil
	}
	return ms
}

func (r *logRecord) elapsed(d time.Duration) {
	ms := float64(d) / float64(time.Millisecond)
	r.Duration = &ms
}

func (r *logRecord) provider(a signals.AttemptRef) {
	r.Call, r.Try = opaque("call", a.Call), a.Try
	r.Provider, r.Slot = a.Provider, a.Slot
}

func signalRecord(ctx context.Context, e signals.Event) (logRecord, bool) {
	c := logCorrelation(ctx)
	now := time.Now().UTC()
	if signals.Validate(signals.Entry{Time: now, Correlation: c, Event: e}) != nil {
		return logRecord{}, false
	}
	r := logRecord{Time: now, Event: e.Name(), Level: "info", EventID: signals.NewID("ev"), BootID: bootID, Version: appVersion,
		Run: opaque("run", c.RunID), Task: opaque("task", c.TaskID), Attempt: c.Attempt, Operation: c.Operation,
		Trace: c.TraceID, Span: c.SpanID, Parent: c.ParentSpanID}
	switch event := e.(type) {
	case signals.WakeObserved:
		if event.Duration > 0 {
			r.elapsed(event.Duration)
		}
	case signals.LaunchPhaseEnded:
		r.Phase = event.Phase
		r.finish(event.Outcome, event.Error, false, event.Duration)
	case signals.LaunchEnded:
		r.finish(event.Outcome, event.Error, false, event.Duration)
	case signals.SetupStepEnded:
		r.Step = event.Step
		r.finish(event.Outcome, event.Error, event.Retryable, event.Duration)
	case signals.RunStateChanged:
		r.State = event.State
	case signals.RunInterrupted:
		r.Reason = event.Reason
		r.Level = "warn"
	case signals.RunFirstVisible:
		r.elapsed(event.Duration)
	case signals.RunEnded:
		r.finish(event.Outcome, event.Error, false, event.Wall)
		r.Resumed = event.Resumed
		r.Active = partMilliseconds(event.Active)
		r.QueueWait = partMilliseconds(event.QueueWait)
		r.HumanWait = partMilliseconds(event.HumanWait)
		r.Interrupted = partMilliseconds(event.Interrupted)
	case signals.BrowserEnded:
		r.Driver, r.Action, r.Partial, r.Stale = event.Driver, event.Action, event.Partial, event.Stale
		r.finish(event.Outcome, "", false, event.Duration)
	case signals.ToolEnded:
		r.Tool = event.Class
		r.finish(event.Outcome, event.Error, false, event.Duration)
	case signals.AttemptStarted:
		r.provider(event.Attempt)
	case signals.AttemptFirstContent:
		r.provider(event.Attempt)
		r.elapsed(event.Duration)
	case signals.AttemptEnded:
		r.Usage = event.Usage.Kind()
		r.Input, r.Output = event.Usage.Input, event.Usage.Output
		r.Cached, r.Reasoning = event.Usage.Cached, event.Usage.Reasoning
		r.Request = newRequestEstimate(event.Composition)
		d := event.Detail
		r.LogicalStep, r.StepTry = d.Step, d.StepTry
		r.VisibleChars, r.PendingCalls, r.ArgBytes = d.VisibleChars, d.PendingToolCalls, d.ToolArgumentBytes
		r.Terminal, r.Stop, r.Limit, r.Strategy = d.Terminal, d.Stop, d.Limit, d.Recovery
		if d.Idle > 0 {
			r.Idle = new(float64(d.Idle) / float64(time.Millisecond))
		}
		r.provider(event.Attempt)
		r.finish(event.Outcome, event.Error, event.Retryable, event.Duration)
	}
	r.classify()
	return r, true
}

func (r logRecord) line() []byte {
	raw, _ := json.Marshal(r)
	return append(raw, '\n')
}

// decodeLogRecord accepts a record in which some field has another type, such
// as the agent engine's numeric "step". The decoder skips only that field and
// the projection below discards anything it does not recognize anyway.
func decodeLogRecord(line []byte, r *logRecord) bool {
	err := json.Unmarshal(line, r)
	var mismatch *json.UnmarshalTypeError
	if err == nil {
		return true
	}
	// A bare string or number is a type error too, but not a record.
	return errors.As(err, &mismatch) && mismatch.Field != ""
}

// SanitizeLogLine decodes one untrusted legacy or current line. It returns one
// bounded JSON line with a fixed description even for plain text and broken
// JSON. The same projection protects the process viewer, files and OTLP.
func SanitizeLogLine(line []byte) []byte {
	var r logRecord
	if len(line) > maxLogInput || !decodeLogRecord(line, &r) {
		r = logRecord{Event: "diagnostics.invalid", Level: "warn"}
	}
	if r.Time.IsZero() || r.Time.UTC().Year() < 1 || r.Time.UTC().Year() > 9999 {
		r.Time = time.Now().UTC()
	}
	r.Time = r.Time.UTC()
	if r.Event == "" {
		r.Event = legacyEvents[r.Message]
	}
	switch r.Level {
	case "debug", "info", "warn", "error":
	case "warning":
		r.Level = "warn"
	case "fatal", "panic":
		r.Level = "error"
	default:
		r.Level = "info"
	}
	if !opaquePattern.MatchString(r.EventID) {
		r.EventID = signals.NewID("ev")
	}
	if !opaquePattern.MatchString(r.BootID) {
		r.BootID = bootID
	}
	if !versionPattern.MatchString(r.Version) {
		r.Version = appVersion
	}
	c := signals.CorrelationFrom(signals.WithCorrelation(context.Background(), signals.Correlation{
		RunID: r.Run, TaskID: r.Task, Attempt: r.Attempt, Operation: r.Operation, TraceID: r.Trace, SpanID: r.Span, ParentSpanID: r.Parent,
	}))
	r.Run, r.Task, r.Attempt, r.Operation = opaque("run", c.RunID), opaque("task", c.TaskID), c.Attempt, c.Operation
	r.Trace, r.Span, r.Parent = c.TraceID, c.SpanID, c.ParentSpanID
	if !r.Error.Valid() {
		r.Error = ""
	}
	if !r.Outcome.Valid() {
		r.Outcome = ""
	}
	if !r.Phase.Valid() {
		r.Phase = ""
	}
	if !r.Step.Valid() {
		r.Step = ""
	}
	if !r.State.Valid() {
		r.State = ""
	}
	if r.Event != signals.NameBrowserEnded || !r.Driver.Valid() || !r.Action.Valid() {
		r.Driver, r.Action, r.Partial, r.Stale = "", "", false, false
	}
	if !r.Tool.Valid() {
		r.Tool = ""
	}
	if !r.Provider.Valid() {
		r.Provider = ""
	}
	if r.Event != signals.NameAttemptEnded || !r.Usage.Valid() || r.Input < 0 || r.Output < 0 || r.Cached < 0 || r.Reasoning < 0 || r.Cached > r.Input || r.Reasoning > r.Output || r.Usage == signals.UsageUnavailable && (r.Input != 0 || r.Output != 0) {
		r.Usage = ""
		r.Input, r.Output, r.Cached, r.Reasoning = 0, 0, 0, 0
	}
	if r.Event != signals.NameAttemptEnded || r.Request != nil && !r.Request.valid() {
		r.Request = nil
	}
	if r.Event != signals.NameAttemptEnded || r.Usage != signals.UsageMeasured || r.Cost == nil || !currencyPattern.MatchString(r.Currency) ||
		math.IsNaN(*r.Cost) || math.IsInf(*r.Cost, 0) || *r.Cost < 0 || *r.Cost > 1e12 {
		r.Cost, r.Currency = nil, ""
	}
	if !r.Slot.Valid() {
		r.Slot = ""
	}
	const maxDetail = 1 << 40
	if r.Event != signals.NameAttemptEnded || r.LogicalStep < 0 || r.StepTry < 0 || r.VisibleChars < 0 || r.PendingCalls < 0 || r.ArgBytes < 0 ||
		r.LogicalStep > maxDetail || r.StepTry > maxDetail || r.VisibleChars > maxDetail || r.PendingCalls > maxDetail || r.ArgBytes > maxDetail {
		r.LogicalStep, r.StepTry, r.VisibleChars, r.PendingCalls, r.ArgBytes = 0, 0, 0, 0, 0
	}
	if r.Event != signals.NameAttemptEnded || !r.Terminal.Valid() {
		r.Terminal = ""
	}
	if r.Event != signals.NameAttemptEnded || !r.Stop.Valid() {
		r.Stop = ""
	}
	if r.Event != signals.NameAttemptEnded || !r.Limit.Valid() {
		r.Limit = ""
	}
	if r.Event != signals.NameAttemptEnded || !r.Strategy.Valid() {
		r.Strategy = ""
	}
	if r.Event != signals.NameAttemptEnded || r.Idle != nil && (*r.Idle < 0 || *r.Idle > 1e13) {
		r.Idle = nil
	}
	if r.Event != signals.NameRunInterrupted || !r.Reason.Valid() {
		r.Reason = ""
	}
	if r.Duration != nil && (*r.Duration < 0 || *r.Duration > 1e13) {
		r.Duration = nil
	}
	if r.Event != signals.NameRunEnded {
		r.Resumed = false
	}
	r.Active = r.validPart(r.Active)
	r.QueueWait = r.validPart(r.QueueWait)
	r.HumanWait = r.validPart(r.HumanWait)
	if !r.Resumed {
		r.Interrupted = nil
	} else {
		r.Interrupted = r.validPart(r.Interrupted)
	}
	if !signals.ValidID(r.Call) || r.Try < 1 || r.Try > 1<<20 {
		r.Call, r.Try = "", 0
	} else {
		r.Call = opaque("call", r.Call)
	}
	r.classify()
	return r.line()
}
