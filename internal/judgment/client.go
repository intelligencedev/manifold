// Package judgment contains the application-owned boundary around Jev.
//
// The rest of Manifold should depend on small semantic judgments rather than
// the SDK transport. This package owns client construction, provider choice,
// deadlines, and the SDK request lifecycle.
package judgment

import (
	"context"
	"fmt"
	"strings"
	"time"

	jev "github.com/stumble/jev-go"
)

// Config configures one reusable Jev client.
type Config struct {
	Provider   string
	APIKey     string
	BaseURL    string
	Model      string
	Timeout    time.Duration
	MaxRetries int
}

// QuestionType is the small application-owned vocabulary understood by Jev.
// Keeping this type here prevents downstream packages from depending on SDK
// transport or wire structs.
type QuestionType string

const (
	QuestionNoul   QuestionType = "noul"
	QuestionChoice QuestionType = "choice"
	QuestionScore  QuestionType = "score"
)

type Question struct {
	Type         QuestionType
	Instructions any
	Criteria     any
}

type Answer struct {
	Type          QuestionType
	Noul          float64
	Choice        string
	Score         float64
	Confidence    float64
	HasConfidence bool
}

type Usage struct {
	InputTokens  int
	OutputTokens int
}

type Response struct {
	Model     string
	RequestID string
	Answers   map[string]Answer
	Usage     Usage
}

func Noul(instructions any) Question {
	return Question{Type: QuestionNoul, Instructions: instructions}
}

func Choice[T any](instructions any, criteria map[string]T) Question {
	options := make(map[string]any, len(criteria))
	for label, description := range criteria {
		options[label] = description
	}
	return Question{Type: QuestionChoice, Instructions: instructions, Criteria: options}
}

func Score[T any](instructions any, criteria []T) Question {
	levels := make([]any, len(criteria))
	for i, description := range criteria {
		levels[i] = description
	}
	return Question{Type: QuestionScore, Instructions: instructions, Criteria: levels}
}

// Client is safe for concurrent use. Construct one per provider/credential
// configuration and share it across requests.
type Client struct {
	evaluator evaluator
	model     string
}

type evaluator interface {
	Evaluate(context.Context, jev.Request) (jev.Response, error)
}

type sdkEvaluator struct {
	client *jev.Client
}

func (e sdkEvaluator) Evaluate(ctx context.Context, request jev.Request) (jev.Response, error) {
	return e.client.SystemOne(ctx, request)
}

// New constructs a client without making a network request. An empty API key
// means Jev is not configured and returns a descriptive error.
func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("judgment: API key is not configured")
	}
	if cfg.MaxRetries < 0 {
		return nil, fmt.Errorf("judgment: max retries must be non-negative")
	}
	if strings.EqualFold(strings.TrimSpace(cfg.Provider), "openrouter") ||
		strings.EqualFold(strings.TrimSpace(cfg.Provider), "open-router") {
		openRouter, err := newOpenRouterClient(cfg)
		if err != nil {
			return nil, err
		}
		return &Client{evaluator: openRouter, model: openRouter.model}, nil
	}
	provider := jev.ProviderTypeSafe
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "", "typesafe", "direct":
	case "vercel", "gateway":
		provider = jev.ProviderVercel
	default:
		return nil, fmt.Errorf("judgment: unsupported provider %q", cfg.Provider)
	}
	retry := &jev.RetryPolicy{MaxRetries: cfg.MaxRetries}
	inner, err := jev.NewClient(jev.Config{
		Provider:     provider,
		APIKey:       cfg.APIKey,
		BaseURL:      cfg.BaseURL,
		DefaultModel: cfg.Model,
		Timeout:      cfg.Timeout,
		Retry:        retry,
	})
	if err != nil {
		return nil, fmt.Errorf("judgment: create Jev client: %w", err)
	}
	return &Client{evaluator: sdkEvaluator{client: inner}, model: cfg.Model}, nil
}

// Evaluate submits typed questions against the supplied state. Callers must
// provide a non-nil context with the total operation deadline.
func (c *Client) Evaluate(ctx context.Context, state any, questions map[string]Question) (Response, error) {
	return c.EvaluateMedia(ctx, state, Media{}, questions)
}

// EvaluateMedia is Evaluate with pictures or a recording next to the state.
// Check SupportsMedia for the endpoint first.
func (c *Client) EvaluateMedia(ctx context.Context, state any, media Media, questions map[string]Question) (Response, error) {
	if ctx == nil {
		return Response{}, fmt.Errorf("judgment: nil context")
	}
	if c == nil || c.evaluator == nil {
		return Response{}, fmt.Errorf("judgment: client is not configured")
	}
	sdkQuestions := make(map[string]jev.Question, len(questions))
	for name, question := range questions {
		sdkQuestions[name] = jev.Question{
			Type:         jev.QuestionType(question.Type),
			Instructions: question.Instructions,
			Criteria:     question.Criteria,
		}
	}
	request := jev.Request{State: state, Questions: sdkQuestions, Model: c.model}
	var response jev.Response
	var err error
	if media.empty() {
		response, err = c.evaluator.Evaluate(ctx, request)
	} else if e, ok := c.evaluator.(mediaEvaluator); ok {
		response, err = e.evaluateMedia(ctx, request, media)
	} else {
		err = fmt.Errorf("judgment: this provider takes no pictures")
	}
	if err != nil {
		return Response{}, err
	}
	answers := make(map[string]Answer, len(response.Answers))
	for name, answer := range response.Answers {
		answers[name] = Answer{
			Type:          QuestionType(answer.Type),
			Noul:          answer.Noul,
			Choice:        answer.Choice,
			Score:         answer.Score,
			Confidence:    answer.Confidence,
			HasConfidence: answer.HasConfidence,
		}
	}
	return Response{
		Model:     response.Model,
		RequestID: response.RequestID,
		Answers:   answers,
		Usage:     Usage{InputTokens: response.Usage.InputTokens, OutputTokens: response.Usage.OutputTokens},
	}, nil
}
