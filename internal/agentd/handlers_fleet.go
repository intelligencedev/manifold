package agentd

import (
	"context"
	"net/http"
	"strings"

	fleetapi "manifold/internal/agentd/fleetapi"
	"manifold/internal/fleet"
	persist "manifold/internal/persistence"
)

type fleetStateResponse struct {
	Runs                  []AgentRun                    `json:"runs"`
	Specialists           []persist.Specialist          `json:"specialists"`
	Teams                 []persist.SpecialistTeam      `json:"teams"`
	OpenInputRequests     []pendingInputRequestSnapshot `json:"open_input_requests"`
	ActiveDelegationEdges []fleet.ActiveEdge            `json:"active_delegation_edges"`
	RecentEvents          []fleet.Event                 `json:"recent_events,omitempty"`
}

func (a *app) fleetAPIDeps() fleetapi.Deps {
	return fleetapi.Deps{
		RequireUserID: a.requireUserID,
		Subscribe:     a.fleetBus.Subscribe,
		BuildState:    a.buildFleetState,
		BuildTimeline: a.buildRunTimeline,
		WriteJSON:     writeJSON,
	}
}

func (a *app) fleetStateHandler() http.HandlerFunc {
	return fleetapi.StateHandler(a.fleetAPIDeps())
}

func (a *app) fleetEventsHandler() http.HandlerFunc {
	return fleetapi.EventsHandler(a.fleetAPIDeps())
}

func (a *app) runTimelineHandler() http.HandlerFunc {
	return fleetapi.TimelineHandler(a.fleetAPIDeps())
}

func (a *app) buildFleetState(ctx context.Context, userID int64) any {
	uidPtr := &userID
	runs := a.runs.list()
	specialists, _ := a.listSpecialistsForUser(ctx, userID)
	teams, _ := a.listTeamsForUser(ctx, userID)
	recent := a.fleetBus.Recent(userID)
	return fleetStateResponse{
		Runs:                  runs,
		Specialists:           specialists,
		Teams:                 teams,
		OpenInputRequests:     a.activeInputRequestBroker().list(uidPtr),
		ActiveDelegationEdges: fleet.ActiveEdges(recent),
		RecentEvents:          recent,
	}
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
