// Package runindex lists everything Manifold has run, whatever started it:
// chats, schedules, flows and experiments. Every entry has a title a person
// would recognise, who started it and the shape of its work.
package runindex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"manifold/internal/durable"
)

type Origin string

const (
	OriginChat       Origin = "chat"
	OriginSchedule   Origin = "schedule"
	OriginFlow       Origin = "flow"
	OriginExperiment Origin = "experiment"
	// OriginAgent is work another run started.
	OriginAgent Origin = "agent"
)

type State string

const (
	StateQueued  State = "queued"
	StateRunning State = "running"
	StateWaiting State = "waiting"
	StateDone    State = "done"
	StateFailed  State = "failed"
	StateStopped State = "stopped"
)

const (
	// TitleHeader keeps the name a run had when it started, so that renaming
	// or deleting a schedule or flow does not rename its history.
	TitleHeader = "manifold.title"

	DefaultLimit = 50
	MaxLimit     = 1000

	maxTitle  = 120
	maxDetail = 240
)

// Entry is one run.
type Entry struct {
	ID           string     `json:"id"`
	Origin       Origin     `json:"origin"`
	Title        string     `json:"title"`
	State        State      `json:"state"`
	Detail       string     `json:"detail,omitempty"`
	StartedAt    time.Time  `json:"startedAt"`
	EndedAt      *time.Time `json:"endedAt,omitempty"`
	SessionID    string     `json:"sessionId,omitempty"`
	ScheduleID   string     `json:"scheduleId,omitempty"`
	FlowID       string     `json:"flowId,omitempty"`
	ExperimentID string     `json:"experimentId,omitempty"`
	ProjectID    string     `json:"projectId,omitempty"`
	// Request is the question the run cannot go on without.
	Request *Request `json:"request,omitempty"`
	Trace   Trace    `json:"trace"`
}

// Request is a question that waits for the person.
type Request struct {
	ID       string `json:"id"`
	Agent    string `json:"agent,omitempty"`
	Question string `json:"question"`
	Reason   string `json:"reason,omitempty"`
}

// Page is one answer of the index, newest first.
type Page struct {
	Runs    []Entry `json:"runs"`
	HasMore bool    `json:"hasMore"`
}

// Experiment is an experiment run as the index needs it.
type Experiment struct {
	ID, ExperimentID, Name, ProjectID, Status, Error string
	Rows                                             int
	StartedAt, EndedAt                               time.Time
}

// Filter narrows the list. The zero value lists everything.
type Filter struct {
	State      State
	Origin     Origin
	SessionID  string
	ScheduleID string
	Limit      int
}

// Index reads runs from the stores that own them. It keeps no copy.
type Index struct {
	Store durable.Store
	// Names supplies the current names of schedules and flows, for runs
	// recorded before titles were kept.
	Names       func(context.Context) map[string]string
	Experiments func(context.Context) ([]Experiment, error)
	Now         func() time.Time
}

// List returns the newest runs that match the filter.
func (x Index) List(ctx context.Context, userID int64, filter Filter) (Page, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	runs, more, err := x.tasks(ctx, userID, filter, limit)
	if err != nil {
		return Page{}, err
	}
	experiments, err := x.experiments(ctx)
	if err != nil {
		return Page{}, err
	}
	for _, run := range experiments {
		if filter.matches(run) {
			runs = append(runs, run)
		}
	}
	slices.SortStableFunc(runs, func(a, b Entry) int { return b.StartedAt.Compare(a.StartedAt) })
	if len(runs) > limit {
		runs, more = runs[:limit], true
	}
	return Page{Runs: runs, HasMore: more}, nil
}

// Get returns one run with every step of its work.
func (x Index) Get(ctx context.Context, userID int64, id string) (Entry, bool, error) {
	if x.Store != nil {
		task, found, err := x.Store.GetTask(ctx, userID, id)
		if err != nil && !errors.Is(err, durable.ErrTaskNotFound) {
			return Entry{}, false, err
		}
		if found {
			entry, err := x.describe(ctx, userID, task, x.names(ctx))
			return entry, err == nil, err
		}
	}
	experiments, err := x.experiments(ctx)
	if err != nil {
		return Entry{}, false, err
	}
	for _, run := range experiments {
		if run.ID == id {
			return run, true, nil
		}
	}
	return Entry{}, false, nil
}

