package skillstate

import (
	"encoding/json"
	"fmt"
	"strings"

	"manifold/internal/llm"
)

// DecodeStep extracts a step from a model response. The structured tool call is
// the expected path; the fenced-JSON fallback covers providers whose function
// calling is unreliable, matching the paper's own prompt format.
func DecodeStep(msg llm.Message) (Step, error) {
	for _, call := range msg.ToolCalls {
		if strings.TrimSpace(call.Name) != StepToolName {
			continue
		}
		step, err := decodeStepJSON(call.Args)
		if err != nil {
			return Step{}, fmt.Errorf("decoding %s arguments: %w", StepToolName, err)
		}
		return step, nil
	}
	if len(msg.ToolCalls) > 0 {
		names := make([]string, 0, len(msg.ToolCalls))
		for _, call := range msg.ToolCalls {
			names = append(names, call.Name)
		}
		return Step{}, fmt.Errorf("%w: expected a %s call, got %s", ErrNoStep, StepToolName, strings.Join(names, ", "))
	}
	if raw, ok := fencedJSON(msg.Content); ok {
		step, err := decodeStepJSON(raw)
		if err != nil {
			return Step{}, fmt.Errorf("decoding fenced JSON step: %w", err)
		}
		return step, nil
	}
	return Step{}, ErrNoStep
}

func decodeStepJSON(raw []byte) (Step, error) {
	if len(raw) == 0 {
		return Step{}, fmt.Errorf("empty step payload")
	}
	var step Step
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&step); err != nil {
		return Step{}, err
	}
	patch, err := normalizePatch(step.Patch)
	if err != nil {
		return Step{}, err
	}
	step.Patch = patch
	if step.Action != nil && strings.TrimSpace(step.Action.Tool) == "" {
		step.Action = nil
	}
	return step, nil
}

// normalizePatch converts json.Number values back to float64 so patch values
// compare and marshal consistently with state loaded from other sources.
func normalizePatch(patch Patch) (Patch, error) {
	if patch == nil {
		return nil, nil
	}
	out := make(Patch, len(patch))
	for key, value := range patch {
		normalized, err := normalizeValue(value)
		if err != nil {
			return nil, fmt.Errorf("state_patch.%s: %w", key, err)
		}
		out[key] = normalized
	}
	return out, nil
}

func normalizeValue(value any) (any, error) {
	switch typed := value.(type) {
	case json.Number:
		number, err := typed.Float64()
		if err != nil {
			return nil, fmt.Errorf("invalid number %q", typed.String())
		}
		return number, nil
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			normalized, err := normalizeValue(item)
			if err != nil {
				return nil, err
			}
			out[key] = normalized
		}
		return out, nil
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			normalized, err := normalizeValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = normalized
		}
		return out, nil
	default:
		return value, nil
	}
}

// fencedJSON pulls the last fenced JSON object out of a text response. The last
// block wins because the model writes its reasoning first.
func fencedJSON(content string) ([]byte, bool) {
	var (
		found []byte
		rest  = content
	)
	for {
		start := strings.Index(rest, "```")
		if start < 0 {
			break
		}
		body := rest[start+3:]
		if newline := strings.IndexByte(body, '\n'); newline >= 0 {
			language := strings.TrimSpace(body[:newline])
			if language == "" || strings.EqualFold(language, "json") {
				if end := strings.Index(body[newline+1:], "```"); end >= 0 {
					candidate := strings.TrimSpace(body[newline+1 : newline+1+end])
					if json.Valid([]byte(candidate)) {
						found = []byte(candidate)
					}
					rest = body[newline+1+end+3:]
					continue
				}
			}
		}
		rest = body
	}
	if found != nil {
		return found, true
	}
	// Fall back to a bare object when the model skipped the fence entirely.
	if start := strings.IndexByte(content, '{'); start >= 0 {
		candidate := strings.TrimSpace(content[start:])
		if json.Valid([]byte(candidate)) {
			return []byte(candidate), true
		}
	}
	return nil, false
}
