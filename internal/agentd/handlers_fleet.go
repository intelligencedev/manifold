package agentd

import (
	"context"
	"net/http"
	"strings"

	fleetapi "manifold/internal/agentd/fleetapi"
)

func (a *app) runTimelineHandler() http.HandlerFunc {
	return fleetapi.TimelineHandler(fleetapi.Deps{
		RequireUserID: a.requireUserID,
		BuildTimeline: a.buildRunTimeline,
		WriteJSON:     writeJSON,
	})
}

func (a *app) buildRunTimeline(ctx context.Context, userID int64, runID string) (fleetapi.Timeline, bool) {
	status := ""
	if run, ok := a.runs.get(runID); ok {
		status = run.Status
	}
	if strings.HasPrefix(runID, "warpprun_") {
		events, warppStatus, ok := a.warppState().GetRunEvents(userID, runID)
		if !ok {
			return fleetapi.Timeline{}, false
		}
		resp := fleetapi.Timeline{RunID: runID, Status: warppStatus, Events: make([]any, 0, len(events))}
		for _, ev := range events {
			resp.Events = append(resp.Events, ev)
		}
		return resp, true
	}
	uidPtr := &userID
	sessions, _ := a.chatStore.ListSessions(ctx, uidPtr)
	resp := fleetapi.Timeline{RunID: runID, Status: status, Events: []any{}}
	for _, session := range sessions {
		activities, err := a.activityStore.ListSessionActivities(ctx, uidPtr, session.ID)
		if err != nil {
			continue
		}
		for _, activity := range activities {
			if activity.RunID == runID {
				resp.Events = append(resp.Events, activity)
			}
		}
	}
	for _, ev := range a.fleetBus.Recent(userID) {
		if ev.RunID == runID {
			resp.Events = append(resp.Events, ev)
		}
	}
	return resp, true
}
