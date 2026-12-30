package agents

import (
	"context"
	"fmt"
	"strings"
	"time"

	"manifold/internal/agent"
	"manifold/internal/agent/inputrequest"
	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/prompts"
	"manifold/internal/agents"
	"manifold/internal/browser"
	"manifold/internal/llm"
	"manifold/internal/media"
	"manifold/internal/observability"
	"manifold/internal/policy"
	"manifold/internal/sandbox"
	"manifold/internal/tools"
	inputrequesttool "manifold/internal/tools/inputrequest"
	"manifold/internal/workspaces"
)

// Delegator bridges agent-to-agent calls directly through the agent engine
// rather than the tool registry. It supports tracing nested interactions so
// UIs can render sub-agent activity.
type Delegator struct {
	reg                  tools.Registry
	specReg              *agents.Registry
	wsMgr                workspaces.WorkspaceManager
	defaultSys           string
	defaultMaxStep       int
	defaultTimeout       time.Duration
	lexMinifyLevel       int
	lexMinifyZones       int
	lexMinifyCurrentMax  int
	toolOutputTokenLimit int
	memoryRuntime        *memory.Runtime
	evolvingMemory       *memory.EvolvingMemory
	reMemLLM             llm.Provider
	reMemModel           string
	reMemMaxSteps        int
	beliefStore          belief.Store
	beliefDistiller      belief.Distiller
	beliefRetriever      belief.Retriever
	beliefGraph          belief.Graph
	beliefMaxItems       int
	beliefMaxTokens      int
	beliefThreshold      float64
	policyEnforcer       policy.Enforcer
	teamDelegator        agent.TeamDelegator
}

const defaultImagePromptSize = "1K"

type delegateRunConfig struct {
	disableTools         bool
	dispatchCtx          context.Context
	provider             llm.Provider
	toolsReg             tools.Registry
	system               string
	model                string
	imageGeneration      bool
	videoGeneration      bool
	inputRequestsEnabled bool
	maxSteps             int
	history              []llm.Message
}

func NewDelegator(reg tools.Registry, specReg *agents.Registry, wsMgr workspaces.WorkspaceManager, defaultMaxSteps int) *Delegator {
	return &Delegator{reg: reg, specReg: specReg, wsMgr: wsMgr, defaultSys: "You are a helpful assistant.", defaultMaxStep: defaultMaxSteps}
}

func (d *Delegator) SetDefaultTimeout(seconds int) {
	if seconds > 0 {
		d.defaultTimeout = time.Duration(seconds) * time.Second
	}
}

func (d *Delegator) SetLexMinify(level, zones, currentMax int) {
	d.lexMinifyLevel = level
	d.lexMinifyZones = zones
	d.lexMinifyCurrentMax = currentMax
}

// SetToolOutputTokenLimit sets the per-result tool output budget applied by
// delegated engines. 0 uses the default; a negative value disables clipping.
func (d *Delegator) SetToolOutputTokenLimit(limit int) {
	d.toolOutputTokenLimit = limit
}

// SetRegistry updates the internal tools registry used by delegated agent runs.
// This allows the orchestrator to rebuild its tool registry (e.g., allowlists)
// and propagate the change to the delegator without recreating it.
func (d *Delegator) SetRegistry(reg tools.Registry) {
	d.reg = reg
}

func (d *Delegator) SetEvolvingMemory(em *memory.EvolvingMemory) {
	d.evolvingMemory = em
}

func (d *Delegator) SetMemoryRuntime(runtime *memory.Runtime) {
	d.memoryRuntime = runtime
}

func (d *Delegator) ConfigureReMem(provider llm.Provider, model string, maxInnerSteps int) {
	d.reMemLLM = provider
	d.reMemModel = model
	d.reMemMaxSteps = maxInnerSteps
}

func (d *Delegator) SetBeliefMemory(store belief.Store) {
	d.beliefStore = store
}

func (d *Delegator) SetBeliefDistiller(distiller belief.Distiller) {
	d.beliefDistiller = distiller
}

