package agentd

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"manifold/internal/agentd/runindex"
	"manifold/internal/durable"
)

func TestRunIndexListsTheOwnersRunsBesideTheTimelineRoute(t *testing.T) {
	t.Parallel()
	f := newDurableRouteFixture(t)
	_, _, err := f.store.SpawnTask(t.Context(), durable.SpawnRequest{Queue: "warpp", Name: "warpp.run", Params: map[string]any{"workflow_id": "gone"}, Headers: map[string]any{runindex.TitleHeader: "Intro builder"}})
	require.NoError(t, err)

	response := routeCall(f.router, http.MethodGet, runindex.Prefix, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	states := map[string]runindex.State{}
	for _, run := range decodeBody[runindex.Page](t, response.Body.String()).Runs {
		states[run.Title+" "+string(run.Origin)] = run.State
		assert.NotEqual(t, f.foreign, run.ID)
	}
	assert.Equal(t, runindex.StateQueued, states["Intro builder flow"])
	assert.Contains(t, states, "Background work agent")

	response = routeCall(f.router, http.MethodGet, runindex.Prefix+"/"+f.failed, "")
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, runindex.StateFailed, decodeBody[runindex.Entry](t, response.Body.String()).State)
	assert.Equal(t, http.StatusNotFound, routeCall(f.router, http.MethodGet, runindex.Prefix+"/"+f.foreign, "").Code)
}
