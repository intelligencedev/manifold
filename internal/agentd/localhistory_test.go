package agentd

import (
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/observability"
)

func TestLocalDiagnosticsRequiresDesktop(t *testing.T) {
	t.Parallel()
	r := observability.NewDesktopRecorder(t.TempDir())
	defer r.Shutdown(t.Context())
	s := &Server{app: &app{recorder: r}}
	require.Nil(t, s.LocalDiagnostics())
	s.app.singleUser = true
	s.app.accessToken = "internal"
	require.Same(t, r, s.LocalDiagnostics())
}
