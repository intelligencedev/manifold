package memory

import (
	"context"
	"manifold/internal/graphscope"
	"maps"
	"strings"
	"sync"
	"time"

	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/decision"
	"manifold/internal/llm"
	"manifold/internal/policy"
)

const (
	defaultRuntimeMemoryTokens = 2200
	defaultRuntimeTimeout      = 700 * time.Millisecond
)

// Runtime coordinates the distinct agent memory systems behind one runtime
// toggle. Evolving memory remains the lesson layer, belief memory remains the
// trusted-claims layer, and MAGMA remains the graph-recall layer.
type Runtime struct {
	Config RuntimeConfig

	Evolving       *EvolvingMemory
	Belief         belief.Retriever
	PolicyProvider policy.ContextProvider
	Magma          MagmaRetriever
	// Decision is the deterministic decision lane: in-force decisions are
	// retrieved with plain store reads (no LLM or tool calls) and injected
	// into prompt context alongside the other memory lanes.
	Decision decision.Retriever
	// ZeroMem is the structured evidence lane over raw conversation traces
	// (arXiv 2607.29377). Its deterministic retrieval substrate is token-free;
	// an optional semantic selector may make bounded Jev evaluations.
	ZeroMem ZeroMemRetriever

	BeliefMaxBeliefs          int
	BeliefPromptTokenBudget   int
	BeliefMinConfidence       float64
	BeliefContradictions      bool
	MagmaIntentClassification string
	MagmaContextFormat        string
	MagmaMaxHops              int
	MagmaMaxNodes             int
	// DecisionMaxPerPrompt bounds how many decisions the decision lane renders.
	DecisionMaxPerPrompt int
	// DecisionPromptTokenBudget bounds the rendered decision lane in tokens.
	DecisionPromptTokenBudget int
	// DecisionTimeout optionally tightens the decision lane below the shared
	// lane timeout. Zero means the shared timeout applies.
	DecisionTimeout time.Duration
	// ZeroMemTimeout gives the semantic Zero-Mem lane its own total budget.
	// Zero means the shared memory timeout applies.
	ZeroMemTimeout time.Duration
	// ZeroMemPromptTokenBudget bounds the rendered Zero-Mem evidence section.
	// Zero means half of MaxTokensPerPrompt, leaving the lanes rendered after
	// it room in the shared memory block.
	ZeroMemPromptTokenBudget int

	RecordEvolving func(ctx context.Context, record EpisodeRecord) (string, error)
	RecordBeliefs  func(ctx context.Context, record EpisodeRecord, evolvingEntryID string) error
}

type RuntimeConfig struct {
	Enabled            bool
	MaxTokensPerPrompt int
	Timeout            time.Duration
	IncludeRecent      bool
}

type RunSettings struct {
	Enabled bool
}

type MagmaRetriever interface {
	RetrieveMagmaContext(ctx context.Context, req MagmaRequest) (MagmaContext, error)
}

// ZeroMemRetriever serves the zero-token evidence lane. Implementations must
// preserve deterministic structured retrieval over raw interaction traces;
// optional semantic selection may judge only the bounded candidate snapshot.
type ZeroMemRetriever interface {
	RetrieveZeroMemEvidence(ctx context.Context, req ZeroMemRequest) (ZeroMemContext, error)
}

// ZeroMemRequest identifies the querying tenant and session.
type ZeroMemRequest struct {
	// LinkVerifiedTools requests provenance for comparison with verified project checks.
	LinkVerifiedTools        bool
	ProjectID, PriorUserTurn string
	Query                    string
	UserID                   int64
	SessionID                string
	// MaxTokens bounds the rendered evidence section. Zero means unbounded.
	MaxTokens int
	// InPrompt holds the verbatim message contents already in the live
	// prompt. Turns of SessionID that match one are not returned as evidence.
	InPrompt []string
}

// ZeroMemContext is the rendered evidence section.
type ZeroMemContext struct {
	Text        string
	Items       int
	Diagnostics ZeroMemDiagnostics
}

