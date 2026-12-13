package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"manifold/internal/agent/prompts"
	"manifold/internal/agent/skillstate"
	"manifold/internal/browser"
	"manifold/internal/llm"
	"manifold/internal/observability"
)

// SkillStateTransition reports one accepted state-mode step. Reasoning is
// carried here for telemetry only: it is never fed back into a prompt.
type SkillStateTransition struct {
	Step        int                     `json:"step"`
	State       map[string]any          `json:"state"`
	Patch       map[string]any          `json:"patch"`
	Version     int                     `json:"version"`
	Reasoning   string                  `json:"reasoning,omitempty"`
	Action      string                  `json:"action,omitempty"`
	Done        bool                    `json:"done,omitempty"`
	Attempts    int                     `json:"attempts"`
	Diagnostics []skillstate.Diagnostic `json:"diagnostics,omitempty"`
}

func skillStateCheckpointKey(step int) string {
	return fmt.Sprintf("skillstate:%d", step)
}

// skillStateCheckpoint records the outcome of a completed step. The execution
// state is the whole checkpoint: unlike a transcript run there is no message
// history to replay, so a resumed run picks up from the state alone.
type skillStateCheckpoint struct {
	State       map[string]any       `json:"state"`
	Version     int                  `json:"version"`
	Observation string               `json:"observation"`
	Images      []llm.GeneratedImage `json:"images,omitempty"`
	Done        bool                 `json:"done"`
	Final       string               `json:"final"`
}

// skillStateSpec fills the specification's optional fields from the engine, so
// a caller that only sets SkillStateEnabled still gets a working run.
func (e *Engine) skillStateSpec() skillstate.Spec {
	spec := e.SkillStateSpec
	if strings.TrimSpace(spec.Instructions) == "" {
		spec.Instructions = e.System
	}
	spec.Instructions = prompts.EnsureCurrentDate(spec.Instructions)
	if len(spec.Actions) == 0 && e.Tools != nil {
		spec.Actions = e.Tools.Schemas()
	}
	return spec
}

func (e *Engine) skillStateMaxSteps() int {
	if e.SkillStateConfig.MaxSteps > 0 {
		return e.SkillStateConfig.MaxSteps
	}
	return e.MaxSteps
}

// runSkillStateLoop executes the run as validated state transitions instead of
// a growing transcript. Each step renders a fresh prompt from the skill
// specification, the current state, and the latest observation; the model's
// reasoning is dropped once its patch is applied, so prompt size is bounded by
// the state rather than by how many steps have run.
//
// Summarization and context-budget trimming are deliberately not called here:
// there is no accumulating history for them to compact.
func (e *Engine) runSkillStateLoop(ctx context.Context, userInput string, stream bool, history ...llm.Message) (string, error) {
	log := observability.LoggerWithTrace(ctx)
	spec := e.skillStateSpec()
	maxSteps := e.skillStateMaxSteps()

	state := skillstate.NewState(spec.InitialState)
	observation := llm.Message{Content: userInput}

	var live skillstate.StreamObserver
	if stream {
		live = engineStreamObserver{engine: e}
	}

	for step := 0; maxSteps <= 0 || step < maxSteps; step++ {
		checkpoint, found, err := e.loadSkillStateCheckpoint(ctx, step)
		if err != nil {
			return "", err
		}
		if found {
			log.Info().Int("step", step).Msg("engine_skillstate_replay_checkpoint")
			state = skillstate.RestoreState(checkpoint.State, checkpoint.Version)
			observation = llm.Message{Content: checkpoint.Observation, Images: checkpoint.Images}
			if checkpoint.Done {
				return checkpoint.Final, nil
			}
			continue
		}

		if step == 0 && e.Memory != nil && !e.DisableMemory {
			msgs := e.augmentWithUnifiedMemory(ctx, userInput, BuildInitialLLMMessages(e.System, userInput, history))
			if len(msgs) > 0 && msgs[len(msgs)-1].Role == "user" {
				observation.Content = msgs[len(msgs)-1].Content
			}
		}
		log.Debug().Int("step", step).Int("state_keys", state.Len()).Msg("engine_skillstate_step_start")

		result, err := skillstate.RunStep(ctx, skillstate.StepRequest{
			Provider:          e.LLM,
			Model:             e.model(),
			Spec:              spec,
			State:             state,
			Observation:       observation.Content,
			ObservationImages: observation.Images,
			Config:            e.SkillStateConfig,
			Live:              live,
		})
		if err != nil {
			log.Error().Err(err).Int("step", step).Msg("engine_skillstate_step_error")
			return "", err
		}

		// The prompt is reported after the call because RunStep owns retries;
		// its size is the point of the mode, so it is worth surfacing.
		if step == 0 && len(result.Prompt) > 0 && e.evidenceMessage != "" {
			last := &result.Prompt[len(result.Prompt)-1]
			prefix, _, ok := strings.Cut(last.Content, "Latest Observation:\n")
			if ok {
				prefix += "Latest Observation:\n"
				e.evidenceMessage = prefix + e.evidenceMessage
				for i := range e.memoryCandidates {
					e.memoryCandidates[i].End += len(prefix)
				}
				last.CarriesMemory = true
			}
		}
		requestID := e.emitLLMRequest(ctx, result.Prompt, []llm.ToolSchema{skillstate.StepToolSchema(spec)}, e.model())
		if requestID != "" && e.AgentTracer != nil {
			e.AgentTracer.Trace(AgentTrace{Type: "llm_request", Agent: e.AgentRole, Model: e.model(), Depth: e.AgentDepth, LLMRequestID: requestID})
		}
		e.emitContextMetrics(ctx, result.Prompt, ContextMetricPhasePreModel, nil, 0)

		state = result.Next
		e.emitSkillStateTransition(step, state, result)
		e.emitAssistantMessage(skillStateAssistantMessage(step, result.Step))

		if result.Step.Done {
			final := result.Step.Result
			log.Info().Int("step", step).Int("final_len", len(final)).Msg("engine_skillstate_final")
			if err := e.saveSkillStateCheckpoint(ctx, step, state, observation, true, final); err != nil {
				return "", err
			}
			return final, nil
		}
		if result.Step.Action == nil {
			return "", SkillStateNoActionError{Step: step}
		}

		observation, err = e.executeSkillStateAction(ctx, step, result.Step.Action)
		if err != nil {
			return "", err
		}
		if err := e.saveSkillStateCheckpoint(ctx, step, state, observation, false, ""); err != nil {
			return "", err
		}
	}

	return "", MaxStepsExceededError{MaxSteps: maxSteps}
}

