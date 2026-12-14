package agentd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/constitution"
)

func TestConstitutionMissingVersion(t *testing.T) {
	t.Parallel()
	a := &app{cfg: &config.Config{}, constitutionSvc: constitution.NewService(constitution.NewStore(nil))}
	w := httptest.NewRecorder()
	a.constitutionVersionActionHandler()(w, httptest.NewRequest(http.MethodPost, "/api/constitution/versions/missing/activate", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
}
