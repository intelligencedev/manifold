package agentd

import "manifold/internal/observability"

// LocalDiagnostics gives the host the same recorder as the private router.
func (s *Server) LocalDiagnostics() *observability.LogRecorder {
	if s.app == nil || !s.app.singleUser || s.app.accessToken == "" {
		return nil
	}
	r, _ := s.app.recorder.(*observability.LogRecorder)
	return r
}
