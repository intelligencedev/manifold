package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"manifold/internal/config"
)

type decisionEndpoint struct {
	Protocol string `json:"protocol"`
	Label    string `json:"label"`
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	// APIKeySecret is the name of the stored secret, never its value.
	APIKeySecret string `json:"apiKeySecret,omitempty"`
}

func (a *app) decisionDefaultsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if _, err := a.requireUserID(r); err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, http.StatusOK, a.decisionPresets())
	}
}

// localDecisionEndpoint is the System One server a local d3 install exposes.
var localDecisionEndpoint = decisionEndpoint{
	Protocol: "systemone",
	Label:    "Local d3 / System One",
	Endpoint: "http://127.0.0.1:8899/v1/systemone",
	Model:    "vllm-sr/d3-mini",
}

func (a *app) decisionDefaults() config.DecisionsConfig {
	if d := a.decisionsOverride.Load(); d != nil {
		return *d
	}
	return a.cfg.Decisions
}

// The preferred endpoint comes first so existing clients can still select presets by protocol.
func (a *app) decisionPresets() []decisionEndpoint {
	presets := []decisionEndpoint{
		localDecisionEndpoint,
		{Protocol: "openai", Label: "OpenAI Decisions", Endpoint: "https://api.openai.com/v1/decisions", Model: "gpt-6-luna"},
	}
	d := a.decisionDefaults()
	if decisionProtocol(d.Endpoint) == "openai" {
		presets[0], presets[1] = presets[1], presets[0]
	}
	if value := strings.TrimSpace(d.Endpoint); value != "" {
		presets[0].Endpoint = value
		presets[0].APIKeySecret = strings.TrimSpace(d.APIKeySecret)
	}
	if value := strings.TrimSpace(d.Model); value != "" {
		presets[0].Model = value
	}
	return presets
}

// decisionAPIKey reads the named secret on each call so a rotated key applies
// without a restart. A selected secret that cannot be read is an error, so the
// request is never sent without its credential.
func (a *app) decisionAPIKey(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	key, ok := a.namedSecretValue(ctx, systemUserID, name)
	if !ok {
		return "", fmt.Errorf("decisions API key secret %q is unavailable", name)
	}
	return key, nil
}

func decisionProtocol(endpoint string) string {
	if strings.HasSuffix(strings.TrimSpace(endpoint), "/v1/decisions") {
		return "openai"
	}
	return "systemone"
}

func (a *app) decisionPreset(protocol, endpoint string) decisionEndpoint {
	if protocol == "" && endpoint != "" {
		protocol = decisionProtocol(endpoint)
	}
	presets := a.decisionPresets()
	if presets[1].Protocol == protocol {
		return presets[1]
	}
	return presets[0]
}

func validateDecisionDefaults(d config.DecisionsConfig) error {
	endpoint, model := strings.TrimSpace(d.Endpoint), strings.TrimSpace(d.Model)
	if endpoint == "" && model == "" {
		if strings.TrimSpace(d.APIKeySecret) != "" {
			return fmt.Errorf("set the decision endpoint and model that use this API key secret")
		}
		return nil
	}
	if endpoint == "" || model == "" {
		return fmt.Errorf("set both the decision endpoint and model")
	}
	_, err := decisionURL(endpoint, decisionProtocol(endpoint))
	return err
}

type decisionRunRequest struct {
	Protocol     string          `json:"protocol"`
	Endpoint     string          `json:"endpoint"`
	APIKeySecret string          `json:"apiKeySecret,omitempty"`
	Payload      json.RawMessage `json:"payload"`
}

