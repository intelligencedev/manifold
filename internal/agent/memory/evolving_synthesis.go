package memory

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func (em *EvolvingMemory) Synthesize(ctx context.Context, currentTask string, retrieved []*MemoryEntry) string {
	scored := make([]ScoredMemoryEntry, 0, len(retrieved))
	for _, entry := range retrieved {
		scored = append(scored, ScoredMemoryEntry{Entry: entry})
	}
	return em.SynthesizeScored(ctx, currentTask, scored)
}

func (em *EvolvingMemory) SynthesizeScored(ctx context.Context, currentTask string, retrieved []ScoredMemoryEntry) string {
	return em.synthesizeScored(ctx, currentTask, retrieved, nil)
}

func (em *EvolvingMemory) synthesizeScored(ctx context.Context, currentTask string, retrieved []ScoredMemoryEntry, projections *[]verifiedProjection) string {
	start := time.Now()
	em.mu.RLock()
	cb := em.callbacks
	em.mu.RUnlock()

	if len(retrieved) == 0 {
		if cb != nil && cb.OnSynthesized != nil {
			cb.OnSynthesized(&MemoryEvent{
				Phase:      PhaseSynthesis,
				Timestamp:  start,
				Input:      currentTask,
				OutputSize: 0,
				DurationMs: time.Since(start).Milliseconds(),
			})
		}
		return ""
	}

	var result strings.Builder
	result.WriteString("## Past Relevant Experiences\n\n")

	var eligible []ScoredMemoryEntry
	var verifiedChecks strings.Builder
	var unverified []ScoredMemoryEntry
	for _, item := range retrieved {
		if item.Entry != nil && item.Entry.Scope == MemoryScopeProject {
			feedback := item.Entry.StructuredFeedback
			offset := result.Len() + len(verifiedHeader) + verifiedChecks.Len()
			if verifiedChecks.Len() > 0 {
				offset++
			}
			summary := renderProjectChecks(feedback, func(c CheckEvidence, line string, pos int) {
				if projections != nil && c.SourceMessageID != "" {
					*projections = append(*projections, verifiedProjection{sourceID: c.SourceMessageID, digest: c.Digest, call: c.CallID,
						run: feedback.Source.RunID, tool: c.Tool, gate: c.Target, start: offset + pos, line: line})
				}
			})
			if summary != "" {
				if verifiedChecks.Len() > 0 {
					verifiedChecks.WriteByte('\n')
				}
				verifiedChecks.WriteString(summary)
			}
			continue
		}
		if item.Entry != nil && isUnverifiedCompletion(item.Entry.StructuredFeedback) {
			unverified = append(unverified, item)
		} else {
			eligible = append(eligible, item)
		}
	}
	if verifiedChecks.Len() > 0 {
		result.WriteString(verifiedHeader)
		result.WriteString(verifiedChecks.String())
		result.WriteString("\n\n")
	}
	if len(unverified) > 0 {
		result.WriteString("## Past Tasks With Unverified Outcomes\n\n")
		result.WriteString("Lessons here come from earlier runs and were not checked. Confirm them before relying on them.\n\n")
		for _, item := range unverified {
			result.WriteString(formatExperience(item.Entry) + "\n")
		}
	}
	successes, cautions := partitionScoredRetrievedByOutcome(eligible)
	if len(successes) > 0 {
		result.WriteString("## Strategies That Worked\n\n")
		for i, entry := range successes {
			result.WriteString(fmt.Sprintf("### Experience %d\n", i+1))
			result.WriteString(formatScoredExperience(entry) + "\n\n")
		}
	}
	if len(cautions) > 0 {
		result.WriteString("## Mistakes to Avoid\n\n")
		for i, entry := range cautions {
			result.WriteString(fmt.Sprintf("### Experience %d\n", i+1))
			result.WriteString(formatScoredExperience(entry) + "\n\n")
		}
	}

	if cb != nil && cb.OnSynthesized != nil {
		retrievedIDs := make([]string, 0, len(retrieved))
		for _, r := range retrieved {
			if r.Entry != nil {
				retrievedIDs = append(retrievedIDs, r.Entry.ID)
			}
		}
		cb.OnSynthesized(&MemoryEvent{
			Phase:        PhaseSynthesis,
			Timestamp:    start,
			Input:        currentTask,
			RetrievedIDs: retrievedIDs,
			OutputSize:   len(result.String()),
			DurationMs:   time.Since(start).Milliseconds(),
		})
	}

	return result.String()
}