func (d *Delegator) SetBeliefRetriever(retriever belief.Retriever, maxItems, maxTokens int) {
	d.beliefRetriever = retriever
	d.beliefMaxItems = maxItems
	d.beliefMaxTokens = maxTokens
}

func (d *Delegator) SetBeliefLifecycle(graph belief.Graph, promotionThreshold float64) {
	d.beliefGraph = graph
	d.beliefThreshold = promotionThreshold
}

func (d *Delegator) SetPolicyEnforcer(enforcer policy.Enforcer) {
	d.policyEnforcer = enforcer
}

func (d *Delegator) SetTeamDelegator(delegator agent.TeamDelegator) {
	d.teamDelegator = delegator
}

func (d *Delegator) Run(ctx context.Context, req agent.DelegateRequest, tracer agent.AgentTracer) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dispatchCtx, err := d.dispatchContext(ctx, req)
	if err != nil {
		return "", err
	}
	cfg, err := d.runConfig(dispatchCtx, req)
	if err != nil {
		return "", fmt.Errorf("no llm provider available for delegated agent")
	}
	runCtx, cancel := d.runContext(cfg.dispatchCtx, req)
	if cancel != nil {
		defer cancel()
	}
	if cfg.imageGeneration {
		runCtx = llm.WithImagePrompt(runCtx, llm.ImagePromptOptions{Size: defaultImagePromptSize})
	}
	if cfg.videoGeneration {
		runCtx = llm.WithVideoPrompt(runCtx, llm.VideoPromptOptions{})
	}
	runCtx = inputrequest.WithRunMetadata(runCtx, inputrequest.RunMetadata{
		Agent:        req.AgentName,
		Model:        cfg.model,
		CallID:       req.CallID,
		ParentCallID: req.ParentCallID,
		Depth:        req.Depth,
	})
	d.traceStart(tracer, req, cfg)

	eng := d.newEngine(cfg, req, tracer)
	d.configureRuntimeFeatures(eng, cfg, req)
	d.attachTracer(eng, tracer, req, cfg.model)
	eng.AttachTokenizer(cfg.provider, nil)

	baseDir := sandbox.ResolveBaseDir(runCtx, d.defaultWorkdir())
	var savedImages []media.SavedImage
	var savedVideos []media.SavedVideo
	prevOnAssistant := eng.OnAssistant
	eng.OnAssistant = func(msg llm.Message) {
		if prevOnAssistant != nil {
			prevOnAssistant(msg)
		}
		if len(msg.Images) > 0 {
			saved := media.SaveImages(baseDir, msg.Images, req.ProjectID)
			if len(saved) > 0 {
				savedImages = append(savedImages, saved...)
				if tracer != nil {
					for _, img := range saved {
						tracer.Trace(agent.AgentTrace{
							Type:         "agent_image",
							Agent:        req.AgentName,
							Model:        cfg.model,
							CallID:       req.CallID,
							ParentCallID: req.ParentCallID,
							Depth:        req.Depth,
							Role:         "assistant",
							Media: &agent.GeneratedMediaTrace{
								Name:     img.Name,
								MIME:     img.MIME,
								DataURL:  img.DataURL,
								URL:      img.URL,
								RelPath:  img.RelPath,
								FilePath: img.FullPath,
							},
						})
					}
				}
			}
		}
		if len(msg.Videos) > 0 {
			saved := media.SaveVideos(baseDir, msg.Videos, req.ProjectID)
			if len(saved) > 0 {
				savedVideos = append(savedVideos, saved...)
				if tracer != nil {
					for _, video := range saved {
						tracer.Trace(agent.AgentTrace{
							Type:         "agent_video",
							Agent:        req.AgentName,
							Model:        cfg.model,
							CallID:       req.CallID,
							ParentCallID: req.ParentCallID,
							Depth:        req.Depth,
							Role:         "assistant",
							Media: &agent.GeneratedMediaTrace{
								Name:     video.Name,
								MIME:     video.MIME,
								DataURL:  video.DataURL,
								URL:      video.URL,
								RelPath:  video.RelPath,
								FilePath: video.FullPath,
							},
						})
					}
				}
			}
		}
	}

	observability.LoggerWithTrace(ctx).Info().Str("agent_delegate", req.AgentName).Msg("delegated_agent_start")
	if req.Depth == 1 && strings.TrimSpace(req.AgentName) != "" && (req.EnableTools == nil || *req.EnableTools) && !cfg.imageGeneration && !cfg.videoGeneration {
		runCtx = browser.ForAgent(runCtx)
	}
	out, err := eng.RunStream(runCtx, req.Prompt, cfg.history)
	if err != nil {
		d.traceError(tracer, req, cfg.model, err)
		return "", err
	}
	if len(savedImages) > 0 {
		out = media.AppendImageSummary(out, savedImages)
	}
	if len(savedVideos) > 0 {
		out = media.AppendVideoSummary(out, savedVideos)
	}
	d.traceFinal(tracer, req, cfg.model, out)
	return out, nil
}

