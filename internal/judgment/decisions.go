package judgment

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	jev "github.com/stumble/jev-go"
)

// NewDecisions creates a judgment client for a validated Manifold Decisions endpoint.
// An empty apiKey sends no Authorization header.
func NewDecisions(endpoint, protocol, model, apiKey string, timeout time.Duration, retries int) (*Client, error) {
	if endpoint == "" || model == "" || (protocol != "openai" && protocol != "systemone") {
		return nil, fmt.Errorf("decisions endpoint, model and protocol are required")
	}
	if strings.ContainsAny(apiKey, "\r\n") {
		return nil, fmt.Errorf("decisions API key must not contain newlines")
	}
	transport := &openRouterClient{
		baseURL:    endpoint,
		model:      model,
		apiKey:     apiKey,
		timeout:    timeout,
		maxRetries: retries,
		protocol:   protocol,
		httpClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	return &Client{evaluator: transport, model: model}, nil
}

func encodeOpenAIDecision(request jev.Request) ([]byte, error) {
	input, err := json.Marshal(request.State)
	if err != nil {
		return nil, err
	}
	questions := make([]map[string]any, 0, len(request.Questions))
	for _, name := range slices.Sorted(maps.Keys(request.Questions)) {
		q := request.Questions[name]
		out := map[string]any{"name": name, "type": q.Type, "instructions": q.Instructions}
		switch q.Type {
		case jev.QuestionNoul:
			out["type"] = "predicate"
		case jev.QuestionChoice:
			options, ok := q.Criteria.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("unsupported choices for %s", name)
			}
			choices := make([]map[string]string, 0, len(options))
			for _, value := range slices.Sorted(maps.Keys(options)) {
				description, ok := options[value].(string)
				if !ok {
					return nil, fmt.Errorf("invalid choice description for %s", name)
				}
				choices = append(choices, map[string]string{"value": value, "description": description})
			}
			out["choices"] = choices
		case jev.QuestionScore:
			criteria, ok := q.Criteria.([]any)
			if !ok {
				return nil, fmt.Errorf("unsupported score levels for %s", name)
			}
			levels := make([]map[string]string, 0, len(criteria))
			for _, level := range criteria {
				label, ok := level.(string)
				if !ok {
					return nil, fmt.Errorf("invalid level for %s", name)
				}
				levels = append(levels, map[string]string{"label": label, "description": label})
			}
			out["levels"] = levels
		}
		questions = append(questions, out)
	}
	text, ok := request.State.(string)
	if !ok {
		text = string(input)
	}
	return json.Marshal(map[string]any{"model": request.Model, "input": text, "questions": questions})
}

func decodeOpenAIDecision(data []byte, result *jev.Response) error {
	// Some self-hosted servers take OpenAI's request here but answer in System
	// One's form, with the answers keyed by name.
	var form struct{ Answers json.RawMessage }
	if err := json.Unmarshal(data, &form); err != nil {
		return err
	}
	if bytes.HasPrefix(bytes.TrimSpace(form.Answers), []byte("{")) {
		return json.Unmarshal(data, result)
	}
	var wire struct {
		Model   string
		Usage   jev.Usage
		Answers []struct {
			Name, Type, Choice             string
			Probability, Score, Confidence *float64
		}
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	result.Model, result.Usage, result.Answers = wire.Model, wire.Usage, make(map[string]jev.Answer, len(wire.Answers))
	for _, a := range wire.Answers {
		answer := jev.Answer{Type: jev.QuestionType(a.Type)}
		switch {
		case a.Type == "predicate" && a.Probability != nil && *a.Probability >= 0 && *a.Probability <= 1:
			answer.Type = jev.QuestionNoul
			answer.Noul = *a.Probability
		case a.Type == "score" && a.Score != nil:
			answer.Score = *a.Score
		case a.Type == "choice" && a.Choice != "":
			answer.Choice = a.Choice
		default:
			return fmt.Errorf("invalid decision answer for %q", a.Name)
		}
		if a.Confidence != nil {
			answer.HasConfidence = true
			answer.Confidence = *a.Confidence
		}
		result.Answers[a.Name] = answer
	}
	return nil
}
