package agentd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"manifold/internal/config"

	"github.com/stretchr/testify/require"
)

func TestDesktopOwnerIgnoresAccountOverrides(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                  string
		desktop               bool
		queryOwner, bodyOwner int64
	}{
		{"desktop", true, 0, 0}, {"without desktop flag", false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &app{cfg: &config.Config{}, singleUser: tc.desktop}
			r := httptest.NewRequest(http.MethodPost, "/?user_id=41", strings.NewReader(`{"sessionId":"local","userId":72}`))
			id, err := a.debugBeliefTenantID(r)
			require.NoError(t, err)
			require.Equal(t, tc.queryOwner, id)
			id, err = a.memoryObservabilityUserID(r)
			require.NoError(t, err)
			require.Equal(t, tc.queryOwner, id)
			w := httptest.NewRecorder()
			a.handleMemoryObservabilityRebuildEmbeddings(w, r)
			require.Equal(t, http.StatusNotFound, w.Code)
			require.Len(t, a.userEvolving, 1)
			require.Contains(t, a.userEvolving, tc.bodyOwner)
		})
	}
}
