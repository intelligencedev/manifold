package runindex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"manifold/internal/durable"
	"manifold/internal/tools/patchtool"
)

const (
	// ChangesPath is where the changes to a project's files are served.
	ChangesPath = "/api/runs/changes"

	// changeRuns is how many of a project's newest runs are read.
	changeRuns = 100
	// maxEditBytes bounds the text one change may carry.
	maxEditBytes = 64 << 10
)

// Change is what one tool call did to one file.
type Change struct {
	Path string `json:"path"`
	// Did is added, wrote, changed, moved or deleted.
	Did   string    `json:"did"`
	Agent string    `json:"agent,omitempty"`
	RunID string    `json:"runId"`
	Run   string    `json:"run"`
	At    time.Time `json:"at"`
	// Edits are the exact texts it replaced, in order. They are left out when
	// they are too long to show.
	Edits []Edit `json:"edits,omitempty"`
	// Undo says that the edits are enough to put the file back.
	Undo bool `json:"undo,omitempty"`
}

// Edit is one replaced passage.
type Edit struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

// Changes returns what agents did to the files of a project, newest first.
func (x Index) Changes(ctx context.Context, userID int64, projectID string) ([]Change, error) {
	changes := []Change{}
	if x.Store == nil || projectID == "" {
		return changes, nil
	}
	names := x.names(ctx)
	for offset, read := 0, 0; read < changeRuns; {
		page, err := x.Store.ListTasksPage(ctx, userID, durable.TaskListFilter{Limit: durable.MaxTaskListLimit, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, task := range page.Tasks {
			run := outline(task, names)
			if run.ProjectID != projectID || read == changeRuns {
				continue
			}
			read++
			found, err := x.changesOf(ctx, userID, task)
			if err != nil {
				return nil, err
			}
			for i := range found {
				found[i].RunID, found[i].Run = run.ID, run.Title
				if task.ParentTaskID != "" {
					// Helpers are no pages of their own.
					found[i].RunID = task.ParentTaskID
				}
			}
			changes = append(changes, found...)
		}
		offset += len(page.Tasks)
		if !page.HasMore || len(page.Tasks) == 0 {
			break
		}
	}
	slices.SortStableFunc(changes, func(a, b Change) int { return b.At.Compare(a.At) })
	return changes, nil
}

func (x Index) changesOf(ctx context.Context, userID int64, task durable.Task) ([]Change, error) {
	key := fmt.Sprintf("manifold.run-changes.v1.%d", task.Attempt)
	finished := task.CompletedAt != nil
	if finished {
		var kept []Change
		if raw, ok, err := x.Store.GetCheckpoint(ctx, task.ID, key); err == nil && ok && json.Unmarshal(raw, &kept) == nil {
			return kept, nil
		}
	}
	events, err := x.Store.ListTaskEventsNamed(ctx, userID, task.ID, traceEvents)
	if err != nil {
		return nil, err
	}
	changes := BuildChanges(events, lead(task))
	if finished {
		if raw, err := json.Marshal(changes); err == nil {
			// Losing the copy only means reading the events again.
			_, _ = x.Store.SaveCheckpoint(ctx, task.ID, key, raw)
		}
	}
	return changes, nil
}

// BuildChanges reads the changes to files from the events of a run. Calls
// that failed or never came back changed nothing that can be told.
func BuildChanges(events []durable.Event, lead string) []Change {
	changes := []Change{}
	agents := map[string]string{"": first(lead, "orchestrator")}
	open := map[string][]Change{}
	for _, event := range events {
		_, kind, _ := strings.Cut(event.Name, ".")
		payload := event.Payload
		if inner, ok := payload["event"].(map[string]any); ok {
			payload = inner
		}
		call := text(payload, "call_id")
		id := call + "\x00" + text(payload, "tool_id")
		switch kind {
		case "agent_start":
			agents[call] = text(payload, "agent")
			if text(payload, "parent_call_id") == "" && agents[call] != "" {
				agents[""] = agents[call]
			}
		case "agent_tool_start", "tool_start":
			args, _ := payload["args"].(string)
			open[id] = fileChanges(first(text(payload, "tool_name"), text(payload, "title")), args)
		case "agent_tool_result", "tool_result":
			if text(payload, "error") == "" && !resultFailed(text(payload, "data")) {
				for _, change := range open[id] {
					change.Agent, change.At = first(agents[call], agents[""]), event.OccurredAt
					changes = append(changes, change)
				}
			}
			delete(open, id)
		}
	}
	return changes
}

// fileChanges says what a call asks for. Only calls that carry the text they
// replace can be undone.
func fileChanges(tool, raw string) []Change {
	var args struct {
		Path       string   `json:"path"`
		Content    string   `json:"content"`
		Old        string   `json:"old_content"`
		New        string   `json:"new_content"`
		ReplaceAll bool     `json:"replace_all"`
		Encoding   string   `json:"encoding"`
		Patch      string   `json:"patch"`
		Patches    []string `json:"patches"`
		DryRun     bool     `json:"dry_run"`
	}
	if json.Unmarshal([]byte(raw), &args) != nil || args.DryRun {
		return nil
	}
	switch tool {
	case "file_write", "write_file":
		change := Change{Path: args.Path, Did: "wrote"}
		if args.Encoding == "" || args.Encoding == "utf-8" {
			change.Edits = []Edit{{After: args.Content}}
		}
		return keep(change)
	case "file_edit":
		return keep(Change{Path: args.Path, Did: "changed", Edits: []Edit{{Before: args.Old, After: args.New}}, Undo: !args.ReplaceAll})
	case "file_patch":
		return keep(Change{Path: args.Path, Did: "changed", Edits: []Edit{{After: args.Content}}})
	case "file_delete":
		return keep(Change{Path: args.Path, Did: "deleted"})
	case "apply_patch":
		var changes []Change
		for _, body := range append(args.Patches, args.Patch) {
			changes = append(changes, patchChanges(body)...)
		}
		return changes
	}
	return nil
}

func patchChanges(body string) []Change {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	patch, err := patchtool.ParsePatch(body)
	if err != nil {
		return nil
	}
	var changes []Change
	for _, hunk := range patch.Hunks {
		change := Change{Path: hunk.Path, Did: "changed", Undo: true}
		switch {
		case hunk.Adds():
			change.Did, change.Edits = "added", []Edit{{After: hunk.Contents}}
		case hunk.Deletes():
			change.Did, change.Undo = "deleted", false
		default:
			if hunk.MovePath != "" {
				change.Path, change.Did, change.Undo = hunk.MovePath, "moved", false
			}
			for _, chunk := range hunk.Chunks {
				change.Edits = append(change.Edits, Edit{Before: strings.Join(chunk.OldLines, "\n"), After: strings.Join(chunk.NewLines, "\n")})
			}
		}
		changes = append(changes, keep(change)...)
	}
	return changes
}

func keep(change Change) []Change {
	if change.Path = strings.TrimSpace(change.Path); change.Path == "" {
		return nil
	}
	size := 0
	for _, edit := range change.Edits {
		size += len(edit.Before) + len(edit.After)
	}
	if size > maxEditBytes {
		change.Edits, change.Undo = nil, false
	}
	return []Change{change}
}

// ChangesHandler serves the changes to the files of one project.
func ChangesHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		userID, ok := deps.Authorize(w, r)
		if !ok {
			return
		}
		project := r.URL.Query().Get("project")
		if project == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		changes, err := deps.Index.Changes(r.Context(), userID, project)
		if err != nil {
			deps.WriteError(w, err)
			return
		}
		deps.WriteJSON(w, http.StatusOK, map[string]any{"changes": changes})
	}
}