func (x Index) tasks(ctx context.Context, userID int64, filter Filter, limit int) ([]Entry, bool, error) {
	runs := []Entry{}
	if x.Store == nil {
		return runs, false, nil
	}
	names := x.names(ctx)
	status := taskStatus(filter.State)
	for offset := 0; ; {
		page, err := x.Store.ListTasksPage(ctx, userID, durable.TaskListFilter{Status: status, Limit: durable.MaxTaskListLimit, Offset: offset})
		if err != nil {
			return nil, false, err
		}
		for _, task := range page.Tasks {
			// A run's helpers are part of its shape, not runs of their own.
			if task.ParentTaskID != "" || !filter.matches(outline(task, names)) {
				continue
			}
			if len(runs) == limit {
				return runs, true, nil
			}
			entry, err := x.describe(ctx, userID, task, names)
			if err != nil {
				return nil, false, err
			}
			entry.Trace = entry.Trace.Outline()
			runs = append(runs, entry)
		}
		offset += len(page.Tasks)
		if !page.HasMore || len(page.Tasks) == 0 {
			return runs, false, nil
		}
	}
}

func (f Filter) matches(run Entry) bool {
	return (f.State == "" || f.State == run.State) && (f.Origin == "" || f.Origin == run.Origin) &&
		(f.SessionID == "" || f.SessionID == run.SessionID) && (f.ScheduleID == "" || f.ScheduleID == run.ScheduleID)
}

// outline fills in everything that the task record alone can answer.
func outline(task durable.Task, names map[string]string) Entry {
	entry := Entry{ID: task.ID, Origin: OriginAgent, State: runState(task.Status), StartedAt: task.CreatedAt, EndedAt: task.CompletedAt, ProjectID: text(task.Params, "project_id")}
	switch task.Name {
	case "chat.run":
		request, _ := task.Params["request"].(map[string]any)
		entry.Origin = OriginChat
		entry.Title = firstLine(text(request, "prompt"), maxTitle)
		entry.SessionID, entry.ProjectID = text(request, "session_id"), text(request, "project_id")
	case "pulse.run":
		entry.Origin, entry.ScheduleID = OriginSchedule, text(task.Params, "task_id")
		entry.Title = names[entry.ScheduleID]
	case "warpp.run":
		entry.Origin, entry.FlowID = OriginFlow, text(task.Params, "workflow_id")
		entry.Title = first(names[entry.FlowID], entry.FlowID)
	}
	entry.Title = first(text(task.Headers, TitleHeader), entry.Title, untitled(entry.Origin))
	return entry
}

func untitled(origin Origin) string {
	switch origin {
	case OriginChat:
		return "A chat without words"
	case OriginSchedule:
		return "A schedule that was deleted"
	case OriginFlow:
		return "A flow that was deleted"
	}
	return "Background work"
}

func (x Index) describe(ctx context.Context, userID int64, task durable.Task, names map[string]string) (Entry, error) {
	entry := outline(task, names)
	end := x.now()
	if task.CompletedAt != nil {
		end = *task.CompletedAt
	}
	key := fmt.Sprintf("manifold.run-trace.v1.%d", task.Attempt)
	finished := entry.EndedAt != nil
	if finished {
		// The shape of a finished run never changes, so it is read once.
		if raw, ok, err := x.Store.GetCheckpoint(ctx, task.ID, key); err == nil && ok && json.Unmarshal(raw, &entry.Trace) == nil {
			entry.Detail = endedDetail(task)
			return entry, nil
		}
	}
	events, err := x.Store.ListTaskEventsNamed(ctx, userID, task.ID, traceEvents)
	if err != nil {
		return Entry{}, err
	}
	entry.Trace = BuildTrace(events, lead(task), task.CreatedAt, end)
	switch {
	case finished:
		entry.Detail = endedDetail(task)
		if raw, err := json.Marshal(entry.Trace); err == nil {
			// Losing the copy only means reading the events again.
			_, _ = x.Store.SaveCheckpoint(ctx, task.ID, key, raw)
		}
	case entry.State == StateWaiting:
		entry.Request = openRequest(events)
		if entry.Request != nil {
			entry.Detail = firstLine(entry.Request.Question, maxDetail)
		}
	default:
		entry.Detail = workingDetail(entry.Trace)
	}
	return entry, nil
}

