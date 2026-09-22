package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"manifold/internal/observability"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	otelmetric "go.opentelemetry.io/otel/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var (
	mu                   sync.RWMutex
	enablePayloadLogging = false
	enableRawPromptLogs  = false
	truncateBytes        = 0 // 0 means no truncation
)

type userIDKey struct{}

// WithUserID returns a derived context that tags subsequent LLM spans/metrics
// with the given user ID. This is used to scope observability data per user.
func WithUserID(ctx context.Context, userID int64) context.Context {
	if userID == 0 {
		return ctx
	}
	return context.WithValue(ctx, userIDKey{}, userID)
}

func userIDFromContext(ctx context.Context) (int64, bool) {
	if ctx == nil {
		return 0, false
	}
	v := ctx.Value(userIDKey{})
	if v == nil {
		return 0, false
	}
	id, ok := v.(int64)
	return id, ok
}

// endUserIDAttr is the OTel attribute key used to tag spans with the
// authenticated user. This aligns with OpenTelemetry semantic conventions.
const endUserIDAttr = "enduser.id"

// RecordTokenMetricsFromContext records token usage and attributes it to the
// user in ctx (if present). This enables per-user token aggregation in
// backends like ClickHouse.
func RecordTokenMetricsFromContext(ctx context.Context, model string, promptTokens, completionTokens int) {
	if model == "" || (promptTokens == 0 && completionTokens == 0) {
		return
	}
	// Emit exactly one OTel counter series per call: (llm.model) or
	// (llm.model, enduser.id). Emitting a second series without the user
	// attribute double-counted every request in token aggregations.
	if uid, ok := userIDFromContext(ctx); ok && uid != 0 {
		recordTokenMetrics(model, promptTokens, completionTokens, timeNow(), attribute.String(endUserIDAttr, fmt.Sprint(uid)))
		return
	}
	recordTokenMetrics(model, promptTokens, completionTokens, timeNow())
}

var (
	tokenOnce         sync.Once
	promptCounter     otelmetric.Int64Counter
	completionCounter otelmetric.Int64Counter
	totalsMu          sync.RWMutex
	modelTotals       = map[string]struct{ Prompt, Completion int64 }{}
	modelBuckets      = map[string]map[int64]*tokenBucket{}
)

const (
	llmTracerName         = "internal/llm"
	tokenBucketResolution = time.Minute
	tokenBucketRetention  = 45 * 24 * time.Hour
	traceRetention        = 45 * 24 * time.Hour
)

// In-process trace buffer limits. The defaults preserve historical behavior;
// ConfigureLocalBuffers wires the obs.local.maxTraces / maxSpansPerTrace config
// knobs in at startup.
var (
	maxTraceEntries  = 2000
	maxSpansPerTrace = 256
)

type tokenBucket struct {
	Prompt     int64
	Completion int64
}

var timeNow = time.Now

// TraceSnapshot represents a completed LLM span for UI consumption.
type TraceSnapshot struct {
	TraceID          string `json:"traceId,omitempty"`
	Name             string `json:"name"`
	Model            string `json:"model,omitempty"`
	Status           string `json:"status"`
	DurationMillis   int64  `json:"durationMillis"`
	Timestamp        int64  `json:"timestamp"`
	PromptTokens     int64  `json:"promptTokens,omitempty"`
	CompletionTokens int64  `json:"completionTokens,omitempty"`
	TotalTokens      int64  `json:"totalTokens,omitempty"`
}

type traceRecord struct {
	snapshot   TraceSnapshot
	recordedAt time.Time
}

var (
	tracesMu     sync.RWMutex
	traceRecords []traceRecord

	traceAttachMu         sync.Mutex
	attachedTraceProvider *sdktrace.TracerProvider
)

