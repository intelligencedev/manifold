package databases

import (
	"strings"

	"manifold/internal/observability"
	"manifold/internal/persistence"
	"manifold/internal/secrets"
)

func shouldPreserveExistingAPIKey(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed == "" || trimmed == observability.RedactedValue
}

func isRedactedPlaceholder(value string) bool {
	return strings.TrimSpace(value) == observability.RedactedValue
}

func copyStringMapValues(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// Only edits to the same target may carry over a masked credential.
// Treat a path change as a different endpoint even on a shared host.
func sameCredentialTarget(a, b persistence.Agent) bool {
	return strings.EqualFold(strings.TrimSpace(a.Provider), strings.TrimSpace(b.Provider)) &&
		strings.TrimRight(strings.TrimSpace(a.BaseURL), "/") == strings.TrimRight(strings.TrimSpace(b.BaseURL), "/") &&
		strings.TrimSpace(a.APIKeySecret) == strings.TrimSpace(b.APIKeySecret)
}

// KeepAgentSecrets returns the incoming agent with its masked credentials
// filled in from the existing one, by the rules a save applies.
func KeepAgentSecrets(existing, incoming persistence.Agent) persistence.Agent {
	return preserveExistingAgentSecrets(existing, incoming)
}

func preserveExistingAgentSecrets(existing, incoming persistence.Agent) persistence.Agent {
	if !sameCredentialTarget(existing, incoming) {
		existing = persistence.Agent{}
	}
	if strings.TrimSpace(incoming.APIKeySecret) != "" {
		incoming.APIKey = ""
	} else if shouldPreserveExistingAPIKey(incoming.APIKey) {
		incoming.APIKey = existing.APIKey
	}

	if len(incoming.ExtraHeaders) > 0 {
		headers := copyStringMapValues(incoming.ExtraHeaders)
		for key, value := range headers {
			if !isRedactedPlaceholder(value) {
				continue
			}
			if prev, ok := existing.ExtraHeaders[key]; ok {
				headers[key] = prev
				continue
			}
			delete(headers, key)
		}
		incoming.ExtraHeaders = headers
	}

	if len(incoming.ExtraParams) > 0 {
		params := make(map[string]any, len(incoming.ExtraParams))
		for key, value := range incoming.ExtraParams {
			s, ok := value.(string)
			if ok && isRedactedPlaceholder(s) {
				if prev, ok := existing.ExtraParams[key]; ok {
					params[key] = prev
				}
				continue
			}
			params[key] = value
		}
		incoming.ExtraParams = params
	}
	return incoming
}

func discardUnavailableAgentSecrets(incoming persistence.Agent) persistence.Agent {
	for key, value := range incoming.ExtraHeaders {
		if isRedactedPlaceholder(value) {
			delete(incoming.ExtraHeaders, key)
		}
	}
	for key, value := range incoming.ExtraParams {
		if value, ok := value.(string); ok && isRedactedPlaceholder(value) {
			delete(incoming.ExtraParams, key)
		}
	}
	return incoming
}

func agentForDisplay(codec secrets.Codec, sp persistence.Agent) persistence.Agent {
	if codec != nil {
		if opened, err := decryptAgentFromStore(codec, sp); err == nil {
			sp = opened
		} else {
			sp.CredentialsUnavailable = true
		}
	}
	if sp.APIKey != "" {
		sp.APIKey = observability.RedactedValue
	} else if strings.TrimSpace(sp.APIKeySecret) != "" {
		// Signal that a credential is configured via named secret without exposing values.
		sp.APIKey = observability.RedactedValue
	}
	sp.ExtraHeaders = redactAgentHeadersForDisplay(sp.ExtraHeaders)
	sp.ExtraParams, _ = observability.RedactValue(sp.ExtraParams).(map[string]any)
	return sp
}

func redactAgentHeadersForDisplay(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return headers
	}
	redacted, ok := observability.RedactValue(headers).(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(redacted))
	for key, value := range redacted {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out
}
