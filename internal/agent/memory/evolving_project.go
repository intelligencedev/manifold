package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

type memoryProjectKey struct{}
type projectReuseKey struct{}

// WithMemoryProject binds retrieval to the project selected for this run.
// A cached session manager can serve simultaneous turns in different projects.
func WithMemoryProject(ctx context.Context, project string) context.Context {
	return context.WithValue(ctx, memoryProjectKey{}, strings.TrimSpace(project))
}
func MemoryProject(ctx context.Context) string {
	p, _ := ctx.Value(memoryProjectKey{}).(string)
	return p
}
func ProjectReuseEnabled(ctx context.Context) bool {
	on, _ := ctx.Value(projectReuseKey{}).(bool)
	return on
}
func (e *MemoryEntry) SourceProject() string {
	if e == nil || e.StructuredFeedback == nil {
		return ""
	}
	return e.StructuredFeedback.Source.ProjectID
}
func (em *EvolvingMemory) reuseEnabled() bool {
	if em.projectReuseSetting != nil {
		return em.projectReuseSetting()
	}
	return em.projectReuse
}

// ProjectCheckText is the only cross-session text that a verified project
// episode may supply to another memory system.
func (e *MemoryEntry) ProjectCheckText() string {
	if e == nil || e.Scope != MemoryScopeProject {
		return ""
	}
	return projectCheckSummary(e.StructuredFeedback)
}

// ProjectCheckAvailable confirms the live source and the user's current reuse
// setting before a graph mirror is admitted to another session.
func (em *EvolvingMemory) ProjectCheckAvailable(ctx context.Context, project, id, assistant string) bool {
	if em == nil || !em.reuseEnabled() || project == "" || id == "" || assistant == "" {
		return false
	}
	e := &MemoryEntry{ID: id, Scope: MemoryScopeProject, StructuredFeedback: &StructuredFeedback{Source: OutcomeSource{ProjectID: project, AssistantID: assistant}}}
	return len(em.validateProjectSources(WithMemoryProject(ctx, project), []ScoredMemoryEntry{{Entry: e}})) == 1
}
func projectCheckSummary(f *StructuredFeedback) string {
	if f == nil || f.AssessmentVersion != 1 || f.Source.ProjectID == "" || f.Source.AssistantID == "" || f.Type == FeedbackFailure || f.Type == FeedbackPartial || f.Source.RunID == "" || f.UserObservation == "user_disputed" {
		return ""
	}
	var lines []string
	for _, c := range f.Checks {
		if !c.Passed {
			return ""
		}
		if c.Tool == "code_qa_run" && c.Project == f.Source.ProjectID && c.Ref != "" && c.Revision != "" && c.Repository != "" && c.Target != "" && c.CallID != "" && c.Digest != "" {
			lines = append(lines, fmt.Sprintf("Check %s passed on %s at %s in %s (run %s, call %s).", c.Target, c.Ref, c.Revision, c.Repository, f.Source.RunID, c.CallID))
		}
	}
	return strings.Join(lines, "\n")
}
func projectVisible(ctx context.Context, e *MemoryEntry) bool {
	if e == nil {
		return false
	}
	if p := e.SourceProject(); p != "" && p != MemoryProject(ctx) {
		return false
	}
	if e.Scope == MemoryScopeProject {
		return projectCheckSummary(e.StructuredFeedback) != ""
	}
	if e.Scope == MemoryScopeUser && e.MemoryType == MemoryProcedural {
		return false
	}
	return true
}

func (em *EvolvingMemory) validateProjectSources(ctx context.Context, rows []ScoredMemoryEntry) []ScoredMemoryEntry {
	store, ok := em.store.(interface {
		ProjectSourceExists(context.Context, int64, string, *MemoryEntry) (bool, error)
	})
	return slices.DeleteFunc(rows, func(r ScoredMemoryEntry) bool {
		if r.Entry == nil {
			return true
		}
		if r.Entry.Scope != MemoryScopeProject {
			return false
		}
		if !ok {
			return true
		}
		live, err := store.ProjectSourceExists(ctx, em.userID, MemoryProject(ctx), r.Entry)
		return err != nil || !live
	})
}
