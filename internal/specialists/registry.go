package specialists

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"manifold/internal/agent"
	"manifold/internal/agent/prompts"
	"manifold/internal/config"
	"manifold/internal/llm"
	"manifold/internal/llm/budget"
	llmproviders "manifold/internal/llm/providers"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	tooldiscovery "manifold/internal/tools/discovery"
	inputrequesttool "manifold/internal/tools/inputrequest"
	"manifold/internal/tools/specialistcatalog"
)

// Agent represents a configured specialist bound to a specific endpoint/model.
// It is designed for inference-only requests (no tool schema unless enabled).
type Agent struct {
	Name                       string
	Description                string
	System                     string
	Model                      string
	SummaryContextWindowTokens int
	EnableTools                bool
	RequestInfoEnabled         bool
	ImageGeneration            bool
	VideoGeneration            bool
	AutoDiscover               bool
	AllowTools                 []string
	ReasoningEffort            string // optional: "low"|"medium"|"high"
	ExtraParams                map[string]any
	Harness                    *config.HarnessConfig
	MaxSteps                   int
	// ToolOutputTokenLimit bounds each tool result in the tool loop. 0 uses
	// budget.DefaultToolOutputTokenLimit; a negative value disables the clip.
	ToolOutputTokenLimit int

	provider    llm.Provider
	tools       tools.Registry
	sandboxMode config.SandboxMode
}

type chatWithOptionsProvider interface {
	ChatWithOptions(ctx context.Context, msgs []llm.Message, tools []llm.ToolSchema, model string, extra map[string]any) (llm.Message, error)
}

const (
	defaultImagePromptSize            = "1K"
	specialistInferenceToolCallPrefix = "specialist-call"
)

// Registry holds addressable specialists by name.
type Registry struct {
	mu                 sync.RWMutex
	agents             map[string]*Agent
	workdir            string
	base               config.LLMClientConfig
	configs            []config.SpecialistConfig
	httpClient         *http.Client
	authResolver       AuthResolver
	toolsReg           tools.Registry
	toolIndex          *tooldiscovery.ToolIndex
	autoDiscover       bool
	requestInfoEnabled bool
	maxDiscovered      int
	promptOverrides    prompts.InstructionOverrides
	maxSteps           int
	toolOutputLimit    int
	sandboxMode        config.SandboxMode
}

// AuthResolver supplies OAuth-aware HTTP clients for account-backed providers.
type AuthResolver interface {
	HTTPClient(provider string, base *http.Client) (*http.Client, error)
}

// NewRegistry builds a registry from config.SpecialistConfig entries.
// The base OpenAI config is used as a default for API key/model unless
// overridden per specialist.
func NewRegistry(base config.LLMClientConfig, list []config.SpecialistConfig, httpClient *http.Client, toolsReg tools.Registry) *Registry {
	return NewRegistryWithWorkdir(base, list, httpClient, toolsReg, "")

}

// NewRegistryWithWorkdir builds a registry with the provided workdir available
// during initial system prompt composition.
func NewRegistryWithWorkdir(base config.LLMClientConfig, list []config.SpecialistConfig, httpClient *http.Client, toolsReg tools.Registry, workdir string) *Registry {
	reg := &Registry{
		agents:             make(map[string]*Agent, len(list)),
		workdir:            workdir,
		base:               base,
		configs:            cloneSpecialistConfigs(list),
		httpClient:         httpClient,
		toolsReg:           toolsReg,
		requestInfoEnabled: true,
	}
	reg.rebuildLocked()
	return reg
}

// SetWorkdir sets the working directory used for composing default system prompts.
func (r *Registry) SetWorkdir(workdir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.workdir == workdir {
		return
	}
	r.workdir = workdir
	r.rebuildLocked()
}

// SetSandboxMode records the resolved launch sandbox mode so specialist system
// prompts describe the real working-directory rules (off disables path
// confinement). It is a process-level fact set at startup; changing it
// requires a rebuild like SetWorkdir.
func (r *Registry) SetSandboxMode(mode config.SandboxMode) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sandboxMode == mode.Effective() {
		return
	}
	r.sandboxMode = mode.Effective()
	r.rebuildLocked()
}