func partitionScoredRetrievedByOutcome(retrieved []ScoredMemoryEntry) ([]ScoredMemoryEntry, []ScoredMemoryEntry) {
	successes := make([]ScoredMemoryEntry, 0, len(retrieved))
	cautions := make([]ScoredMemoryEntry, 0, len(retrieved))
	for _, item := range retrieved {
		entry := item.Entry
		if entry == nil {
			continue
		}
		if entry.StructuredFeedback != nil && entry.StructuredFeedback.Type == FeedbackFailure {
			cautions = append(cautions, item)
			continue
		}
		if entry.StructuredFeedback != nil && (entry.StructuredFeedback.Type == FeedbackPartial || entry.StructuredFeedback.Type == FeedbackInProgress) {
			cautions = append(cautions, item)
			continue
		}
		if strings.EqualFold(entry.Feedback, string(FeedbackFailure)) || strings.EqualFold(entry.Feedback, string(FeedbackPartial)) {
			cautions = append(cautions, item)
			continue
		}
		successes = append(successes, item)
	}
	return successes, cautions
}

func formatScoredExperience(item ScoredMemoryEntry) string {
	if item.Entry == nil {
		return ""
	}
	s := formatExperience(item.Entry)
	if item.HasDense || item.HasRerank {
		s += "**Relevance:**"
		if item.HasDense {
			s += fmt.Sprintf(" similarity %.3f", item.Dense)
		}
		if item.HasRerank {
			s += fmt.Sprintf(" rerank %.3f", item.Rerank)
		}
		s += "\n"
	} else if item.Score != 0 {
		s += fmt.Sprintf("**Retrieval Score:** %.3f\n", item.Score)
	}
	return s
}

const (
	// summaryUnavailable is stored by earlier builds when summarizing failed.
	summaryUnavailable = "(summary unavailable)"
	// Four retrieved memories must still fit the shared runtime budget.
	maxUnverifiedLessonBytes = 600
)

// unverifiedLessons renders what an earlier run concluded without presenting it
// as fact. Each field stays on one line so stored text cannot open a section.
func unverifiedLessons(entry *MemoryEntry) string {
	label := "unverified"
	if entry.StructuredFeedback.UserObservation == userDisputed {
		label = "disputed by the user"
	}
	var s strings.Builder
	for _, field := range []struct{ name, text string }{{"Lesson", entry.Summary}, {"Strategy", entry.StrategyCard}} {
		text := strings.Join(strings.Fields(field.text), " ")
		if text == "" || text == summaryUnavailable {
			continue
		}
		if len(text) > maxUnverifiedLessonBytes {
			text = limitUTF8Bytes(text, maxUnverifiedLessonBytes) + "..."
		}
		fmt.Fprintf(&s, "%s (%s): %s\n", field.name, label, text)
	}
	return s.String()
}

// formatExperience converts a memory entry into a structured textual block (template S from paper).
func formatExperience(entry *MemoryEntry) string {
	if entry.Scope == MemoryScopeProject {
		return projectCheckSummary(entry.StructuredFeedback) + "\n"
	}
	var s string
	if isUnverifiedCompletion(entry.StructuredFeedback) {
		f := entry.StructuredFeedback
		s = fmt.Sprintf("Task: %s\n", truncate(entry.Input, 200))
		if f.UserObservation != "" {
			s += fmt.Sprintf("Reported outcome: %s\n", f.UserObservation)
		}
		for _, c := range f.Checks {
			s += fmt.Sprintf("Observed check: %s (passed=%t)\n", c.Target, c.Passed)
		}
		return s + unverifiedLessons(entry)
	}
	s += fmt.Sprintf("**Task:** %s\n", truncate(entry.Input, 200))
	s += fmt.Sprintf("**Outcome:** %s\n", entry.Feedback)
	if entry.MemoryType != "" {
		s += fmt.Sprintf("**Type:** %s\n", entry.MemoryType)
	}
	if entry.Summary != "" {
		s += fmt.Sprintf("**Key Lesson:** %s\n", entry.Summary)
	}
	if entry.StrategyCard != "" {
		s += fmt.Sprintf("**Strategy:** %s\n", entry.StrategyCard)
	}
	if entry.Output != "" {
		s += fmt.Sprintf("**Solution:** %s\n", truncate(entry.Output, 150))
	}
	return s
}
