package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"manifold/internal/signals"
)

type callKey struct{}

// ObserveClient returns a copy so that a shared client cannot misattribute
// requests to the last provider constructed with it.
func ObserveClient(client *http.Client, family signals.ProviderFamily) *http.Client {
	c := *client
	// Generation bodies and custom credentials must never be replayed
	// to a destination selected by an HTTP redirect.
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	next := c.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	c.Transport = attemptTransport{next: next, family: family}
	return &c
}

type attemptTransport struct {
	next   http.RoundTripper
	family signals.ProviderFamily
}

// Only generation requests count. Discovery, tokenization and cache setup
// may share both this transport and the model call's context.
func (t attemptTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	call, _ := req.Context().Value(callKey{}).(*attemptSpan)
	if call == nil || req.Method != http.MethodPost || !generationPath(req.URL.Path) {
		return t.next.RoundTrip(req)
	}
	try := call.begin(t.family, directProviderAPI(req, t.family))
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		call.fail(err)
		call.received(try)
	} else {
		if resp.StatusCode >= 300 {
			call.reject(resp.StatusCode)
		}
		if resp.Body != nil {
			resp.Body = &attemptBody{ReadCloser: resp.Body, span: call, try: try}
		}
	}
	return resp, err
}

// Explicit API prices must never match a local server, compatible proxy
// or subscription endpoint that happens to use the same model name.
func directProviderAPI(req *http.Request, family signals.ProviderFamily) bool {
	u := req.URL
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch family {
	case signals.ProviderOpenAI:
		return host == "api.openai.com"
	case signals.ProviderGoogle:
		return host == "generativelanguage.googleapis.com"
	case signals.ProviderAnthropic:
		return host == "api.anthropic.com"
	default:
		return false
	}
}

func generationPath(path string) bool {
	path = strings.TrimSuffix(path, "/")
	for _, suffix := range []string{"/chat/completions", "/responses", "/messages", ":generateContent", ":streamGenerateContent"} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// Each provider SDK call owns a span. The SDK may retry internally, below
// the provider's error and usage callbacks. A new send seals the old try.
type attemptSpan struct {
	trace.Span
	mu         sync.Mutex
	recorder   signals.Recorder
	root       context.Context
	ctx        context.Context
	ref        signals.AttemptRef
	started    time.Time
	first      bool
	estimated  bool
	exactModel bool
	ended      bool
	result     signals.AttemptEnded
	// composition is the request estimate the caller attached to the
	// call's context; every try of the call carries it.
	composition signals.Composition
}

func observeCall(ctx context.Context, span trace.Span, operation, model string) (context.Context, trace.Span) {
	recorder := signals.RecorderFrom(ctx)
	if recorder == nil {
		return ctx, span
	}
	clean := signals.CleanModel(model)
	s := &attemptSpan{Span: span, exactModel: clean != "" && clean == model, recorder: recorder, root: ctx, composition: signals.CompositionFrom(ctx), ref: signals.AttemptRef{
		Call: signals.NewID("call"), Model: clean, Slot: signals.SlotOther, Billing: signals.BillingUnknown, Streamed: strings.Contains(operation, "Stream"),
	}}
	return context.WithValue(ctx, callKey{}, s), s
}

func (s *attemptSpan) begin(family signals.ProviderFamily, direct bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return 0
	}
	if s.ref.Try > 0 {
		if s.result.Outcome == signals.OutcomeSuccess {
			s.result.Outcome = signals.OutcomeFailed
			s.result.Error = signals.ErrUnknown
		}
		s.result.Retryable = true
		s.finish()
	}
	s.ref.Try++
	s.ref.Provider = family
	s.ref.DirectAPI = s.exactModel && direct
	s.ctx = signals.WithCorrelation(s.root, signals.CorrelationFrom(s.root).ChildSpan())
	s.started = time.Now()
	s.first = false
	s.estimated = false
	s.result = signals.AttemptEnded{Attempt: s.ref, Outcome: signals.OutcomeSuccess, Composition: s.composition}
	s.recorder.Record(s.ctx, signals.AttemptStarted{Attempt: s.ref})
	return s.ref.Try
}

func (s *attemptSpan) reject(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.result.Outcome = signals.OutcomeFailed
	switch {
	case status == 401 || status == 403:
		s.result.Error = signals.ErrProviderAuth
	case status == 429:
		s.result.Error = signals.ErrProviderRateLimited
		s.result.Retryable = true
	case status == 408 || status == 504:
		s.result.Error = signals.ErrProviderTimeout
		s.result.Outcome = signals.OutcomeTimeout
		s.result.Retryable = true
	case status >= 500:
		s.result.Error = signals.ErrProviderUnavailable
		s.result.Retryable = true
	default:
		s.result.Error = signals.ErrProviderRejected
	}
}

func (s *attemptSpan) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.result.Outcome != signals.OutcomeSuccess || err == nil {
		return
	}
	switch {
	case errors.Is(err, context.Canceled):
		s.result.Outcome = signals.OutcomeCancelled
	case errors.Is(err, context.DeadlineExceeded):
		s.result.Outcome = signals.OutcomeTimeout
		s.result.Error = signals.ErrProviderTimeout
	default:
		s.result.Outcome = signals.OutcomeFailed
		s.result.Error = signals.ErrUnknown
		if code := TransportErrorCode(err); code != "" {
			s.result.Error = code
			if code == signals.ErrProviderTimeout {
				s.result.Outcome = signals.OutcomeTimeout
			}
		}
		if _, ok := AsOutputLimit(err); ok {
			s.result.Error = signals.ErrOutputLimit
		}
	}
}