func (r *Registry) SetToolDiscovery(index *tooldiscovery.ToolIndex, autoDiscover bool, maxDiscovered int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toolIndex = index
	r.autoDiscover = autoDiscover
	r.maxDiscovered = maxDiscovered
	r.rebuildLocked()
}

func (r *Registry) SetPromptOverrides(overrides prompts.InstructionOverrides) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.promptOverrides = overrides
	r.rebuildLocked()
}

func (r *Registry) SetRequestInfoEnabled(enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requestInfoEnabled = enabled
	r.rebuildLocked()
}

func (r *Registry) SetMaxSteps(maxSteps int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.maxSteps = maxSteps
	r.rebuildLocked()
}

// SetToolOutputTokenLimit sets the per-result tool output budget for every
// specialist. 0 uses the default; a negative value disables clipping.
func (r *Registry) SetToolOutputTokenLimit(limit int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toolOutputLimit = limit
	r.rebuildLocked()
}

// SetAuthResolver configures account-backed specialists to share the primary
// provider's OAuth credentials.
func (r *Registry) SetAuthResolver(resolver AuthResolver) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authResolver = resolver
	r.rebuildLocked()
}

func buildProvider(provider string, base config.LLMClientConfig, sc config.SpecialistConfig, httpClient *http.Client, authResolver AuthResolver) (llm.Provider, string) {
	hc := httpClient
	if hc == nil {
		hc = http.DefaultClient
	}
	tr := hc.Transport
	if tr == nil {
		tr = http.DefaultTransport
	}
	tr = &specialistTokenizeBypassTransport{base: tr}
	if len(sc.ExtraHeaders) > 0 {
		tr = &headerTransport{base: tr, headers: sc.ExtraHeaders}
	}
	client := *hc
	client.Transport = tr
	hc = &client

	provider = config.NormalizeProvider(provider)
	base = scopedBase(base, provider, sc.BaseURL, strings.TrimSpace(sc.APIKey) != "")
	if sc.ExtraHeaders != nil {
		base.OpenAI.ExtraHeaders = nil
	}
	cfg := base
	model := ""

	switch config.ProviderBackend(provider) {
	case "google":
		providerCfg := base.Google
		if strings.TrimSpace(sc.BaseURL) != "" {
			providerCfg.BaseURL = strings.TrimSpace(sc.BaseURL)
		}
		if strings.TrimSpace(sc.APIKey) != "" {
			providerCfg.APIKey = strings.TrimSpace(sc.APIKey)
		}
		if strings.TrimSpace(sc.Model) != "" {
			providerCfg.Model = strings.TrimSpace(sc.Model)
		}
		if len(sc.ExtraParams) > 0 {
			providerCfg.ExtraParams = copyAnyMap(sc.ExtraParams)
		}
		cfg.Google = providerCfg
		model = providerCfg.Model
	case "anthropic":
		providerCfg := base.Anthropic
		if isAccountProvider(provider) {
			if defaults, ok := config.ProviderDefaults(provider); ok {
				providerCfg.BaseURL = defaults.BaseURL
				providerCfg.ExtraParams = defaults.ExtraParams
			}
			providerCfg.APIKey = ""
		}
		if strings.TrimSpace(sc.BaseURL) != "" {
			providerCfg.BaseURL = strings.TrimSpace(sc.BaseURL)
		}
		if !isAccountProvider(provider) && strings.TrimSpace(sc.APIKey) != "" {
			providerCfg.APIKey = strings.TrimSpace(sc.APIKey)
		}
		if strings.TrimSpace(sc.Model) != "" {
			providerCfg.Model = strings.TrimSpace(sc.Model)
		}
		if len(sc.ExtraParams) > 0 {
			providerCfg.ExtraParams = copyAnyMap(sc.ExtraParams)
		}
		cfg.Anthropic = providerCfg
		model = providerCfg.Model
	default:
		oc := base.OpenAI
		isLocalProvider := strings.EqualFold(provider, "local")
		if isAccountProvider(provider) {
			if defaults, ok := config.ProviderDefaults(provider); ok {
				oc.API = defaults.API
				oc.BaseURL = defaults.BaseURL
				oc.ExtraParams = defaults.ExtraParams
			}
			oc.APIKey = ""
		}
		if isLocalProvider {
			oc.API = "completions"
		}
		if !isLocalProvider && strings.TrimSpace(sc.API) != "" {
			oc.API = strings.TrimSpace(sc.API)
		}
		if strings.TrimSpace(sc.BaseURL) != "" {
			oc.BaseURL = strings.TrimSpace(sc.BaseURL)
		}
		if !isAccountProvider(provider) && strings.TrimSpace(sc.APIKey) != "" {
			oc.APIKey = strings.TrimSpace(sc.APIKey)
		}
		if strings.TrimSpace(sc.Model) != "" {
			oc.Model = strings.TrimSpace(sc.Model)
		}
		extra := map[string]any{}
		if len(sc.ExtraParams) > 0 {
			extra = copyAnyMap(sc.ExtraParams)
		} else if !sc.ImageGeneration && !sc.VideoGeneration && len(oc.ExtraParams) > 0 {
			extra = copyAnyMap(oc.ExtraParams)
		}
		if re := strings.TrimSpace(sc.ReasoningEffort); !sc.ImageGeneration && !sc.VideoGeneration && re != "" {
			if extra == nil {
				extra = map[string]any{}
			}
			extra["reasoning_effort"] = re
		}
		if len(extra) > 0 {
			oc.ExtraParams = extra
		}
		cfg.OpenAI = oc
		model = oc.Model
	}

	prov, err := llmproviders.BuildWithAuth(cfg, hc, authResolver)
	if err != nil {
		return nil, ""
	}
	return prov, model
}

