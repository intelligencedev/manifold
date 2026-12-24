package agentd

import (
	"context"
	"fmt"
	"manifold/internal/graphscope"
	"strings"
	"time"

	"manifold/internal/agent/memory"
	"manifold/internal/agent/memory/belief"
	"manifold/internal/agent/memory/magma"
	"manifold/internal/transit"
)

type evolvingMagmaSink struct {
	service     *magma.Service
	workerCount int
}

func (s evolvingMagmaSink) IngestEvolvingMemory(ctx context.Context, userID int64, sessionID string, entry *memory.MemoryEntry) (string, error) {
	if s.service == nil || entry == nil || strings.TrimSpace(entry.ID) == "" {
		return "", nil
	}
	s.service.StartConsolidationWorkers(context.Background(), s.workerCount)
	text := evolvingMagmaText(entry)
	assistant := ""
	if entry.Scope == memory.MemoryScopeProject {
		text = entry.ProjectCheckText()
		if text == "" {
			return "", nil
		}
		assistant = entry.StructuredFeedback.Source.AssistantID
	}
	resp, err := s.service.Ingest(ctx, magma.IngestRequest{
		ID:        "evolving:" + entry.ID,
		Tenant:    graphscope.Tenant(userID, entry.SourceProject(), sessionID),
		SessionID: sessionID,
		Text:      text,
		CreatedAt: entry.CreatedAt,
		Metadata: map[string]any{
			"source":   "evolving_memory",
			"entry_id": entry.ID, "assistant_id": assistant,
			"memory_type": string(entry.MemoryType),
			"scope":       string(entry.Scope),
		},
	})
	if err != nil {
		return "", err
	}
	return resp.EventID, nil
}

// ForgetEvolvingMemory removes the graph event made from a deleted memory.
func (s evolvingMagmaSink) ForgetEvolvingMemory(ctx context.Context, userID int64, sessionID string, entry *memory.MemoryEntry) error {
	if s.service == nil || entry == nil || strings.TrimSpace(entry.ID) == "" {
		return nil
	}
	tenant := graphscope.Tenant(userID, entry.SourceProject(), sessionID)
	_, err := s.service.DeleteEvent(ctx, "event:"+tenant+":evolving:"+entry.ID)
	return err
}

func evolvingMagmaText(entry *memory.MemoryEntry) string {
	var text strings.Builder
	writeEvolvingMagmaLine(&text, "Input", entry.Input)
	writeEvolvingMagmaLine(&text, "Summary", entry.Summary)
	writeEvolvingMagmaLine(&text, "Feedback", entry.Feedback)
	writeEvolvingMagmaLine(&text, "Output", entry.Output)
	writeEvolvingMagmaLine(&text, "Strategy", entry.StrategyCard)
	writeEvolvingMagmaLine(&text, "Trace", entry.RawTrace)
	return strings.TrimSpace(text.String())
}

func writeEvolvingMagmaLine(text *strings.Builder, label, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	if text.Len() > 0 {
		text.WriteByte('\n')
	}
	text.WriteString(label)
	text.WriteString(": ")
	text.WriteString(value)
}

type beliefMagmaSink struct {
	service     *magma.Service
	workerCount int
}

func (s beliefMagmaSink) IngestBelief(ctx context.Context, episode belief.Episode, item belief.Belief) (string, error) {
	if s.service == nil || strings.TrimSpace(item.ID) == "" {
		return "", nil
	}
	s.service.StartConsolidationWorkers(context.Background(), s.workerCount)
	resp, err := s.service.Ingest(ctx, magma.IngestRequest{
		ID:        "belief:" + item.ID,
		Tenant:    graphscope.Tenant(item.TenantID, episode.ProjectID, episode.SessionID),
		SessionID: firstNonEmptyString(episode.SessionID, item.ScopeID),
		Text:      beliefMagmaText(episode, item),
		CreatedAt: firstNonZeroTime(item.UpdatedAt, item.CreatedAt, timeFromPointer(episode.EndedAt)),
		Metadata: map[string]any{
			"source":           "belief_memory",
			"belief_id":        item.ID,
			"episode_id":       episode.ID,
			"scope_id":         item.ScopeID,
			"kind":             string(item.Kind),
			"enforcement":      string(item.Enforcement),
			"confidence":       item.Confidence,
			"evidence_for":     item.EvidenceFor,
			"evidence_against": item.EvidenceAgainst,
			"status":           string(item.Status),
			"review_state":     string(item.ReviewState),
			"source_quality":   item.SourceQuality,
		},
	})
	if err != nil {
		return "", err
	}
	return resp.EventID, nil
}

func beliefMagmaText(episode belief.Episode, item belief.Belief) string {
	var text strings.Builder
	writeEvolvingMagmaLine(&text, "Belief", item.Statement)
	writeEvolvingMagmaLine(&text, "Kind", string(item.Kind))
	writeEvolvingMagmaLine(&text, "Enforcement", string(item.Enforcement))
	writeEvolvingMagmaLine(&text, "Confidence", fmt.Sprintf("%.2f", item.Confidence))
	writeEvolvingMagmaLine(&text, "Evidence", fmt.Sprintf("+%d/-%d", item.EvidenceFor, item.EvidenceAgainst))
	writeEvolvingMagmaLine(&text, "Status", string(item.Status))
	writeEvolvingMagmaLine(&text, "Scope", item.ScopeID)
	writeEvolvingMagmaLine(&text, "Episode", episode.ID)
	writeEvolvingMagmaLine(&text, "Project", episode.ProjectID)
	writeEvolvingMagmaLine(&text, "Objective", episode.ObjectiveID)
	return strings.TrimSpace(text.String())
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstNonZeroTime(values ...time.Time) time.Time {
	for _, value := range values {
		if !value.IsZero() {
			return value
		}
	}
	return time.Time{}
}

func timeFromPointer(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return *value
}

type transitMagmaSink struct {
	service     *magma.Service
	workerCount int
}

func (s transitMagmaSink) IngestTransitRecord(ctx context.Context, record transit.Record) (string, error) {
	if s.service == nil || strings.TrimSpace(record.KeyName) == "" {
		return "", nil
	}
	if !record.Embed {
		return "", nil
	}
	s.service.StartConsolidationWorkers(context.Background(), s.workerCount)
	tenant := fmt.Sprintf("user:%d", record.TenantID)
	// Transit records have no immutable project ID. Keep the historical mirror
	// out of chat namespaces until the store can attest that provenance.
	resp, err := s.service.Ingest(ctx, magma.IngestRequest{
		ID:        "transit:" + record.KeyName,
		Tenant:    tenant,
		SessionID: "transit",
		Text:      transitMagmaText(record),
		CreatedAt: firstNonZeroTime(record.UpdatedAt, record.CreatedAt),
		Metadata: map[string]any{
			"source":       "transit",
			"key_name":     record.KeyName,
			"description":  record.Description,
			"version":      record.Version,
			"base64":       record.Base64,
			"embed":        record.Embed,
			"embed_source": record.EmbedSource,
			"created_by":   record.CreatedBy,
			"updated_by":   record.UpdatedBy,
		},
	})
	if err != nil {
		return "", err
	}
	return resp.EventID, nil
}

func transitMagmaText(record transit.Record) string {
	var text strings.Builder
	writeEvolvingMagmaLine(&text, "Transit key", record.KeyName)
	writeEvolvingMagmaLine(&text, "Description", record.Description)
	writeEvolvingMagmaLine(&text, "Value", record.Value)
	writeEvolvingMagmaLine(&text, "Version", fmt.Sprintf("%d", record.Version))
	return strings.TrimSpace(text.String())
}
