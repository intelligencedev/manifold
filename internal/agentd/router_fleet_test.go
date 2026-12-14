package agentd

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"manifold/internal/config"
	"manifold/internal/fleet"
	"manifold/internal/persistence/databases"
)

func TestFleetRoutesMethodBeforeAccount(t *testing.T) {
	t.Parallel()
	router := desktopRouter(t, &app{cfg: &config.Config{Auth: config.AuthConfig{Enabled: true}}, singleUser: true})
	for _, path := range []string{"/api/fleet/state", "/api/fleet/events", "/api/runs/demo/timeline"} {
		for _, method := range []string{http.MethodHead, http.MethodPost} {
			got := routeCall(router, method, path, "")
			assertRoute(t, got, routeWant{405, plainText, "method not allowed\n"})
			assert.Empty(t, got.Header().Get("Allow"))
		}
		got := routeCall(router, http.MethodGet, path, "")
		assertRoute(t, got, routeWant{401, plainText, "unauthorized\n"})
		assert.Empty(t, got.Header().Get("WWW-Authenticate"))
	}
}

func TestFleetRoutesSnapshotAndTimeline(t *testing.T) {
	t.Parallel()
	a := &app{
		cfg:           &config.Config{},
		singleUser:    true,
		runs:          newRunStore(),
		fleetBus:      fleet.NewBus(4),
		inputRequests: newInputRequestBroker(),
		specStore:     databases.NewSpecialistsStore(nil),
		teamStore:     databases.NewSpecialistTeamsStore(nil),
		chatStore:     databases.NewSQLiteChatStore(openAgentdTestSQLite(t)),
	}
	a.fleetBus.Publish(fleet.Event{Kind: fleet.EventRunStarted, UserID: systemUserID, RunID: "demo", Message: "visible"})
	a.fleetBus.Publish(fleet.Event{Kind: fleet.EventRunStarted, UserID: 7, RunID: "demo", Message: "foreign"})
	router := desktopRouter(t, a)
	for _, path := range []string{"/api/fleet/state", "/api/runs/demo", "/api/runs/demo/", "/api/runs/demo/timeline"} {
		got := routeCall(router, http.MethodGet, path, "")
		assertRoute(t, got, routeWant{status: 200, contentType: jsonType})
		assert.Contains(t, got.Body.String(), "visible", path)
		assert.NotContains(t, got.Body.String(), "foreign", path)
	}
	for _, path := range []string{"/api/runs/", "/api/runs/demo/extra", "/api/runs/demo/timeline/", "/api/runs/warpprun_missing/timeline"} {
		assertRoute(t, routeCall(router, http.MethodGet, path, ""), routeWant{404, plainText, notFoundPage})
	}
	missing := routeCall(router, http.MethodGet, "/api/runs/unknown/timeline", "")
	assert.JSONEq(t, `{"run_id":"unknown","events":[],"status":""}`, missing.Body.String())
	assert.Equal(t, "no-store", missing.Header().Get("Cache-Control"))

	// An already-cancelled request still receives its snapshot, then unsubscribes.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stream := routeCall(router, http.MethodGet, "/api/fleet/events", "", func(r *http.Request) { *r = *r.WithContext(ctx) })
	assertRoute(t, stream, routeWant{status: 200, contentType: "text/event-stream"})
	assert.Equal(t, "no-cache", stream.Header().Get("Cache-Control"))
	assert.Contains(t, stream.Body.String(), "visible")
	assert.NotContains(t, stream.Body.String(), "foreign")
	assert.True(t, stream.Flushed)
}