func (d *Delegator) defaultWorkdir() string {
	if d.specReg != nil {
		return d.specReg.Workdir()
	}
	return ""
}

func (d *Delegator) dispatchContext(ctx context.Context, req agent.DelegateRequest) (context.Context, error) {
	if req.ProjectID == "" || d.wsMgr == nil {
		return ctx, nil
	}
	ws, err := d.wsMgr.Checkout(ctx, req.UserID, req.ProjectID, "")
	if err != nil {
		return ctx, fmt.Errorf("workspace checkout failed: %w", err)
	}
	if ws.BaseDir == "" {
		return ctx, nil
	}
	return sandbox.WithAuthorizedRoot(ctx, ws.BaseDir), nil
}

func (d *Delegator) runConfig(dispatchCtx context.Context, req agent.DelegateRequest) (delegateRunConfig, error) {
	cfg := delegateRunConfig{
		dispatchCtx:          dispatchCtx,
		toolsReg:             d.reg,
		system:               d.defaultSys,
		inputRequestsEnabled: true,
		maxSteps:             d.maxSteps(req.MaxSteps),
		history:              req.History,
	}
	d.applyAgentConfig(&cfg, req.AgentName)
	if baseDir, ok := sandbox.BaseDirFromContext(dispatchCtx); ok {
		var configuredWorkdir string
		if d.specReg != nil {
			configuredWorkdir = d.specReg.Workdir()
		}
		cfg.system = prompts.RebindWorkdir(cfg.system, configuredWorkdir, baseDir)
	}
	if cfg.provider == nil {
		cfg.provider = tools.ProviderFromContext(dispatchCtx)
	}
	if cfg.provider == nil {
		return cfg, fmt.Errorf("missing provider")
	}
	d.applyToolPolicy(&cfg, req)
	return cfg, nil
}

func (d *Delegator) applyAgentConfig(cfg *delegateRunConfig, agentName string) {
	if agentName == "" || d.specReg == nil {
		return
	}
	a, ok := d.specReg.Get(agentName)
	if !ok || a == nil {
		return
	}
	cfg.provider = a.Provider()
	cfg.toolsReg = a.ToolsRegistry()
	cfg.disableTools = !a.EnableTools
	cfg.inputRequestsEnabled = a.EnableTools && a.RequestInfoEnabled
	cfg.imageGeneration = a.ImageGeneration
	cfg.videoGeneration = a.VideoGeneration
	cfg.system = a.System
	cfg.model = a.Model
	if a.EnableTools && cfg.toolsReg == nil {
		cfg.toolsReg = tools.NewRegistry()
	}
}

func (d *Delegator) maxSteps(requested int) int {
	if requested > 0 {
		return requested
	}
	return d.defaultMaxStep
}

