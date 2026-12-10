package agentd

import (
	"context"
	"strings"

	"github.com/rs/zerolog/log"

	"manifold/internal/config"
	persist "manifold/internal/persistence"
)

// resolveSpecialistAPIKey fills APIKey from a named secret when APIKeySecret is set.
// Inline APIKey values remain for legacy configurations.
func (a *app) resolveSpecialistAPIKey(ctx context.Context, userID int64, sp persist.Specialist) persist.Specialist {
	name := strings.TrimSpace(sp.APIKeySecret)
	if name == "" || a.namedSecretsStore == nil {
		return sp
	}
	value, ok, err := a.namedSecretsStore.GetValue(ctx, userID, name)
	if err != nil || !ok {
		return sp
	}
	if strings.TrimSpace(value) == "" {
		return sp
	}
	sp.APIKey = value
	return sp
}

// resolveEmbeddingAPIKey loads the embedding credential from its named secret
// when one is selected. It runs before the embedder and RAG service are built,
// so every consumer sees the resolved key. A missing or empty secret leaves any
// inline APIKey in place rather than silently blanking the endpoint.
func resolveEmbeddingAPIKey(ctx context.Context, store persist.NamedSecretsStore, cfg *config.Config) {
	if cfg == nil || store == nil {
		return
	}
	name := strings.TrimSpace(cfg.Embedding.APIKeySecret)
	if name == "" {
		return
	}
	value, ok, err := store.GetValue(ctx, systemUserID, name)
	if err != nil || !ok || strings.TrimSpace(value) == "" {
		log.Warn().Str("secret", name).Bool("found", ok).Err(err).Msg("embedding_api_key_secret_unresolved")
		return
	}
	cfg.Embedding.APIKey = value
}

// resolveZeroMemAPIKey loads the Jev credential from a named server secret.
// Inline or environment-expanded keys remain valid when no secret is selected.
func resolveZeroMemAPIKey(ctx context.Context, store persist.NamedSecretsStore, cfg *config.Config) {
	if cfg == nil || store == nil {
		return
	}
	name := strings.TrimSpace(cfg.Memory.ZeroMem.APIKeySecret)
	if name == "" {
		return
	}
	value, ok, err := store.GetValue(ctx, systemUserID, name)
	if err != nil || !ok || strings.TrimSpace(value) == "" {
		log.Warn().Str("secret", name).Bool("found", ok).Err(err).Msg("zeromem_api_key_secret_unresolved")
		return
	}
	cfg.Memory.ZeroMem.APIKey = value
}

// resolveSummaryAPIKey loads the summary credential from its named secret into
// the sub-config backing the selected summary provider. It must run after the
// provider is applied and before the summary client is built. A missing or
// empty secret leaves the inherited key in place.
func resolveSummaryAPIKey(ctx context.Context, store persist.NamedSecretsStore, cfg *config.Config) {
	if cfg == nil || store == nil {
		return
	}
	name := strings.TrimSpace(cfg.Summary.APIKeySecret)
	if name == "" {
		return
	}
	value, ok, err := store.GetValue(ctx, systemUserID, name)
	if err != nil || !ok || strings.TrimSpace(value) == "" {
		log.Warn().Str("secret", name).Bool("found", ok).Err(err).Msg("summary_api_key_secret_unresolved")
		return
	}
	cfg.Summary.LLMClient.SetActiveAPIKey(value)
}

// resolveTTSAPIKey returns the value behind tts.apiKeySecret, or "" when none is
// selected or the selection no longer resolves. There is no inline alternative:
// the speech credential is always a reference to a stored secret. Resolution
// runs per request rather than at startup so rotating the secret in
// Settings > Secrets takes effect without restarting the server.
func (a *app) resolveTTSAPIKey(ctx context.Context, userID int64, secretName string) string {
	name := strings.TrimSpace(secretName)
	if name == "" || a.namedSecretsStore == nil {
		return ""
	}
	// The Settings picker lists the requesting user's secrets, so look there
	// first. tts is server-level config, so a deployment-wide secret owned by
	// the system user is the other place the selection can legitimately live.
	value, ok := a.namedSecretValue(ctx, userID, name)
	if !ok && userID != systemUserID {
		value, ok = a.namedSecretValue(ctx, systemUserID, name)
	}
	if !ok {
		log.Warn().Str("secret", name).Msg("tts_api_key_secret_unresolved")
		return ""
	}
	return value
}

// namedSecretValue reads one secret, reporting only usable (present, non-empty)
// values so callers can fall through to another owner or an inline default.
func (a *app) namedSecretValue(ctx context.Context, userID int64, name string) (string, bool) {
	value, ok, err := a.namedSecretsStore.GetValue(ctx, userID, name)
	if err != nil || !ok {
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}

func (a *app) resolveSpecialistsAPIKeys(ctx context.Context, userID int64, list []persist.Specialist) []persist.Specialist {
	if len(list) == 0 {
		return list
	}
	out := make([]persist.Specialist, len(list))
	for i, sp := range list {
		out[i] = a.resolveSpecialistAPIKey(ctx, userID, sp)
	}
	return out
}