func lead(task durable.Task) string {
	target, _ := task.Params["target"].(map[string]any)
	return first(text(target, "agent"), text(target, "team"), text(task.Params, "route_target"))
}

func openRequest(events []durable.Event) *Request {
	for _, event := range slices.Backward(events) {
		payload, _ := event.Payload["event"].(map[string]any)
		switch event.Name {
		case "chat.input_request_cancelled":
			return nil
		case "chat.input_request":
			return &Request{ID: text(payload, "request_id"), Agent: text(payload, "agent"), Question: text(payload, "question"), Reason: text(payload, "reason")}
		}
	}
	return nil
}

// workingDetail names the newest step of a run that is still going.
func workingDetail(trace Trace) string {
	detail, at := "", -1.0
	for _, span := range trace.Spans {
		for _, step := range span.Steps {
			if step.At > at {
				detail, at = trace.Lanes[span.Lane]+": "+first(step.Title, step.Tool), step.At
			}
		}
	}
	return clip(detail, maxDetail)
}

func endedDetail(task durable.Task) string {
	switch task.Status {
	case durable.TaskStatusFailed:
		return firstLine(first(task.Error, "It stopped without saying why"), maxDetail)
	case durable.TaskStatusCancelled:
		return ""
	}
	var result map[string]any
	if json.Unmarshal(task.Result, &result) != nil {
		return ""
	}
	return firstLine(first(text(result, "result"), text(result, "summary"), text(result, "output"), text(result, "text")), maxDetail)
}

func (x Index) experiments(ctx context.Context) ([]Entry, error) {
	if x.Experiments == nil {
		return nil, nil
	}
	runs, err := x.Experiments(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(runs))
	for _, run := range runs {
		entry := Entry{ID: run.ID, Origin: OriginExperiment, Title: first(run.Name, "An experiment without a name"), ExperimentID: run.ExperimentID, ProjectID: run.ProjectID, StartedAt: run.StartedAt}
		end := x.now()
		switch run.Status {
		case "completed":
			entry.State = StateDone
		case "failed":
			entry.State, entry.Detail = StateFailed, firstLine(run.Error, maxDetail)
		case "cancelled":
			entry.State = StateStopped
		case "running":
			entry.State = StateRunning
		default:
			entry.State = StateQueued
		}
		if !run.EndedAt.IsZero() {
			ended := run.EndedAt
			entry.EndedAt, end = &ended, ended
		}
		entry.Trace = BuildTrace(nil, "experiment", run.StartedAt, end)
		entries = append(entries, entry)
	}
	return entries, nil
}

func (x Index) names(ctx context.Context) map[string]string {
	if x.Names == nil {
		return nil
	}
	return x.Names(ctx)
}

func (x Index) now() time.Time {
	if x.Now != nil {
		return x.Now()
	}
	return time.Now()
}

func runState(status durable.TaskStatus) State {
	switch status {
	case durable.TaskStatusQueued:
		return StateQueued
	case durable.TaskStatusRunning:
		return StateRunning
	case durable.TaskStatusWaiting:
		return StateWaiting
	case durable.TaskStatusCompleted:
		return StateDone
	case durable.TaskStatusFailed:
		return StateFailed
	}
	return StateStopped
}

func taskStatus(state State) durable.TaskStatus {
	switch state {
	case StateQueued:
		return durable.TaskStatusQueued
	case StateRunning:
		return durable.TaskStatusRunning
	case StateWaiting:
		return durable.TaskStatusWaiting
	case StateDone:
		return durable.TaskStatusCompleted
	case StateFailed:
		return durable.TaskStatusFailed
	case StateStopped:
		return durable.TaskStatusCancelled
	}
	return ""
}

// ParseState reads a state from a query.
func ParseState(value string) (State, bool) {
	state := State(strings.TrimSpace(value))
	return state, state == "" || taskStatus(state) != ""
}