// ensureTokenInstruments lazily initializes OTel instruments once a provider
// has been installed (InitOTel should run before first use in normal startup).
func ensureTokenInstruments() {
	tokenOnce.Do(func() {
		m := otel.Meter("internal/llm")
		var err error
		promptCounter, err = m.Int64Counter("llm.prompt_tokens", otelmetric.WithDescription("Cumulative prompt tokens by model"))
		if err != nil {
			// leave zero-value counter (no-op) if creation fails
		}
		completionCounter, err = m.Int64Counter("llm.completion_tokens", otelmetric.WithDescription("Cumulative completion tokens by model"))
		if err != nil {
		}
	})
}

// ensureTraceProcessor attaches the in-memory trace recorder to the current
// TracerProvider. It re-attaches whenever the current SDK provider differs from
// the one it last attached to, so a provider installed after the first LLM call
// (e.g. InitOTel running late) still receives the recorder. When no SDK
// provider exists yet, a private one keeps local trace snapshots working.
func ensureTraceProcessor() {
	traceAttachMu.Lock()
	defer traceAttachMu.Unlock()
	tp, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider)
	if !ok {
		if attachedTraceProvider != nil {
			return
		}
		tp = sdktrace.NewTracerProvider()
		otel.SetTracerProvider(tp)
	}
	if tp == attachedTraceProvider {
		return
	}
	tp.RegisterSpanProcessor(&llmTraceProcessor{})
	attachedTraceProvider = tp
}

// recordTokenMetrics updates in-process token totals and emits the OTel counter
// series identified by model plus any extra attributes (e.g. enduser.id).
func recordTokenMetrics(model string, promptTokens, completionTokens int, ts time.Time, extraAttrs ...attribute.KeyValue) {
	if model == "" || (promptTokens == 0 && completionTokens == 0) {
		return
	}
	ensureTokenInstruments()
	ctx := context.Background()
	attrs := make([]attribute.KeyValue, 0, 1+len(extraAttrs))
	attrs = append(attrs, attribute.String("llm.model", model))
	attrs = append(attrs, extraAttrs...)
	if promptCounter != nil && promptTokens > 0 {
		promptCounter.Add(ctx, int64(promptTokens), otelmetric.WithAttributes(attrs...))
	}
	if completionCounter != nil && completionTokens > 0 {
		completionCounter.Add(ctx, int64(completionTokens), otelmetric.WithAttributes(attrs...))
	}
	ts = ts.UTC()
	p := int64(promptTokens)
	c := int64(completionTokens)
	totalsMu.Lock()
	cur := modelTotals[model]
	cur.Prompt += p
	cur.Completion += c
	modelTotals[model] = cur
	if p > 0 || c > 0 {
		updateTokenBucketsLocked(model, ts, p, c)
	}
	totalsMu.Unlock()
}

// TokenTotal represents cumulative token counts per model since process start.
type TokenTotal struct {
	Model      string `json:"model"`
	Prompt     int64  `json:"prompt"`
	Completion int64  `json:"completion"`
	Total      int64  `json:"total"`
}

// TokenTotalsForWindow returns token aggregates limited to the requested
// window. When the requested window exceeds in-memory retention, the applied
// window in the return value reflects the actually covered duration.
func TokenTotalsForWindow(window time.Duration) ([]TokenTotal, time.Duration) {
	totalsMu.RLock()
	defer totalsMu.RUnlock()

	if window <= 0 {
		out := make([]TokenTotal, 0, len(modelTotals))
		for model, v := range modelTotals {
			out = append(out, TokenTotal{Model: model, Prompt: v.Prompt, Completion: v.Completion, Total: v.Prompt + v.Completion})
		}
		sortTokenTotals(out)
		return out, 0
	}

	now := timeNow().UTC()
	cutoffKey := bucketKey(now.Add(-window))

	out := make([]TokenTotal, 0, len(modelBuckets))
	var earliestIncludedKey int64
	hasIncluded := false

	for model, buckets := range modelBuckets {
		var prompt, completion int64
		for key, bucket := range buckets {
			if key < cutoffKey {
				continue
			}
			prompt += bucket.Prompt
			completion += bucket.Completion
			if !hasIncluded || key < earliestIncludedKey {
				earliestIncludedKey = key
				hasIncluded = true
			}
		}
		if prompt == 0 && completion == 0 {
			continue
		}
		out = append(out, TokenTotal{
			Model:      model,
			Prompt:     prompt,
			Completion: completion,
			Total:      prompt + completion,
		})
	}
	sortTokenTotals(out)

	applied := window
	if hasIncluded {
		nowKey := bucketKey(now)
		if nowKey >= earliestIncludedKey {
			available := time.Duration(nowKey-earliestIncludedKey)*time.Second + tokenBucketResolution
			if available < applied {
				applied = available
			}
		}
	}

	return out, applied
}