// ReplaceFromConfigs rebuilds the registry from configs (skips paused specialists).
func (r *Registry) ReplaceFromConfigs(base config.LLMClientConfig, list []config.SpecialistConfig, httpClient *http.Client, toolsReg tools.Registry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.base = base
	r.configs = cloneSpecialistConfigs(list)
	r.httpClient = httpClient
	r.toolsReg = toolsReg
	r.rebuildLocked()
}

func (r *Registry) rebuildLocked() {
	agents := make(map[string]*Agent, len(r.configs))
	for _, sc := range r.configs {
		if sc.Paused {
			continue
		}
		provName := strings.TrimSpace(sc.Provider)
		if provName == "" {
			provName = r.base.Provider
		}
		prov, model := buildProvider(provName, r.base, sc, r.httpClient, r.authResolver)
		if prov == nil || model == "" {
			continue
		}
		// Tool search is enabled whenever this agent has tool access. The old
		// AutoDiscover setting is retained only for config compatibility.
		resolvedAutoDiscover := sc.EnableTools
		resolvedRequestInfo := r.requestInfoEnabled
		if sc.RequestInfoEnabled != nil {
			resolvedRequestInfo = *sc.RequestInfoEnabled
		}
		var toolsView tools.Registry
		if sc.EnableTools && r.toolsReg != nil {
			if resolvedAutoDiscover && r.toolIndex != nil {
				toolsView = tooldiscovery.NewDiscoverableRegistry(r.toolsReg, r.toolIndex, sc.AllowTools, r.maxDiscovered)
			} else {
				toolsView = tools.NewFilteredRegistry(r.toolsReg, sc.AllowTools)
			}
			if resolvedRequestInfo {
				toolsView = tools.NewOverlayRegistry(toolsView, inputrequesttool.New())
			}
			// Peer discovery rides the tool surface, not the prompt. The
			// overlay sits outside the allow-list filter for the same reason
			// request_info does: it is a capability of the runtime rather than
			// a tool an operator opts into per specialist.
			toolsView = tools.NewOverlayRegistry(toolsView, specialistcatalog.New(r))
		} else {
			toolsView = nil
		}

		// Prefix shared base prompt before specialist-specific instructions.
		specialistSystem := prompts.DefaultSystemPromptForMode(r.workdir, r.sandboxMode, sc.System, r.promptOverrides)
		if sc.EnableTools && resolvedAutoDiscover {
			specialistSystem = prompts.EnsureToolDiscoveryInstructions(specialistSystem, r.promptOverrides)
			specialistSystem = tools.AppendDiscoveryCatalog(specialistSystem, r.toolsReg, sc.AllowTools)
		}
		if sc.EnableTools && resolvedRequestInfo {
			specialistSystem = prompts.EnsureRequestInfoInstructions(specialistSystem)
		}

		a := &Agent{
			Name:                       sc.Name,
			Description:                strings.TrimSpace(sc.Description),
			System:                     specialistSystem,
			Model:                      model,
			SummaryContextWindowTokens: sc.SummaryContextWindowTokens,
			EnableTools:                sc.EnableTools,
			RequestInfoEnabled:         resolvedRequestInfo,
			ImageGeneration:            sc.ImageGeneration,
			VideoGeneration:            sc.VideoGeneration,
			AutoDiscover:               resolvedAutoDiscover,
			AllowTools:                 append([]string(nil), sc.AllowTools...),
			ReasoningEffort:            strings.TrimSpace(sc.ReasoningEffort),
			ExtraParams:                sc.ExtraParams,
			Harness:                    cloneHarnessConfig(sc.Harness),
			MaxSteps:                   r.maxSteps,
			ToolOutputTokenLimit:       r.toolOutputLimit,
			provider:                   prov,
			tools:                      toolsView,
			sandboxMode:                r.sandboxMode.Effective(),
		}
		if a.Name != "" {
			agents[a.Name] = a
		}
	}
	r.agents = agents
}