// executeSkillStateAction runs the selected action through the normal tool
// path, so policy checks, delegation, checkpointing, and tool callbacks behave
// exactly as they do in a transcript run. The result becomes the next
// observation and replaces the previous one rather than accumulating.
func (e *Engine) executeSkillStateAction(ctx context.Context, step int, action *skillstate.Action) (llm.Message, error) {
	call := llm.ToolCall{
		Name: action.Tool,
		Args: action.Args,
		ID:   fmt.Sprintf("skillstate-%d", step),
	}
	if len(call.Args) == 0 {
		call.Args = json.RawMessage("{}")
	}

	if e.OnToolStartWithTitle != nil {
		e.OnToolStartWithTitle(call.Name, e.toolTitle(call.Name), safeBrowserArgs(call.Name, call.Args), call.ID)
	} else if e.OnToolStart != nil {
		e.OnToolStart(call.Name, safeBrowserArgs(call.Name, call.Args), call.ID)
	}

	// Tool failures come back embedded in the payload and become the next
	// observation; only a durable suspension surfaces as an error here.
	toolMsg, err := e.executeToolCallForStep(e.toolDispatchContext(ctx, call), call, step)
	if err != nil {
		return llm.Message{}, err
	}
	if e.OnTurnMessage != nil {
		e.OnTurnMessage(browserSafeEvent(toolMsg))
	}
	if guardErr := e.recordToolOutcome(call, toolMsg.Content); guardErr != nil {
		return llm.Message{}, guardErr
	}
	return toolMsg, nil
}

// skillStateAssistantMessage synthesizes the assistant turn for observability
// and persistence. State-mode prompts are rebuilt from the state each step, so
// nothing here is ever read back into a prompt; it exists so the UI, episode
// log, and audit trail still see what the model did.
func skillStateAssistantMessage(step int, s skillstate.Step) llm.Message {
	msg := llm.Message{Role: "assistant", Content: s.Reasoning}
	if s.Done {
		msg.Content = s.Result
		return msg
	}
	if s.Action != nil {
		args := s.Action.Args
		if len(args) == 0 {
			args = json.RawMessage("{}")
		}
		msg.ToolCalls = []llm.ToolCall{{
			Name: s.Action.Tool,
			Args: args,
			ID:   fmt.Sprintf("skillstate-%d", step),
		}}
	}
	return msg
}

func (e *Engine) emitSkillStateTransition(step int, state skillstate.State, result skillstate.StepResult) {
	if e.OnSkillState == nil {
		return
	}
	transition := SkillStateTransition{
		Step:        step,
		State:       state.Snapshot(),
		Patch:       map[string]any(result.Step.Patch),
		Version:     state.Version(),
		Reasoning:   result.Step.Reasoning,
		Done:        result.Step.Done,
		Attempts:    result.Attempts,
		Diagnostics: result.Diagnostics,
	}
	if result.Step.Action != nil {
		transition.Action = result.Step.Action.Tool
	}
	e.OnSkillState(transition)
}

func (e *Engine) loadSkillStateCheckpoint(ctx context.Context, step int) (skillStateCheckpoint, bool, error) {
	var checkpoint skillStateCheckpoint
	found, err := e.loadCheckpoint(ctx, skillStateCheckpointKey(step), &checkpoint)
	return checkpoint, found, err
}

func (e *Engine) saveSkillStateCheckpoint(ctx context.Context, step int, state skillstate.State, observation llm.Message, done bool, final string) error {
	if browser.Used(ctx) {
		observation = llm.Message{Content: "Browser observation expired. Request fresh consent."}
	}
	return e.saveCheckpoint(ctx, skillStateCheckpointKey(step), skillStateCheckpoint{
		State:       state.Snapshot(),
		Version:     state.Version(),
		Observation: observation.Content,
		Images:      observation.Images,
		Done:        done,
		Final:       final,
	})
}