func updateTokenBucketsLocked(model string, ts time.Time, prompt, completion int64) {
	key := bucketKey(ts)
	buckets := modelBuckets[model]
	if buckets == nil {
		buckets = make(map[int64]*tokenBucket)
		modelBuckets[model] = buckets
	}
	bucket := buckets[key]
	if bucket == nil {
		bucket = &tokenBucket{}
		buckets[key] = bucket
	}
	bucket.Prompt += prompt
	bucket.Completion += completion

	cutoffKey := bucketKey(ts.Add(-tokenBucketRetention))
	for k := range buckets {
		if k < cutoffKey {
			delete(buckets, k)
		}
	}

	if len(buckets) == 0 {
		delete(modelBuckets, model)
	}
}

func bucketKey(ts time.Time) int64 {
	return ts.Truncate(tokenBucketResolution).Unix()
}

func sortTokenTotals(totals []TokenTotal) {
	sort.Slice(totals, func(i, j int) bool {
		if totals[i].Total == totals[j].Total {
			return totals[i].Model < totals[j].Model
		}
		return totals[i].Total > totals[j].Total
	})
}

// ConfigureLocalBuffers applies the obs.local buffer limits to the in-process
// trace buffer: maxTraces caps retained trace snapshots and maxSpansPerTrace
// caps how many spans are retained for a single trace. Non-positive values
// leave the corresponding limit unchanged.
func ConfigureLocalBuffers(maxTraces, maxSpans int) {
	tracesMu.Lock()
	defer tracesMu.Unlock()
	if maxTraces > 0 {
		maxTraceEntries = maxTraces
	}
	if maxSpans > 0 {
		maxSpansPerTrace = maxSpans
	}
}

// ConfigureLogging sets global behavior for prompt/response logging.
// Call this once at startup with values from the main config.
func ConfigureLogging(enable bool, rawPrompts bool, truncate int) {
	mu.Lock()
	defer mu.Unlock()
	enablePayloadLogging = enable
	enableRawPromptLogs = enable && rawPrompts
	truncateBytes = truncate
}

// StartRequestSpan starts a tracer span for an LLM request and sets common attributes.
func StartRequestSpan(ctx context.Context, operation string, model string, tools int, messages int) (context.Context, trace.Span) {
	ensureTraceProcessor()
	ctx, span := otel.Tracer(llmTracerName).Start(ctx, operation)
	attrs := []attribute.KeyValue{
		attribute.String("llm.model", model),
		attribute.Int("llm.tools", tools),
		attribute.Int("llm.messages", messages),
	}
	if uid, ok := userIDFromContext(ctx); ok {
		attrs = append(attrs, attribute.String(endUserIDAttr, fmt.Sprint(uid)))
	}
	span.SetAttributes(attrs...)
	return ctx, span
}

func shouldLog() (bool, bool, int) {
	mu.RLock()
	defer mu.RUnlock()
	return enablePayloadLogging, enableRawPromptLogs, truncateBytes
}

