package config

const (
	OpenAIAPIHost      = "api.openai.com"
	OpenAIAPIBaseURL   = "https://" + OpenAIAPIHost
	OpenAIAPIV1BaseURL = OpenAIAPIBaseURL + "/v1"
	// CodexBackendBaseURL is the ChatGPT subscription (Codex) inference endpoint.
	// Subscription OAuth tokens are rejected by api.openai.com.
	CodexBackendBaseURL = "https://chatgpt.com/backend-api/codex"
)