func cloneSpecialistConfigs(list []config.SpecialistConfig) []config.SpecialistConfig {
	if len(list) == 0 {
		return nil
	}
	out := make([]config.SpecialistConfig, 0, len(list))
	for _, sc := range list {
		clone := sc
		if len(sc.AllowTools) > 0 {
			clone.AllowTools = append([]string(nil), sc.AllowTools...)
		}
		if sc.AutoDiscover != nil {
			value := *sc.AutoDiscover
			clone.AutoDiscover = &value
		}
		if sc.RequestInfoEnabled != nil {
			value := *sc.RequestInfoEnabled
			clone.RequestInfoEnabled = &value
		}
		clone.Harness = cloneHarnessConfig(sc.Harness)
		clone.ExtraHeaders = copyStringMap(sc.ExtraHeaders)
		clone.ExtraParams = copyAnyMap(sc.ExtraParams)
		out = append(out, clone)
	}
	return out
}

func cloneHarnessConfig(in *config.HarnessConfig) *config.HarnessConfig {
	if in == nil {
		return nil
	}
	out := *in
	out.TerminalTools = append([]string(nil), in.TerminalTools...)
	out.RequiredSteps = append([]string(nil), in.RequiredSteps...)
	if len(in.ToolPrerequisites) > 0 {
		out.ToolPrerequisites = make(map[string][]config.HarnessPrerequisite, len(in.ToolPrerequisites))
		for tool, prereqs := range in.ToolPrerequisites {
			out.ToolPrerequisites[tool] = append([]config.HarnessPrerequisite(nil), prereqs...)
		}
	} else {
		out.ToolPrerequisites = nil
	}
	out.Compact.PhaseThresholds = append([]float64(nil), in.Compact.PhaseThresholds...)
	return &out
}

func copyStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}

