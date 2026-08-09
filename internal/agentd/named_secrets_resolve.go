package agentd

import (
	"context"
	"strings"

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
