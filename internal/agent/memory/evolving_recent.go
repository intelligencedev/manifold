package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

func (em *EvolvingMemory) GetRecentWindow() []*MemoryEntry {
	return em.recentWindow(context.Background())
}
func (em *EvolvingMemory) recentWindow(ctx context.Context) []*MemoryEntry {
	em.mu.RLock()
	entries := cloneEntrySlice(em.entries)
	em.mu.RUnlock()

	if len(entries) == 0 {
		return nil
	}
	entries = slices.DeleteFunc(entries, func(e *MemoryEntry) bool { return !projectVisible(ctx, e) })
	start := 0
	if len(entries) > em.windowSz {
		start = len(entries) - em.windowSz
	}
	return slices.DeleteFunc(entries[start:], func(e *MemoryEntry) bool {
		return e.Scope == MemoryScopeProject && len(em.validateProjectSources(ctx, []ScoredMemoryEntry{{Entry: e}})) == 0
	})
}

// BuildExpRecentContext constructs a compressed summary of recent episodes.
func (em *EvolvingMemory) BuildExpRecentContext() string {
	return em.RecentProjectContext(context.Background())
}
func (em *EvolvingMemory) RecentProjectContext(ctx context.Context) string {
	recent := em.recentWindow(ctx)
	if len(recent) == 0 {
		return ""
	}

	var result strings.Builder
	result.WriteString("## Recent Task History\n\n")
	for i, entry := range recent {
		if entry.Scope == MemoryScopeProject {
			fmt.Fprintf(&result, "%d. %s\n", i+1, projectCheckSummary(entry.StructuredFeedback))
			continue
		}
		result.WriteString(fmt.Sprintf("%d. Task: %s | Outcome: %s\n",
			i+1, truncate(entry.Input, 80), outcomeLabel(entry)))
	}
	return result.String() + "\n"
}

func outcomeLabel(entry *MemoryEntry) string {
	if isUnverifiedCompletion(entry.StructuredFeedback) {
		if entry.StructuredFeedback.UserObservation != "" {
			return entry.StructuredFeedback.UserObservation
		}
		return "completed_unverified"
	}
	return entry.Feedback
}