// ZeroMemDiagnostics exposes the bounded semantic stage without exposing SDK
// response types. It is attached to the runtime lane so clients can measure
// shadow evaluations and fallback behavior without parsing prompt text.
// End is the exclusive byte offset in the rendered Zero-Mem section. During
// assembly it is rebased to the fused block, then to the outbound message.
type RenderedPassage struct {
	ProjectVersion, SelectionReason string `json:"-"`
	ID, Text                        string
	ToolCallID, ToolDigest          string `json:"-"`
	End                             int
}

type ZeroMemDiagnostics struct {
	LinkedChecks       int
	Passages           []RenderedPassage `json:"-"`
	CandidateCount     int
	QuestionCount      int
	Applied            bool
	FallbackReason     string
	Sufficiency        string
	DurationMs         int64
	Model              string
	RequestID          string
	QuestionVersion    string
	ThresholdProfile   string
	InputTokens        int
	OutputTokens       int
	Suppressed         int
	EntityMatches      int
	AttributionMatches int
	SnapshotRevision   uint64
	SnapshotFresh      bool
	IndexedTurns       int
	IndexSyncStatus    string
	IndexSkippedTurns  int
}

type MagmaRequest struct {
	ProjectID            string
	SessionID            string
	Query                string
	Tenant               string
	MaxHops              int
	MaxNodes             int
	ContextFormat        string
	IntentClassification string
}

type MagmaContext struct {
	Text  string
	Items int
}

type Request struct {
	PriorUserTurn string
	UserInput     string
	UserID        int64
	SessionID     string
	ProjectID     string
	ObjectiveID   string
	Role          string
	// PromptTexts are the verbatim message contents already in the prompt,
	// including UserInput. Lanes that quote raw history skip these.
	PromptTexts []string
}

type ContextBlock struct {
	Text          string
	TokenEstimate int
	Truncated     bool
}

type Diagnostics struct {
	Enabled       bool
	DurationMs    int64
	TokenEstimate int
	Truncated     bool
	Lanes         map[string]LaneDiagnostics
}

type LaneDiagnostics struct {
	Enabled    bool
	Returned   bool
	TimedOut   bool
	Error      string
	DurationMs int64
	Items      int
	Tokens     int
	ZeroMem    *ZeroMemDiagnostics
}

type EpisodeRecord struct {
	Checks         []CheckEvidence
	StartedAt      time.Time
	UserInput      string
	Final          string
	RunErr         error
	ReasoningTrace []string
}

type runtimeLaneFunc func(context.Context) (string, int, error)

type runtimeLaneDetailedFunc func(context.Context) (runtimeLaneOutput, error)

type runtimeLaneOutput struct {
	text        string
	items       int
	zeroMemDiag *ZeroMemDiagnostics
	projections []verifiedProjection
}

type runtimeLaneResult struct {
	projections []verifiedProjection
	name        string
	text        string
	items       int
	diag        LaneDiagnostics
}

type runtimeLaneStart struct {
	ctx      context.Context
	timeout  time.Duration
	wg       *sync.WaitGroup
	results  chan<- runtimeLaneResult
	diag     *Diagnostics
	windows  map[string]laneWindow
	name     string
	enabled  bool
	fn       runtimeLaneFunc
	detailed runtimeLaneDetailedFunc
}

// laneWindow records when a lane started and when the collector stops
// waiting for it.
type laneWindow struct {
	start    time.Time
	deadline time.Time
}

// laneGracePeriod lets a lane that honours its context report its own timeout
// before the collector abandons it.
const laneGracePeriod = 50 * time.Millisecond

func (r *Runtime) Enabled() bool {
	return r != nil && r.Config.Enabled
}

func (r *Runtime) Clone() *Runtime {
	if r == nil {
		return nil
	}
	clone := *r
	return &clone
}

