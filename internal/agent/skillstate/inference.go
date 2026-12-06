package skillstate

import (
	"context"
	"fmt"
	"strings"

	"manifold/internal/llm"
)

// StreamObserver receives streaming output while a step generates. Text from a
// rejected attempt is rolled back through Reset, which receives the text that
// was already forwarded; each consumer measures it in its own unit.
type StreamObserver interface {
	OnDelta(string)
	OnThoughtSummary(string)
	Reset(rejected string)
}

// StepRequest describes one turn of the SKILL.state loop.
type StepRequest struct {
	Provider          llm.Provider
	Model             string
	Spec              Spec
	State             State
	Observation       string
	ObservationImages []llm.GeneratedImage
	Config            RunConfig
	// Live streams output as it generates. When nil, the step is a single
	// blocking call.
	Live StreamObserver
}

// StepResult carries the accepted step and the successor state.
type StepResult struct {
	Step Step
	// Next is the merged state; it equals the input state when the patch was
	// empty or the step made no change.
	Next     State
	Attempts int
	// Diagnostics are the advisory warnings from the accepted attempt.
	Diagnostics []Diagnostic
	// Prompt is the exact message list sent for the accepted attempt, for
	// observability. Its size does not grow with the run.
	Prompt []llm.Message
}

// RunStep performs one validated state transition: render the prompt, ask the
// model for a patch and an action, and merge the patch only if it validates. A
// rejected patch leaves the state untouched and is retried with the
// diagnostics appended to the observation.
func RunStep(ctx context.Context, req StepRequest) (StepResult, error) {
	if req.Provider == nil {
		return StepResult{Next: req.State}, ErrNilProvider
	}
	cfg := normalizeRunConfig(req.Config)
	validator := NewValidator(req.Spec, cfg)
	schemas := []llm.ToolSchema{StepToolSchema(req.Spec)}
	observation := req.Observation

	var lastDiags []Diagnostic
	for attempt := 0; attempt <= cfg.MaxRetriesPerStep; attempt++ {
		prompt := Render(req.Spec, req.State, observation, cfg)
		prompt[len(prompt)-1].Images = req.ObservationImages

		msg, forwarded, err := call(ctx, req, prompt, schemas)
		if err != nil {
			return StepResult{Next: req.State, Attempts: attempt + 1, Prompt: prompt}, err
		}

		step, decodeErr := DecodeStep(msg)
		if decodeErr != nil {
			lastDiags = []Diagnostic{{
				Severity: SeverityError,
				Code:     CodeMalformedStep,
				Message:  fmt.Sprintf("%v; reply with a single %s call carrying reasoning and state_patch", decodeErr, StepToolName),
			}}
		} else {
			result := validator.ValidateStep(req.State, step)
			if result.Valid {
				return StepResult{
					Step:        step,
					Next:        result.Next,
					Attempts:    attempt + 1,
					Diagnostics: result.Diagnostics,
					Prompt:      prompt,
				}, nil
			}
			lastDiags = result.Diagnostics
		}

		// The attempt was rejected: drop any text already streamed for it so
		// consumers never see a discarded patch.
		if req.Live != nil && forwarded != "" {
			req.Live.Reset(forwarded)
		}
		if attempt == cfg.MaxRetriesPerStep {
			break
		}
		observation = req.Observation + "\n\n" + rejectionNotice(lastDiags)
	}

	return StepResult{Next: req.State, Attempts: cfg.MaxRetriesPerStep + 1, Diagnostics: lastDiags},
		RetryExhaustedError{Attempts: cfg.MaxRetriesPerStep + 1, Diagnostics: lastDiags}
}

// call runs one model turn and returns the text it streamed live, so a
// rejected attempt can be rolled back.
func call(ctx context.Context, req StepRequest, prompt []llm.Message, schemas []llm.ToolSchema) (llm.Message, string, error) {
	if req.Live == nil {
		msg, err := req.Provider.Chat(ctx, prompt, schemas, req.Model)
		return msg, "", err
	}
	capture := &streamCapture{live: req.Live}
	if err := req.Provider.ChatStream(ctx, prompt, schemas, req.Model, capture); err != nil {
		return llm.Message{}, capture.content, err
	}
	return capture.message(), capture.content, nil
}

// rejectionNotice tells the model its patch was not applied and why. It is
// appended to the observation rather than accumulated as history, so the retry
// prompt stays the same size.
func rejectionNotice(diags []Diagnostic) string {
	var out strings.Builder
	out.WriteString("Your previous state_patch was REJECTED and NOT applied. ")
	out.WriteString("The execution state above is unchanged. Problems:\n")
	for _, diag := range diags {
		if diag.Severity != SeverityError {
			continue
		}
		out.WriteString("\n- ")
		out.WriteString(diag.String())
	}
	out.WriteString("\n\nEmit a corrected patch containing only the keys that change.")
	return out.String()
}

type streamCapture struct {
	content          string
	toolCalls        []llm.ToolCall
	thoughtSignature string
	live             StreamObserver
}

func (c *streamCapture) OnDelta(content string) {
	c.content += content
	if c.live != nil {
		c.live.OnDelta(content)
	}
}

func (c *streamCapture) OnToolCall(call llm.ToolCall) {
	c.toolCalls = append(c.toolCalls, call)
}

func (c *streamCapture) OnImage(llm.GeneratedImage) {}

func (c *streamCapture) OnVideo(llm.GeneratedVideo) {}

func (c *streamCapture) OnThoughtSummary(summary string) {
	if c.live != nil {
		c.live.OnThoughtSummary(summary)
	}
}

func (c *streamCapture) OnThoughtSignature(sig string) { c.thoughtSignature = sig }

func (c *streamCapture) message() llm.Message {
	return llm.Message{
		Role:             "assistant",
		Content:          c.content,
		ToolCalls:        append([]llm.ToolCall(nil), c.toolCalls...),
		ThoughtSignature: c.thoughtSignature,
	}
}
