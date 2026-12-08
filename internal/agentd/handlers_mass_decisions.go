package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"manifold/internal/mass"
)

func (a *app) massDecisionDefaults(c mass.DecisionConfig) mass.DecisionConfig {
	preset := a.decisionPreset(c.Protocol, c.Endpoint)
	if c == (mass.DecisionConfig{}) {
		defaults := mass.DefaultDecisionConfig()
		defaults.Protocol = preset.Protocol
		defaults.Endpoint = preset.Endpoint
		defaults.Model = preset.Model
		return defaults
	}
	if c.Protocol == "" {
		c.Protocol = preset.Protocol
	}
	if c.Endpoint == "" {
		c.Endpoint = preset.Endpoint
	}
	if c.Model == "" {
		c.Model = preset.Model
	}
	return c
}

func (a *app) massPipelineDefaults() mass.PipelineConfig {
	cfg := mass.DefaultPipelineConfig()
	cfg.Decision = a.massDecisionDefaults(mass.DecisionConfig{})
	return cfg
}

func validateMassDecision(c mass.DecisionConfig) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.Mode != "shadow" {
		return nil
	}
	_, err := decisionURL(c.Endpoint, c.Protocol)
	return err
}

func (a *app) massDecisionCall(userID int64) mass.DecisionCall {
	return func(ctx context.Context, c mass.DecisionConfig, payload json.RawMessage) (json.RawMessage, error) {
		endpoint, err := decisionURL(c.Endpoint, c.Protocol)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("could not construct decision request")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if c.APIKeySecret != "" {
			if a.namedSecretsStore == nil {
				return nil, fmt.Errorf("named secrets unavailable")
			}
			key, ok := a.namedSecretValue(ctx, userID, c.APIKeySecret)
			if !ok {
				return nil, fmt.Errorf("selected API key secret is unavailable")
			}
			req.Header.Set("Authorization", "Bearer "+key)
		}
		client := http.Client{Timeout: time.Duration(c.TimeoutSeconds) * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		if a.httpClient != nil {
			client.Transport = a.httpClient.Transport
		}
		response, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("decision endpoint unreachable, timed out or cancelled")
		}
		defer response.Body.Close()
		// Never persist upstream errors, which can echo credentials or request headers.
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, fmt.Errorf("decision endpoint returned HTTP %d", response.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		if err != nil || len(data) > 1<<20 {
			return nil, fmt.Errorf("decision response unreadable or exceeds 1 MiB")
		}
		if !json.Valid(data) {
			return nil, fmt.Errorf("decision endpoint returned invalid JSON")
		}
		return data, nil
	}
}

func (a *app) serveMassDecisionConfig(w http.ResponseWriter, r *http.Request, userID int64, id string) {
	var cfg mass.DecisionConfig
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		http.Error(w, "invalid decision configuration", 400)
		return
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		http.Error(w, "send one JSON configuration", 400)
		return
	}
	cfg = a.massDecisionDefaults(cfg)
	if err := validateMassDecision(cfg); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	p, err := a.massPipelineFor(r.Context(), userID, id)
	if err != nil {
		http.Error(w, "study not found", 404)
		return
	}
	a.massRuntime.mu.Lock()
	defer a.massRuntime.mu.Unlock()
	if a.massRuntime.running[massKey(userID, id)] != "" {
		http.Error(w, "wait for the running phase to finish", 409)
		return
	}
	old := p.Study.Decision
	p.Study.Decision = cfg
	if err := p.Deps.Store.SaveStudy(r.Context(), *p.Study); err != nil {
		p.Study.Decision = old
		http.Error(w, "could not save decision configuration", 500)
		return
	}
	p.Config.Decision = cfg
	writeWarppJSON(w, 200, cfg)
}