func (r *Runtime) PrepareContext(ctx context.Context, req Request) (ContextBlock, Diagnostics, error) {
	start := time.Now()
	diag := Diagnostics{Enabled: r.Enabled(), Lanes: map[string]LaneDiagnostics{}}
	if !r.Enabled() {
		return ContextBlock{}, diag, nil
	}

	ctx = WithMemoryProject(ctx, req.ProjectID)
	sections, projections := r.collectContextSections(ctx, req, r.laneTimeout(), &diag)
	block, zeroStart := buildRuntimeContext(sections, maxRuntimeTokens(r.Config.MaxTokensPerPrompt))
	if zd := diag.Lanes["zeromem"].ZeroMem; zd != nil {
		kept := make([]RenderedPassage, 0, len(zd.Passages))
		for _, p := range zd.Passages {
			p.End += zeroStart
			if zeroStart >= 0 && p.Text != "" && p.End <= len(block.Text) && p.End-len(p.Text) >= zeroStart && block.Text[p.End-len(p.Text):p.End] == p.Text {
				kept = append(kept, p)
			}
		}
		zd.Passages = kept
		// Zero-Mem precedes Evolving. Only link to complete excerpts in the
		// budgeted prompt, and leave truncation boundaries intact.
		if !block.Truncated && len(projections) > 0 {
			if compact, count := compactVerifiedChecks(sections["evolving"], projections, kept); count > 0 {
				sections["evolving"] = compact
				candidate, pos := buildRuntimeContext(sections, maxRuntimeTokens(r.Config.MaxTokensPerPrompt))
				if pos == zeroStart && !candidate.Truncated && candidate.TokenEstimate <= block.TokenEstimate {
					block = candidate
					zd.LinkedChecks = count
					lane := diag.Lanes["evolving"]
					lane.Tokens = llm.EstimateTokens(compact)
					diag.Lanes["evolving"] = lane
				}
			}
		}
	}
	diag.DurationMs = time.Since(start).Milliseconds()
	diag.TokenEstimate = block.TokenEstimate
	diag.Truncated = block.Truncated
	return block, diag, nil
}

func (r *Runtime) collectContextSections(ctx context.Context, req Request, timeout time.Duration, diag *Diagnostics) (map[string]string, []verifiedProjection) {
	results := make(chan runtimeLaneResult, 8)
	var wg sync.WaitGroup
	windows := map[string]laneWindow{}
	r.startRuntimeLane(runtimeLaneStart{ctx: ctx, timeout: timeout, wg: &wg, results: results, diag: diag, windows: windows, name: "policy", enabled: r.PolicyProvider != nil, fn: func(laneCtx context.Context) (string, int, error) {
		return r.retrievePolicyContext(laneCtx, req)
	}})
	r.startRuntimeLane(runtimeLaneStart{ctx: ctx, timeout: timeout, wg: &wg, results: results, diag: diag, windows: windows, name: "decision", enabled: r.Decision != nil, fn: func(laneCtx context.Context) (string, int, error) {
		return r.retrieveDecisionContext(laneCtx, req)
	}})
	r.startRuntimeLane(runtimeLaneStart{ctx: ctx, timeout: timeout, wg: &wg, results: results, diag: diag, windows: windows, name: "belief", enabled: r.Belief != nil, fn: func(laneCtx context.Context) (string, int, error) {
		return r.retrieveBeliefContext(laneCtx, req)
	}})
	r.startRuntimeLane(runtimeLaneStart{ctx: ctx, timeout: r.zeroMemLaneTimeout(timeout), wg: &wg, results: results, diag: diag, windows: windows, name: "zeromem", enabled: r.ZeroMem != nil, fn: func(laneCtx context.Context) (string, int, error) {
		return r.retrieveZeroMemContext(laneCtx, req)
	}, detailed: func(laneCtx context.Context) (runtimeLaneOutput, error) {
		return r.retrieveZeroMemDetailedContext(laneCtx, req)
	}})
	r.startRuntimeLane(runtimeLaneStart{ctx: ctx, timeout: timeout, wg: &wg, results: results, diag: diag, windows: windows, name: "magma", enabled: r.Magma != nil, fn: func(laneCtx context.Context) (string, int, error) {
		return r.retrieveMagmaContext(laneCtx, req)
	}})
	r.startRuntimeLane(runtimeLaneStart{ctx: ctx, timeout: timeout, wg: &wg, results: results, diag: diag, windows: windows, name: "evolving", enabled: r.Evolving != nil, detailed: func(laneCtx context.Context) (runtimeLaneOutput, error) {
		return r.retrieveEvolvingContext(laneCtx, req)
	}})
	r.startRuntimeLane(runtimeLaneStart{ctx: ctx, timeout: timeout, wg: &wg, results: results, diag: diag, windows: windows, name: "recent", enabled: r.Evolving != nil && r.Config.IncludeRecent, fn: r.retrieveRecentContext})
	go func() {
		wg.Wait()
		close(results)
	}()
	return collectRuntimeSections(ctx, results, windows, diag)
}