// Names returns sorted agent names.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.agents))
	for k := range r.agents {
		out = append(out, k)
	}
	// no dependency on slices package to keep compat; simple insertion sort
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// ActiveSpecialists returns the registry's non-paused specialists sorted by
// name. It backs the list_active_specialists tool, which is how agents discover
// their delegation targets; the catalog is no longer injected into prompts.
func (r *Registry) ActiveSpecialists() []specialistcatalog.Specialist {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]specialistcatalog.Specialist, 0, len(r.agents))
	for _, a := range r.agents {
		if a == nil {
			continue
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		desc := strings.TrimSpace(a.Description)
		if desc == "" {
			desc = "no description provided"
		}
		out = append(out, specialistcatalog.Specialist{Name: name, Description: desc})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) Get(name string) (*Agent, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.agents[name]
	return a, ok
}

// ConfiguredSystem returns the specialist's raw configured system text (the
// value from specialist configuration, not the composed DefaultSystemPrompt).
// Used by memory jobs so memory instruction overrides can replace this text
// without the full agent runtime prompt envelope.
func (r *Registry) ConfiguredSystem(name string) (string, bool) {
	if r == nil {
		return "", false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, sc := range r.configs {
		if strings.TrimSpace(sc.Name) == name {
			return sc.System, true
		}
	}
	return "", false
}

// Provider exposes the underlying LLM provider for a specialist.
func (a *Agent) Provider() llm.Provider { return a.provider }

// ToolsRegistry returns the filtered tool registry view for this specialist, or nil when tools are disabled.
func (a *Agent) ToolsRegistry() tools.Registry { return a.tools }

// Inference performs a completion with optional history.
// If tools are disabled, no tool schema is sent at all.
// If ReasoningEffort is set, a provider-specific reasoning block is attached.
func (a *Agent) Inference(ctx context.Context, user string, history []llm.Message) (string, error) {
	ctx = sandbox.WithSandboxMode(ctx, sandbox.EffectiveSandboxMode(ctx, a.sandboxMode))
	if a.provider == nil {
		return "", errors.New("provider not configured")
	}
	if a.ImageGeneration {
		msg, err := a.provider.Chat(llm.WithImagePrompt(ctx, llm.ImagePromptOptions{Size: defaultImagePromptSize}), a.buildMessages(nil, user), nil, a.Model)
		if err != nil {
			return "", err
		}
		return msg.Content, nil
	}
	if a.VideoGeneration {
		msg, err := a.provider.Chat(llm.WithVideoPrompt(ctx, llm.VideoPromptOptions{}), a.buildMessages(nil, user), nil, a.Model)
		if err != nil {
			return "", err
		}
		return msg.Content, nil
	}
	msgs := a.buildMessages(history, user)

	// Extra fields for the request: start with configured extra params
	extra := a.mergedExtraParams()

	callWithOptions := func(ctx context.Context, messages []llm.Message, tools []llm.ToolSchema) (llm.Message, error) {
		if p, ok := a.provider.(chatWithOptionsProvider); ok {
			return p.ChatWithOptions(ctx, messages, tools, a.Model, extra)
		}
		return a.provider.Chat(ctx, messages, tools, a.Model)
	}

	if a.EnableTools && a.tools != nil {
		runTools := tools.ForRun(a.tools)
		for step := 0; a.inferenceStepAllowed(step); step++ {
			msg, err := callWithOptions(ctx, msgs, runTools.Schemas())
			if err != nil {
				return "", err
			}
			msg.ToolCalls = ensureSpecialistToolCallIDs(msgs, llm.NormalizeToolCalls(msg.ToolCalls), step)
			if len(msg.ToolCalls) == 0 {
				return msg.Content, nil
			}
			msgs = append(msgs, msg)
			dispatchCtx := tools.WithProvider(ctx, a.provider)
			for _, tc := range msg.ToolCalls {
				payload, err := runTools.Dispatch(dispatchCtx, tc.Name, tc.Args)
				if err != nil {
					payload = []byte("{" + strconv.Quote("error") + ":" + strconv.Quote(err.Error()) + "}")
				}
				content := string(payload)
				// Tool output is bounded once, here at the tool boundary, keeping
				// head and tail. file_read paginates itself and stays intact.
				if a.ToolOutputTokenLimit >= 0 && tc.Name != "file_read" {
					content, _ = budget.ClipToolOutput(content, a.ToolOutputTokenLimit)
				}
				msgs = append(msgs, llm.Message{Role: "tool", Content: content, ToolID: tc.ID})
			}
		}
		return "", agent.MaxStepsExceededError{MaxSteps: a.MaxSteps}
	}

	resp, err := callWithOptions(ctx, msgs, a.toolSchemas())
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

func (a *Agent) inferenceStepAllowed(step int) bool {
	return a.MaxSteps <= 0 || step < a.MaxSteps
}

func (a *Agent) toolSchemas() []llm.ToolSchema {
	if !a.EnableTools {
		return nil
	}
	if a.tools == nil {
		return []llm.ToolSchema{}
	}
	return a.tools.Schemas()
}

func ensureSpecialistToolCallIDs(msgs []llm.Message, toolCalls []llm.ToolCall, step int) []llm.ToolCall {
	if len(toolCalls) == 0 {
		return toolCalls
	}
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
		if id == "" {
			id = specialistToolCallID(step, i, 0)
		}
		if _, exists := used[id]; exists {
			for suffix := 1; ; suffix++ {
				candidate := specialistToolCallID(step, i, suffix)
				if _, usedCandidate := used[candidate]; !usedCandidate {
					id = candidate
					break
				}
			}
		}
		toolCalls[i].ID = id
		used[id] = struct{}{}
	}
	return toolCalls
}

func specialistToolCallID(step, index, suffix int) string {
	id := specialistInferenceToolCallPrefix + "-" + strconv.Itoa(step) + "-" + strconv.Itoa(index+1)
	if suffix > 0 {
		id += "-" + strconv.Itoa(suffix)
	}
	return id
}

// Stream performs a best-effort streaming completion. Tool schemas are omitted
// to avoid multi-step tool execution loops during live streaming.
func (a *Agent) Stream(ctx context.Context, user string, history []llm.Message, handler llm.StreamHandler) error {
	if a.provider == nil {
		return errors.New("provider not configured")
	}
	if a.ImageGeneration {
		return a.provider.ChatStream(llm.WithImagePrompt(ctx, llm.ImagePromptOptions{Size: defaultImagePromptSize}), a.buildMessages(nil, user), nil, a.Model, handler)
	}
	if a.VideoGeneration {
		return a.provider.ChatStream(llm.WithVideoPrompt(ctx, llm.VideoPromptOptions{}), a.buildMessages(nil, user), nil, a.Model, handler)
	}
	msgs := a.buildMessages(history, user)
	// Streaming path intentionally skips tool schemas to avoid executing tools
	// mid-stream. This keeps the UX similar to a plain chat completion.
	return a.provider.ChatStream(ctx, msgs, nil, a.Model, handler)
}

func (a *Agent) buildMessages(history []llm.Message, user string) []llm.Message {
	if a.ImageGeneration || a.VideoGeneration {
		if strings.TrimSpace(user) == "" {
			return nil
		}
		return []llm.Message{{Role: "user", Content: user}}
	}
	msgs := make([]llm.Message, 0, len(history)+2)
	if sys := strings.TrimSpace(a.System); sys != "" {
		msgs = append(msgs, llm.Message{Role: "system", Content: prompts.EnsureCurrentDate(sys)})
	}
	msgs = append(msgs, history...)
	if strings.TrimSpace(user) != "" {
		msgs = append(msgs, llm.Message{Role: "user", Content: user})
	}
	return msgs
}

func (a *Agent) mergedExtraParams() map[string]any {
	if len(a.ExtraParams) == 0 && a.ReasoningEffort == "" {
		return nil
	}
	extra := make(map[string]any, len(a.ExtraParams)+1)
	maps.Copy(extra, a.ExtraParams)
	if a.ReasoningEffort != "" && extra["reasoning_effort"] == nil {
		extra["reasoning_effort"] = a.ReasoningEffort
	}
	return extra
}

// headerTransport injects static headers into every request.
type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

type specialistTokenizeBypassTransport struct {
	base http.RoundTripper
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	for k, v := range t.headers {
		r.Header.Set(k, v)
	}
	return t.base.RoundTrip(r)
}

func (t *specialistTokenizeBypassTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req != nil && req.Method == http.MethodPost && strings.HasSuffix(strings.TrimSpace(req.URL.Path), "/tokenize") {
		body := `{"tokens":[]}`
		return &http.Response{
			StatusCode:    http.StatusOK,
			Status:        "200 OK",
			Header:        http.Header{"Content-Type": []string{"application/json"}},
			Body:          io.NopCloser(strings.NewReader(body)),
			ContentLength: int64(len(body)),
			Request:       req,
		}, nil
	}
	return t.base.RoundTrip(req)
}