func (s *attemptSpan) RecordError(err error, opts ...trace.EventOption) {
	s.fail(err)
	s.Span.RecordError(err, opts...)
}

func (s *attemptSpan) finish() {
	if s.result.Duration == 0 {
		s.result.Duration = time.Since(s.started)
	}
	s.recorder.Record(s.ctx, s.result)
}

func (s *attemptSpan) End(opts ...trace.SpanEndOption) {
	s.fail(s.root.Err())
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	if s.ref.Try > 0 {
		s.finish()
	}
	s.mu.Unlock()
	s.Span.End(opts...)
}

// MarkUsageEstimated distinguishes locally reconstructed counts from
// provider usage without affecting token budgeting.
func MarkUsageEstimated(span trace.Span) {
	if s, ok := span.(*attemptSpan); ok {
		s.mu.Lock()
		s.estimated = true
		s.mu.Unlock()
	}
}

func (s *attemptSpan) tokens(input, output int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if input < 0 || output < 0 || input == 0 && output == 0 {
		return
	}
	state := signals.UsageMeasured
	if s.estimated {
		state = signals.UsageEstimated
	}
	s.result.Usage = signals.Usage{State: state, Input: int64(input), Output: int64(output)}
}

type observedHandler struct {
	StreamHandler
	span *attemptSpan
}

// ObserveDeltas forwards stream callbacks without retaining generated text.
func ObserveDeltas(ctx context.Context, h StreamHandler) StreamHandler {
	s, _ := ctx.Value(callKey{}).(*attemptSpan)
	if s == nil || h == nil {
		return h
	}
	return observedHandler{StreamHandler: h, span: s}
}

func (h observedHandler) OnDelta(content string) {
	if content != "" {
		s := h.span
		s.mu.Lock()
		if !s.ended && !s.first && s.ref.Try > 0 && s.ref.Streamed {
			s.first = true
			s.recorder.Record(s.ctx, signals.AttemptFirstContent{Attempt: s.ref, Duration: time.Since(s.started)})
		}
		s.mu.Unlock()
	}
	h.StreamHandler.OnDelta(content)
}

// RecordUsageDetails records subsets only. Counts are already in the total.
func RecordUsageDetails(span trace.Span, cached, reasoning int64) {
	s, ok := span.(*attemptSpan)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := &s.result.Usage
	if u.State != signals.UsageMeasured {
		return
	}
	if cached >= 0 && cached <= u.Input {
		u.Cached = cached
	}
	if reasoning >= 0 && reasoning <= u.Output {
		u.Reasoning = reasoning
	}
}

// Time the response independently of SDK retry backoff and local tokenization.
type attemptBody struct {
	io.ReadCloser
	span *attemptSpan
	try  int
}

func (b *attemptBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.span.received(b.try)
	}
	return n, err
}
func (b *attemptBody) Close() error {
	b.span.received(b.try)
	return b.ReadCloser.Close()
}

func (s *attemptSpan) received(try int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if try == s.ref.Try && s.result.Duration == 0 {
		s.result.Duration = time.Since(s.started)
	}
}

// RecordAttemptDetail attaches the sizes and fixed categories of one finished
// request to its attempt record. It records no generated content.
func RecordAttemptDetail(ctx context.Context, span trace.Span, report AttemptReport) {
	s, ok := span.(*attemptSpan)
	if !ok {
		return
	}
	d := signals.AttemptDetail{
		VisibleChars: int64(report.TextChars), PendingToolCalls: int64(report.PendingToolCalls),
		ToolArgumentBytes: int64(report.ToolArgBytes), Idle: max(0, report.SinceLastEvent),
		Terminal: terminalEvent(report.TerminalEvent), Stop: stopReason(report.StopReason),
	}
	if strategy := signals.RecoveryStrategy(report.Strategy); strategy.Valid() {
		d.Recovery = strategy
	}
	if report.OutputLimit != nil {
		if kind := signals.OutputLimitKind(report.OutputLimit.Kind); kind.Valid() {
			d.Limit = kind
		}
	}
	if rec := InferenceRecoveryFrom(ctx); rec != nil && rec.StepTry > 0 {
		d.Step, d.StepTry = rec.Step+1, rec.StepTry+report.Try-1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.result.Detail = d
	// The stream reports usage on failed requests too. Count it with the
	// attempt that spent it, before a retry seals this try.
	if report.Err != nil && s.result.Usage.State == "" && (report.InputTokens > 0 || report.OutputTokens > 0) {
		s.result.Usage = signals.Usage{State: signals.UsageMeasured, Input: int64(report.InputTokens), Output: int64(report.OutputTokens)}
	}
	if u := &s.result.Usage; report.ReasoningKnown && u.State == signals.UsageMeasured && int64(report.ReasoningTokens) <= u.Output {
		u.Reasoning = int64(report.ReasoningTokens)
	}
}

func terminalEvent(event string) signals.TerminalEvent {
	switch event {
	case "response.completed":
		return signals.TerminalCompleted
	case "response.incomplete":
		return signals.TerminalIncomplete
	case "response.failed":
		return signals.TerminalFailed
	case "error":
		return signals.TerminalError
	case "":
		return signals.TerminalNone
	}
	return ""
}

func stopReason(reason string) signals.StopReason {
	switch reason {
	case "":
		return ""
	case "canceled":
		return signals.StopCancelled
	case "provider_error":
		return signals.StopProviderFailed
	}
	if r := signals.StopReason(reason); r.Valid() {
		return r
	}
	return signals.StopOther
}