func (r *Runtime) startRuntimeLane(opts runtimeLaneStart) {
	if !opts.enabled {
		opts.diag.Lanes[opts.name] = LaneDiagnostics{Enabled: false}
		return
	}
	laneStart := time.Now()
	opts.windows[opts.name] = laneWindow{start: laneStart, deadline: laneStart.Add(opts.timeout)}
	opts.wg.Go(func() {
		laneCtx, cancel := context.WithTimeout(opts.ctx, opts.timeout)
		defer cancel()
		var text string
		var items int
		var zeroMemDiag *ZeroMemDiagnostics
		var projections []verifiedProjection
		var err error
		if opts.detailed != nil {
			output, detailedErr := opts.detailed(laneCtx)
			projections = output.projections
			text, items, zeroMemDiag, err = output.text, output.items, output.zeroMemDiag, detailedErr
		} else {
			text, items, err = opts.fn(laneCtx)
		}
		ld := LaneDiagnostics{
			Enabled:    true,
			Returned:   strings.TrimSpace(text) != "",
			TimedOut:   laneCtx.Err() == context.DeadlineExceeded,
			DurationMs: time.Since(laneStart).Milliseconds(),
			Items:      items,
			Tokens:     llm.EstimateTokens(text),
			ZeroMem:    zeroMemDiag,
		}
		if err != nil {
			ld.Error = err.Error()
		}
		opts.results <- runtimeLaneResult{projections: projections, name: opts.name, text: text, items: items, diag: ld}
	})
}

// collectRuntimeSections gathers lane results until every lane has reported
// or passed its deadline. A lane that ignores its context (for example one
// blocked on a lock) is recorded as timed out and abandoned rather than
// holding up the turn; the buffered results channel lets it finish later
// without blocking.
func collectRuntimeSections(ctx context.Context, results <-chan runtimeLaneResult, windows map[string]laneWindow, diag *Diagnostics) (map[string]string, []verifiedProjection) {
	var projections []verifiedProjection
	sections := map[string]string{}
	pending := maps.Clone(windows)
	abandon := func(name string, err string) {
		window := pending[name]
		delete(pending, name)
		diag.Lanes[name] = LaneDiagnostics{
			Enabled:    true,
			TimedOut:   true,
			DurationMs: time.Since(window.start).Milliseconds(),
			Error:      err,
		}
	}
	for len(pending) > 0 {
		var next time.Time
		for _, window := range pending {
			if next.IsZero() || window.deadline.Before(next) {
				next = window.deadline
			}
		}
		timer := time.NewTimer(time.Until(next.Add(laneGracePeriod)))
		select {
		case res, ok := <-results:
			timer.Stop()
			if !ok {
				return sections, projections
			}
			if _, waiting := pending[res.name]; !waiting {
				continue
			}
			delete(pending, res.name)
			diag.Lanes[res.name] = res.diag
			if res.name == "evolving" {
				projections = res.projections
			}
			if text := strings.TrimSpace(res.text); text != "" {
				sections[res.name] = text
			}
		case <-timer.C:
			now := time.Now()
			for name, window := range pending {
				if !now.Before(window.deadline.Add(laneGracePeriod)) {
					abandon(name, "lane did not return within its timeout")
				}
			}
		case <-ctx.Done():
			timer.Stop()
			for name := range pending {
				abandon(name, ctx.Err().Error())
			}
		}
	}
	return sections, projections
}