func (d *Delegator) applyToolPolicy(cfg *delegateRunConfig, req agent.DelegateRequest) {
	if cfg.disableTools || req.EnableTools != nil && !*req.EnableTools {
		cfg.disableTools = true
		cfg.toolsReg = tools.NewRegistry()
		cfg.inputRequestsEnabled = false
	} else if cfg.toolsReg == nil {
		cfg.toolsReg = tools.NewRegistry()
	}
	if cfg.inputRequestsEnabled {
		cfg.toolsReg = tools.NewOverlayRegistry(cfg.toolsReg, inputrequesttool.New())
	}
	if cfg.imageGeneration || cfg.videoGeneration {
		cfg.disableTools = true
		cfg.toolsReg = tools.NewRegistry()
		cfg.system = ""
		cfg.maxSteps = 1
		cfg.history = nil
	}
}

func (d *Delegator) runContext(dispatchCtx context.Context, req agent.DelegateRequest) (context.Context, context.CancelFunc) {
	if req.TimeoutSeconds > 0 {
		return context.WithTimeout(dispatchCtx, time.Duration(req.TimeoutSeconds)*time.Second)
	}
	if _, has := dispatchCtx.Deadline(); !has && d.defaultTimeout > 0 {
		return context.WithTimeout(dispatchCtx, d.defaultTimeout)
	}
	return dispatchCtx, nil
}

func (d *Delegator) newEngine(cfg delegateRunConfig, req agent.DelegateRequest, tracer agent.AgentTracer) *agent.Engine {
	eng := &agent.Engine{
		LLM:                       cfg.provider,
		Tools:                     cfg.toolsReg,
		MaxSteps:                  cfg.maxSteps,
		System:                    prompts.EnsureMemoryInstructions(cfg.system),
		Model:                     cfg.model,
		SessionID:                 req.SessionID,
		ProjectID:                 req.ProjectID,
		ObjectiveID:               req.ObjectiveID,
		UserID:                    req.UserID,
		AgentRole:                 req.AgentName,
		BeliefStore:               d.beliefStore,
		BeliefDistiller:           d.beliefDistiller,
		BeliefRetriever:           d.beliefRetriever,
		BeliefGraph:               d.beliefGraph,
		BeliefMaxBeliefsPerPrompt: d.beliefMaxItems,
		BeliefPromptTokenBudget:   d.beliefMaxTokens,
		BeliefPromotionThreshold:  d.beliefThreshold,
		PolicyEnforcer:            d.policyEnforcer,
		EvolvingMemory:            d.evolvingMemory,
		Memory:                    d.memoryRuntime.Clone(),
		DisableMemory:             req.DisableEvolvingMemory || req.DisableBeliefMemory,
		DisableEvolvingMemory:     req.DisableEvolvingMemory,
		DisableBeliefMemory:       req.DisableBeliefMemory,
		Delegator:                 d,
		TeamDelegator:             d.teamDelegator,
		AgentTracer:               tracer,
		AgentDepth:                req.Depth,
		LexMinifyLevel:            d.lexMinifyLevel,
		LexMinifyZones:            d.lexMinifyZones,
		LexMinifyCurrentMax:       d.lexMinifyCurrentMax,
		ToolOutputTokenLimit:      d.toolOutputTokenLimit,
	}
	if cfg.disableTools {
		eng.Delegator = nil
		eng.TeamDelegator = nil
	}
	return eng
}

