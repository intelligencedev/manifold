package agentd

import (
	"context"
	"net/http"

	"manifold/internal/agentd/runindex"
	"manifold/internal/pulse"
)

// runIndexHandler lists every run of the app, whatever started it.
func (a *app) runIndexHandler() http.HandlerFunc {
	return runindex.Handler(a.runIndexDeps())
}

// fileChangesHandler lists what agents did to the files of a project.
func (a *app) fileChangesHandler() http.HandlerFunc {
	return runindex.ChangesHandler(a.runIndexDeps())
}

func (a *app) runIndexDeps() runindex.Deps {
	return runindex.Deps{
		Index:      runindex.Index{Store: a.durableStore, Names: a.runNames, Experiments: a.experimentRuns},
		Authorize:  a.authorizeOwner,
		WriteJSON:  writeJSON,
		WriteError: writeDurableError,
	}
}

// runNames maps schedule and flow IDs to their current names. A name that
// cannot be read leaves the run listed without it.
func (a *app) runNames(ctx context.Context) map[string]string {
	names := map[string]string{}
	if a.pulseRuntime != nil && a.pulseRuntime.store != nil {
		scopes, _ := a.pulseRuntime.store.ListRooms(ctx, "")
		for _, scope := range scopes {
			if scope.RoomID != pulse.LocalRoomID {
				continue
			}
			tasks, _ := a.pulseRuntime.store.ListTasks(ctx, scope.RoomID, scope.RouteTarget)
			for _, task := range tasks {
				names[task.ID] = task.Title
			}
		}
	}
	flows, _ := a.warppService().ListWorkflowSummaries(ctx, systemUserID)
	for _, flow := range flows {
		names[flow.ID] = flow.Name
	}
	return names
}

func (a *app) experimentRuns(ctx context.Context) ([]runindex.Experiment, error) {
	if a.playgroundService == nil {
		return nil, nil
	}
	specs, err := a.playgroundService.ListExperiments(ctx)
	if err != nil {
		return nil, err
	}
	var out []runindex.Experiment
	for _, spec := range specs {
		runs, err := a.playgroundService.ListRuns(ctx, spec.ID)
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			started := run.StartedAt
			if started.IsZero() {
				started = run.CreatedAt
			}
			out = append(out, runindex.Experiment{ID: run.ID, ExperimentID: spec.ID, Name: spec.Name, ProjectID: spec.ProjectID, Status: string(run.Status), Error: run.Error, StartedAt: started, EndedAt: run.EndedAt})
		}
	}
	return out, nil
}