func (r *Runtime) laneTimeout() time.Duration {
	if r.Config.Timeout > 0 {
		return r.Config.Timeout
	}
	return defaultRuntimeTimeout
}

func (r *Runtime) zeroMemLaneTimeout(shared time.Duration) time.Duration {
	if r.ZeroMemTimeout > 0 {
		return r.ZeroMemTimeout
	}
	return shared
}

func (r *Runtime) retrieveDecisionContext(ctx context.Context, req Request) (string, int, error) {
	if r.DecisionTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.DecisionTimeout)
		defer cancel()
	}
	results, err := r.Decision.Retrieve(ctx, decision.RetrievalRequest{
		TenantID:    req.UserID,
		UserID:      req.UserID,
		ProjectID:   req.ProjectID,
		ObjectiveID: req.ObjectiveID,
		SessionID:   req.SessionID,
		Role:        req.Role,
		Query:       req.UserInput,
		Limit:       firstPositive(r.DecisionMaxPerPrompt, 5),
	})
	if err != nil {
		return "", 0, err
	}
	block := decision.BuildPromptSection(results, decision.PromptOptions{
		MaxDecisions: firstPositive(r.DecisionMaxPerPrompt, 5),
		MaxTokens:    firstPositive(r.DecisionPromptTokenBudget, 600),
	})
	return block.Text, len(block.Selected), nil
}

func (r *Runtime) retrievePolicyContext(ctx context.Context, req Request) (string, int, error) {
	records, err := r.PolicyProvider.PromptContext(ctx, policy.EvaluationRequest{
		TenantID: req.UserID, UserID: req.UserID, ProjectID: req.ProjectID, ObjectiveID: req.ObjectiveID, Role: req.Role,
	})
	if err != nil {
		return "", 0, err
	}
	return policy.BuildPromptSection(records), len(records), nil
}

func (r *Runtime) retrieveBeliefContext(ctx context.Context, req Request) (string, int, error) {
	results, err := r.Belief.Retrieve(ctx, belief.RetrievalRequest{
		TenantID:              req.UserID,
		UserID:                req.UserID,
		ProjectID:             req.ProjectID,
		ObjectiveID:           req.ObjectiveID,
		SessionID:             req.SessionID,
		Role:                  req.Role,
		Query:                 req.UserInput,
		Limit:                 firstPositive(r.BeliefMaxBeliefs, 5),
		MinConfidence:         r.BeliefMinConfidence,
		IncludeContradictions: r.BeliefContradictions,
	})
	if err != nil {
		return "", 0, err
	}
	block := belief.BuildPromptSection(results, belief.PromptOptions{
		MaxBeliefs: firstPositive(r.BeliefMaxBeliefs, 5),
		MaxTokens:  firstPositive(r.BeliefPromptTokenBudget, 700),
	})
	return block.Text, len(block.Selected), nil
}

func (r *Runtime) retrieveMagmaContext(ctx context.Context, req Request) (string, int, error) {
	tenant := graphscope.Tenant(req.UserID, req.ProjectID, req.SessionID)
	if tenant == "" {
		return "", 0, nil
	}
	magmaCtx, err := r.Magma.RetrieveMagmaContext(ctx, MagmaRequest{
		Query:     req.UserInput,
		Tenant:    tenant,
		SessionID: req.SessionID, ProjectID: req.ProjectID,
		MaxHops:              r.MagmaMaxHops,
		MaxNodes:             r.MagmaMaxNodes,
		ContextFormat:        firstNonEmptyRuntime(r.MagmaContextFormat, "structured"),
		IntentClassification: firstNonEmptyRuntime(r.MagmaIntentClassification, "hybrid"),
	})
	if err != nil {
		return "", 0, err
	}
	text := strings.TrimSpace(magmaCtx.Text)
	if text == "" {
		return "", magmaCtx.Items, nil
	}
	return "## Graph Memory\n\n" + text, magmaCtx.Items, nil
}

