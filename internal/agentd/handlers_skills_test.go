package agentd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/workspaces"
)

// skillsTestApp builds an app whose workspace manager resolves projects under a
// temporary workdir, and writes the given skills into one project. It isolates
// HOME so skills in the developer's own home directory cannot join the listing,
// which is why its callers cannot be parallel.
func skillsTestApp(t *testing.T, files map[string]string) *app {
	t.Helper()
	t.Setenv("HOME", t.TempDir())

	workdir := t.TempDir()
	projectDir := filepath.Join(workdir, "users", "0", "projects", "demo")
	for name, body := range files {
		path := filepath.Join(projectDir, "skills", name, "SKILL.md")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}
	require.NoError(t, os.MkdirAll(projectDir, 0o755))

	cfg := &config.Config{Workdir: workdir}
	return &app{cfg: cfg, workspaceManager: workspaces.NewManager(cfg, workspaces.Callbacks{})}
}

func getSkills(t *testing.T, a *app, query string) []skillSummary {
	t.Helper()
	recorder := httptest.NewRecorder()
	a.skillsHandler()(recorder, httptest.NewRequest(http.MethodGet, "/api/skills"+query, nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	var body struct {
		Skills []skillSummary `json:"skills"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	return body.Skills
}

const stateSkillFile = `---
name: warehouse
description: Track shelf occupancy over a long horizon.
metadata:
  short-description: Long-horizon shelf tracking.
execution:
  mode: state
  state_schema:
    inventory:
      type: object
      required: true
    processed: integer
---
# warehouse
`

const plainSkillFile = `---
name: deploy-runbook
description: Deploy the application safely.
---
# deploy-runbook
`

func TestSkillsHandlerReportsExecutionMode(t *testing.T) {
	a := skillsTestApp(t, map[string]string{
		"warehouse":      stateSkillFile,
		"deploy-runbook": plainSkillFile,
	})

	byID := map[string]skillSummary{}
	for _, row := range getSkills(t, a, "?project_id=demo") {
		byID[row.SkillID] = row
	}
	require.Len(t, byID, 2)

	state := byID["project:warehouse"]
	require.Equal(t, "state", state.ExecutionMode)
	require.Equal(t, []string{"inventory", "processed"}, state.StateFields)
	require.Equal(t, "Long-horizon shelf tracking.", state.Description,
		"the short description is preferred when present")

	plain := byID["project:deploy-runbook"]
	require.Empty(t, plain.ExecutionMode, "an ordinary skill declares no execution mode")
	require.Empty(t, plain.StateFields)
	require.Equal(t, "Deploy the application safely.", plain.Description)
}

func TestSkillsHandlerWithoutProjectReturnsEmptyList(t *testing.T) {
	a := skillsTestApp(t, map[string]string{"warehouse": stateSkillFile})
	require.Empty(t, getSkills(t, a, ""), "skills resolve from a project, so none without one")
}

func TestSkillsHandlerRejectsUnknownProject(t *testing.T) {
	a := skillsTestApp(t, map[string]string{"warehouse": stateSkillFile})

	recorder := httptest.NewRecorder()
	a.skillsHandler()(recorder, httptest.NewRequest(http.MethodGet, "/api/skills?project_id=missing", nil))
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestSkillsHandlerRejectsNonGet(t *testing.T) {
	a := skillsTestApp(t, nil)

	recorder := httptest.NewRecorder()
	a.skillsHandler()(recorder, httptest.NewRequest(http.MethodPost, "/api/skills", nil))
	require.Equal(t, http.StatusMethodNotAllowed, recorder.Code)
}