// LogRedactedPrompt logs a redacted copy of the prompt/messages at debug level using the observability helpers.
// If global logging is disabled this is a no-op. Very large payloads are truncated according to configuration.
func LogRedactedPrompt(ctx context.Context, msgs []Message) {
	if ok, rawPrompts, t := shouldLog(); !ok {
		return
	} else {
		log := observability.LoggerWithTrace(ctx)
		// Attach a compact prompt preview as a span attribute so it can be queried
		// from ClickHouse and used for persisted "Recent Runs" rendering.
		if span := trace.SpanFromContext(ctx); span != nil {
			if preview := buildPromptPreview(msgs); preview != "" {
				span.SetAttributes(attribute.String("llm.prompt_preview", preview))
			}
		}
		if b, err := json.Marshal(msgs); err == nil {
			if rawPrompts {
				if span := trace.SpanFromContext(ctx); span != nil {
					span.SetAttributes(attribute.String("llm.prompt_raw", formatLoggedPayload(b, t)))
				}
			}
			red := observability.RedactJSON(b)
			if t > 0 && len(red) > t {
				previewObj := map[string]any{"truncated": true, "preview": string(red[:t])}
				if pb, err := json.Marshal(previewObj); err == nil {
					tmp := log.With().RawJSON("prompt", pb).Logger()
					tt := &tmp
					tt.Debug().Msg("llm_request")
					return
				}
			}
			tmp := log.With().RawJSON("prompt", red).Logger()
			tt := &tmp
			tt.Debug().Msg("llm_request")
		}
	}
}

func formatLoggedPayload(payload []byte, truncate int) string {
	if truncate > 0 && len(payload) > truncate {
		previewObj := map[string]any{"truncated": true, "preview": string(payload[:truncate])}
		if encoded, err := json.Marshal(previewObj); err == nil {
			return string(encoded)
		}
	}
	return string(payload)
}