func (r *Runtime) retrieveZeroMemContext(ctx context.Context, req Request) (string, int, error) {
	output, err := r.retrieveZeroMemDetailedContext(ctx, req)
	return output.text, output.items, err
}

func (r *Runtime) retrieveZeroMemDetailedContext(ctx context.Context, req Request) (runtimeLaneOutput, error) {
	zmCtx, err := r.ZeroMem.RetrieveZeroMemEvidence(ctx, ZeroMemRequest{
		LinkVerifiedTools: r.Evolving != nil && r.Evolving.reuseEnabled(),
		ProjectID:         req.ProjectID, PriorUserTurn: req.PriorUserTurn,
		Query:     req.UserInput,
		UserID:    req.UserID,
		SessionID: req.SessionID,
		MaxTokens: firstPositive(r.ZeroMemPromptTokenBudget, maxRuntimeTokens(r.Config.MaxTokensPerPrompt)/2),
		InPrompt:  req.PromptTexts,
	})
	if err != nil {
		return runtimeLaneOutput{}, err
	}
	diag := zmCtx.Diagnostics
	return runtimeLaneOutput{
		text:        strings.TrimSpace(zmCtx.Text),
		items:       zmCtx.Items,
		zeroMemDiag: &diag,
	}, nil
}

func (r *Runtime) retrieveEvolvingContext(ctx context.Context, req Request) (runtimeLaneOutput, error) {
	retrieved, _, err := r.Evolving.SearchWithDiagnostics(ctx, req.UserInput)
	if err != nil {
		return runtimeLaneOutput{}, err
	}
	out := runtimeLaneOutput{items: len(retrieved)}
	out.text = r.Evolving.synthesizeScored(ctx, req.UserInput, retrieved, &out.projections)
	return out, nil
}

func (r *Runtime) retrieveRecentContext(ctx context.Context) (string, int, error) {
	text := r.Evolving.RecentProjectContext(ctx)
	return text, len(r.Evolving.recentWindow(ctx)), nil
}

func (r *Runtime) RecordEpisode(ctx context.Context, record EpisodeRecord) (string, error) {
	if !r.Enabled() {
		return "", nil
	}
	var entryID string
	if r.RecordEvolving != nil {
		id, err := r.RecordEvolving(ctx, record)
		if err != nil {
			return "", err
		}
		entryID = id
	}
	if r.RecordBeliefs != nil {
		if err := r.RecordBeliefs(ctx, record, entryID); err != nil {
			return entryID, err
		}
	}
	return entryID, nil
}

func buildRuntimeContext(sections map[string]string, maxTokens int) (ContextBlock, int) {
	var buf strings.Builder
	zeroStart := -1
	seen := map[string]bool{}
	for _, lane := range []string{"policy", "decision", "belief", "zeromem", "magma", "evolving", "recent"} {
		section := strings.TrimSpace(sections[lane])
		if section == "" || seen[section] {
			continue
		}
		seen[section] = true
		if buf.Len() > 0 {
			buf.WriteString("\n\n")
		}
		if lane == "zeromem" {
			zeroStart = buf.Len()
		}
		buf.WriteString(section)
	}
	text := buf.String()
	if text == "" {
		return ContextBlock{}, zeroStart
	}
	tokenEstimate := llm.EstimateTokens(text)
	if maxTokens <= 0 || tokenEstimate <= maxTokens {
		return ContextBlock{Text: text, TokenEstimate: tokenEstimate}, zeroStart
	}
	// EstimateTokens counts four runes per token, plus one. Preserve the
	// exact prefix so evidence offsets continue to point at the original text.
	// Truncation is signaled separately and consumes no extra prompt space.
	remaining := maxTokens*4 - 1
	for i := range text {
		if remaining == 0 {
			text = strings.TrimSpace(text[:i])
			break
		}
		remaining--
	}
	return ContextBlock{Text: text, TokenEstimate: llm.EstimateTokens(text), Truncated: true}, zeroStart
}

func maxRuntimeTokens(value int) int {
	return firstPositive(value, defaultRuntimeMemoryTokens)
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func firstNonEmptyRuntime(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