func (d *Delegator) configureRuntimeFeatures(eng *agent.Engine, cfg delegateRunConfig, req agent.DelegateRequest) {
	if req.DisableBeliefMemory {
		eng.Memory = nil
		eng.DisableMemory = true
		eng.BeliefStore = nil
		eng.BeliefDistiller = nil
		eng.BeliefRetriever = nil
		eng.BeliefGraph = nil
		eng.PolicyEnforcer = nil
	}
	if req.DisableEvolvingMemory {
		eng.Memory = nil
		eng.DisableMemory = true
		eng.EvolvingMemory = nil
	}
	if cfg.imageGeneration || cfg.videoGeneration {
		eng.System = ""
		eng.UserPromptContext = ""
		eng.EvolvingMemory = nil
		eng.Memory = nil
		eng.DisableMemory = true
		eng.DisableEvolvingMemory = true
		eng.Delegator = nil
		eng.TeamDelegator = nil
		eng.BeliefStore = nil
		eng.BeliefDistiller = nil
		eng.BeliefRetriever = nil
		eng.BeliefGraph = nil
		eng.PolicyEnforcer = nil
		eng.DisableBeliefMemory = true
		eng.SummaryEnabled = false
		eng.SetSkipInitialSummarization(true)
	}
	if !cfg.imageGeneration && !cfg.videoGeneration && !req.DisableEvolvingMemory && d.evolvingMemory != nil && d.reMemLLM != nil {
		eng.ReMemEnabled = true
		eng.ReMemController = memory.NewReMemController(memory.ReMemConfig{
			LLM:           d.reMemLLM,
			Model:         d.reMemModel,
			Memory:        d.evolvingMemory,
			MaxInnerSteps: d.reMemMaxSteps,
		})
	}
}

func (d *Delegator) attachTracer(eng *agent.Engine, tracer agent.AgentTracer, req agent.DelegateRequest, model string) {
	if tracer != nil {
		eng.OnDelta = func(delta string) {
			if delta == "" {
				return
			}
			tracer.Trace(agent.AgentTrace{Type: "agent_delta", Agent: req.AgentName, Model: model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, Content: delta, Role: "assistant"})
		}
		eng.OnToolStartWithTitle = func(name string, title string, args []byte, toolID string) {
			activityTitle := toolActivityTitle(name, title)
			tracer.Trace(agent.AgentTrace{Type: "agent_tool_start", Agent: req.AgentName, Model: model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, Title: activityTitle, ToolName: name, ToolTitle: activityTitle, Args: string(args), ToolID: toolID})
		}
		eng.OnToolWithTitle = func(name string, title string, args []byte, result []byte, toolID string) {
			activityTitle := toolActivityTitle(name, title)
			tracer.Trace(agent.AgentTrace{Type: "agent_tool_result", Agent: req.AgentName, Model: model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, Title: activityTitle, ToolName: name, ToolTitle: activityTitle, Args: string(args), Data: string(result), ToolID: toolID})
		}
		eng.OnThoughtSummary = func(summary string) {
			if summary == "" {
				return
			}
			tracer.Trace(agent.AgentTrace{Type: "agent_thought_summary", Agent: req.AgentName, Model: model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, ThoughtSummary: summary})
		}
		previousLLMRequest := eng.OnLLMRequest
		eng.OnLLMRequest = func(snapshot agent.LLMRequestSnapshot) {
			if previousLLMRequest != nil {
				previousLLMRequest(snapshot)
			}
			tracer.Trace(agent.AgentTrace{Type: "llm_request", Agent: req.AgentName, Model: model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, LLMRequestID: snapshot.ID})
		}
	}
}

func toolActivityTitle(name string, title string) string {
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		return trimmed
	}
	return tools.HumanizeToolName(name)
}

func (d *Delegator) traceStart(tracer agent.AgentTracer, req agent.DelegateRequest, cfg delegateRunConfig) {
	if tracer == nil {
		return
	}
	tracer.Trace(agent.AgentTrace{Type: "agent_start", Agent: req.AgentName, Model: cfg.model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, Content: req.Prompt})
}

func (d *Delegator) traceError(tracer agent.AgentTracer, req agent.DelegateRequest, model string, err error) {
	if tracer == nil {
		return
	}
	tracer.Trace(agent.AgentTrace{Type: "agent_error", Agent: req.AgentName, Model: model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, Error: err.Error()})
}

func (d *Delegator) traceFinal(tracer agent.AgentTracer, req agent.DelegateRequest, model, out string) {
	if tracer == nil {
		return
	}
	tracer.Trace(agent.AgentTrace{Type: "agent_final", Agent: req.AgentName, Model: model, CallID: req.CallID, ParentCallID: req.ParentCallID, Depth: req.Depth, Content: out})
}