func buildPromptPreview(msgs []Message) string {
	// Prefer the last user message.
	var content string
	for i := len(msgs) - 1; i >= 0; i-- {
		if strings.EqualFold(msgs[i].Role, "user") {
			content = msgs[i].Content
			break
		}
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	// Collapse whitespace to keep the attribute small.
	content = strings.Join(strings.Fields(content), " ")
	const maxRunes = 160
	r := []rune(content)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return content
}

// LogRedactedResponse logs a redacted copy of the response payload at debug level.
// If global logging is disabled this is a no-op. Very large payloads are truncated according to configuration.
func LogRedactedResponse(ctx context.Context, resp any) {
	if ok, _, t := shouldLog(); !ok {
		return
	} else {
		log := observability.LoggerWithTrace(ctx)
		if b, err := json.Marshal(resp); err == nil {
			red := observability.RedactJSON(b)
			if t > 0 && len(red) > t {
				previewObj := map[string]any{"truncated": true, "preview": string(red[:t])}
				if pb, err := json.Marshal(previewObj); err == nil {
					tmp := log.With().RawJSON("response", pb).Logger()
					tt := &tmp
					tt.Debug().Msg("llm_response")
					return
				}
			}
			tmp := log.With().RawJSON("response", red).Logger()
			tt := &tmp
			tt.Debug().Msg("llm_response")
		}
	}
}

// RecordTokenAttributes sets token count attributes on the provided span.
func RecordTokenAttributes(span trace.Span, promptTokens, completionTokens, totalTokens int) {
	if span == nil {
		return
	}
	span.SetAttributes(attribute.Int("llm.prompt_tokens", promptTokens), attribute.Int("llm.completion_tokens", completionTokens), attribute.Int("llm.total_tokens", totalTokens))
}

// TracesForWindow returns completed LLM traces limited to the requested window,
// ordered from newest to oldest. A zero window returns all retained traces up
// to the configured maximum.
func TracesForWindow(window time.Duration, limit int) ([]TraceSnapshot, time.Duration) {
	tracesMu.RLock()
	defer tracesMu.RUnlock()

	if limit <= 0 || limit > maxTraceEntries {
		limit = maxTraceEntries
	}

	now := timeNow().UTC()
	var cutoff time.Time
	if window > 0 {
		cutoff = now.Add(-window)
	}

	out := make([]TraceSnapshot, 0, min(limit, len(traceRecords)))
	var earliest time.Time

	for i := len(traceRecords) - 1; i >= 0; i-- {
		rec := traceRecords[i]
		if !cutoff.IsZero() && rec.recordedAt.Before(cutoff) {
			break
		}
		out = append(out, rec.snapshot)
		if earliest.IsZero() || rec.recordedAt.Before(earliest) {
			earliest = rec.recordedAt
		}
		if len(out) >= limit {
			break
		}
	}

	var applied time.Duration
	if window > 0 && !earliest.IsZero() {
		available := now.Sub(earliest)
		applied = min(available, window)
	}

	return out, applied
}

func recordTrace(rec traceRecord) {
	tracesMu.Lock()
	defer tracesMu.Unlock()

	if rec.snapshot.TraceID != "" {
		spans := 0
		for _, existing := range traceRecords {
			if existing.snapshot.TraceID == rec.snapshot.TraceID {
				spans++
			}
		}
		if spans >= maxSpansPerTrace {
			return
		}
	}

	traceRecords = append(traceRecords, rec)

	cutoff := timeNow().Add(-traceRetention)
	writeIdx := 0
	for _, existing := range traceRecords {
		if existing.recordedAt.After(cutoff) || existing.recordedAt.Equal(cutoff) {
			traceRecords[writeIdx] = existing
			writeIdx++
		}
	}
	traceRecords = traceRecords[:writeIdx]

	// Sort to maintain oldest-first order (required by TracesForWindow)
	sort.Slice(traceRecords, func(i, j int) bool {
		return traceRecords[i].recordedAt.Before(traceRecords[j].recordedAt)
	})

	if len(traceRecords) > maxTraceEntries {
		traceRecords = traceRecords[:maxTraceEntries]
	}
}

type llmTraceProcessor struct{}

func (p *llmTraceProcessor) OnStart(context.Context, sdktrace.ReadWriteSpan) {}

func (p *llmTraceProcessor) OnEnd(s sdktrace.ReadOnlySpan) {
	scope := s.InstrumentationScope()
	if scope.Name != llmTracerName {
		return
	}

	traceID := s.SpanContext().TraceID()
	attrs := s.Attributes()
	var model string
	var promptTokens, completionTokens, totalTokens int64
	for _, attr := range attrs {
		switch attr.Key {
		case "llm.model":
			model = attr.Value.AsString()
		case "llm.prompt_tokens":
			promptTokens = attr.Value.AsInt64()
		case "llm.completion_tokens":
			completionTokens = attr.Value.AsInt64()
		case "llm.total_tokens":
			totalTokens = attr.Value.AsInt64()
		}
	}
	if totalTokens == 0 {
		totalTokens = promptTokens + completionTokens
	}

	status := "ok"
	if s.Status().Code == codes.Error {
		status = "error"
	}
	duration := s.EndTime().Sub(s.StartTime())
	rec := traceRecord{
		snapshot: TraceSnapshot{
			TraceID:          traceID.String(),
			Name:             s.Name(),
			Model:            model,
			Status:           status,
			DurationMillis:   duration.Milliseconds(),
			Timestamp:        s.EndTime().Unix(),
			PromptTokens:     promptTokens,
			CompletionTokens: completionTokens,
			TotalTokens:      totalTokens,
		},
		recordedAt: s.EndTime(),
	}
	recordTrace(rec)
}

func (p *llmTraceProcessor) Shutdown(context.Context) error { return nil }

func (p *llmTraceProcessor) ForceFlush(context.Context) error { return nil }
