package mcpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateHandlerRequiresUser(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/servers/validate", strings.NewReader(`{}`))
	recorder := httptest.NewRecorder()
	ValidateHandler(ServerHandlerDeps{})(recorder, req)
	require.Equal(t, http.StatusUnauthorized, recorder.Code)
}

func TestValidateHandlerRejectsMissingName(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/servers/validate", strings.NewReader(`{"command":"docker"}`))
	recorder := httptest.NewRecorder()
	ValidateHandler(testDeps(newFakeMCPStore()))(recorder, req)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestValidateHandlerRejectsMissingTarget(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/servers/validate", strings.NewReader(`{"name":"x"}`))
	recorder := httptest.NewRecorder()
	ValidateHandler(testDeps(newFakeMCPStore()))(recorder, req)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

// A failed probe is a successful request reporting ok=false, so the UI can show
// the underlying reason rather than a generic HTTP error.
func TestValidateHandlerReportsUnreachableCommand(t *testing.T) {
	body := `{"name":"broken","command":"manifold-nonexistent-binary"}`
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/servers/validate", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	ValidateHandler(testDeps(newFakeMCPStore()))(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)
	var result validateResult
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
	require.False(t, result.OK)
	require.NotEmpty(t, result.Error)
	require.NotContains(t, result.Error, "manifold-nonexistent-binary")
}

func TestValidateHandlerRejectsNonPost(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/mcp/servers/validate", nil)
	recorder := httptest.NewRecorder()
	ValidateHandler(testDeps(newFakeMCPStore()))(recorder, req)
	require.Equal(t, http.StatusMethodNotAllowed, recorder.Code)
}