// decisionURL permits explicitly selected decision endpoints, including local
// sidecars. Credentials, arbitrary paths and redirects are never forwarded.
func decisionURL(endpoint, protocol string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("enter a full endpoint URL without credentials, query, or fragment")
	}
	path := "/v1/systemone"
	if protocol == "openai" {
		path = "/v1/decisions"
	} else if protocol != "systemone" {
		return nil, fmt.Errorf("unsupported decision protocol")
	}
	if !strings.HasSuffix(u.Path, path) || u.RawPath != "" {
		return nil, fmt.Errorf("endpoint must end with %s", path)
	}
	ip := net.ParseIP(u.Hostname())
	local := strings.EqualFold(u.Hostname(), "localhost") || ip.IsLoopback() || ip.IsPrivate()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return nil, fmt.Errorf("use HTTPS, or use HTTP with localhost, a loopback IP, or a private LAN IP")
	}
	if ip != nil && (ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast()) {
		return nil, fmt.Errorf("unsupported endpoint address")
	}
	return u, nil
}

func (a *app) decisionRunHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		userID, err := a.requireUserID(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 24<<20)
		defer r.Body.Close()
		var input decisionRunRequest
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			http.Error(w, "invalid decision request (maximum 24 MiB)", http.StatusBadRequest)
			return
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			http.Error(w, "send one JSON request", http.StatusBadRequest)
			return
		}
		preset := a.decisionPreset(input.Protocol, input.Endpoint)
		if input.Protocol == "" {
			input.Protocol = preset.Protocol
		}
		if input.Endpoint == "" {
			input.Endpoint = preset.Endpoint
			// The saved credential belongs to the saved endpoint only. A caller
			// that names an endpoint also chooses whether to send a key.
			if input.APIKeySecret == "" {
				input.APIKeySecret = preset.APIKeySecret
			}
		}
		endpoint, err := decisionURL(input.Endpoint, input.Protocol)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var payload map[string]json.RawMessage
		if json.Unmarshal(input.Payload, &payload) != nil || payload == nil {
			http.Error(w, "payload must be a JSON object", http.StatusBadRequest)
			return
		}
		if _, supplied := payload["model"]; !supplied {
			payload["model"], _ = json.Marshal(preset.Model)
			input.Payload, _ = json.Marshal(payload)
		}
		var model string
		if json.Unmarshal(payload["model"], &model) != nil || strings.TrimSpace(model) == "" || len(payload["questions"]) == 0 {
			http.Error(w, "payload requires model and questions", http.StatusBadRequest)
			return
		}
		key := ""
		if name := strings.TrimSpace(input.APIKeySecret); name != "" {
			if a.namedSecretsStore == nil {
				http.Error(w, "named secrets unavailable", http.StatusServiceUnavailable)
				return
			}
			var ok bool
			key, ok = a.namedSecretValue(r.Context(), userID, name)
			if !ok {
				http.Error(w, "selected API key secret is unavailable", http.StatusBadRequest)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(input.Payload))
		if err != nil {
			http.Error(w, "could not construct decision request", http.StatusBadRequest)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		client := http.Client{Timeout: 120 * time.Second}
		if a.httpClient != nil {
			client.Transport = a.httpClient.Transport
		}
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		started := time.Now()
		response, err := client.Do(req)
		if err != nil {
			message := "could not reach decision endpoint; check its address and that the service is running"
			status := http.StatusBadGateway
			if ctx.Err() != nil {
				message = "decision request timed out or was cancelled"
				status = http.StatusGatewayTimeout
			}
			http.Error(w, message, status)
			return
		}
		defer response.Body.Close()
		data, err := io.ReadAll(io.LimitReader(response.Body, (8<<20)+1))
		if err != nil || len(data) > 8<<20 {
			http.Error(w, "decision response could not be read or exceeds 8 MiB", http.StatusBadGateway)
			return
		}
		// Preserve provider failures as inspectable results with their real status.
		// Never log prompts, responses or credentials.
		var body any
		if json.Unmarshal(data, &body) != nil {
			body = string(data)
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": response.StatusCode, "elapsedMs": float64(time.Since(started).Microseconds()) / 1000, "body": body})
	}
}
