package agentd

import (
	"manifold/internal/config"
	llmpkg "manifold/internal/llm"
	llmproviders "manifold/internal/llm/providers"
)

// buildProvider is the only app-local provider construction path. It ensures
// account-based primary and specialist providers share the OAuth manager.
func (a *app) buildProvider(cfg config.LLMClientConfig) (llmpkg.Provider, error) {
	return llmproviders.BuildWithAuth(cfg, a.httpClient, a.providerAuth)
}
