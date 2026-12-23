package databases

import (
	"context"
	"sort"
	"strings"

	"manifold/internal/persistence"
)

func parentUserMessageIDForAssistantMessage(ctx context.Context, chat persistence.ChatStore, userID *int64, sessionID, messageID string) (string, bool, error) {
	if chat == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(messageID) == "" {
		return "", false, nil
	}
	messages, err := chat.ListMessages(ctx, userID, sessionID, 0)
	if err != nil {
		return "", false, err
	}
	targetIndex := -1
	for i, message := range messages {
		if strings.TrimSpace(message.ID) == strings.TrimSpace(messageID) {
			targetIndex = i
			break
		}
	}
	if targetIndex < 0 || !strings.EqualFold(strings.TrimSpace(messages[targetIndex].Role), "assistant") {
		return "", false, nil
	}
	for i := targetIndex - 1; i >= 0; i-- {
		message := messages[i]
		if !strings.EqualFold(strings.TrimSpace(message.Role), "user") {
			continue
		}
		id := strings.TrimSpace(message.ID)
		if id == "" {
			continue
		}
		return id, true, nil
	}
	return "", false, nil
}

func sortLLMRequestsByCreatedAt(out []persistence.LLMRequest) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
}

// Directly linked requests take precedence over legacy parent-only snapshots.
const pageRequestSummarySQL = `
SELECT id, COALESCE(NULLIF((
	SELECT COUNT(*) FROM llm_requests WHERE session_id = $2 AND message_id = page.id
), 0), (
	SELECT COUNT(*) FROM llm_requests WHERE session_id = $2 AND message_id = ''
	AND page.parent <> '' AND parent_user_message_id = page.parent
)), COALESCE((
 SELECT agent_id FROM llm_requests
 WHERE session_id = $2 AND message_id = page.id AND call_id = '' AND agent_id <> ''
 ORDER BY created_at, id LIMIT 1
), '') FROM page`

func scanPageRequestSummaries(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) (map[string]persistence.RequestSummary, error) {
	counts := make(map[string]persistence.RequestSummary)
	for rows.Next() {
		var id string
		var summary persistence.RequestSummary
		if err := rows.Scan(&id, &summary.Count, &summary.AgentName); err != nil {
			return nil, err
		}
		counts[id] = summary
	}
	return counts, rows.Err()
}

func pageRequestParents(ctx context.Context, chat persistence.ChatStore, userID *int64, sessionID string, page []persistence.ChatMessage) (map[string]string, error) {
	if chat != nil {
		if _, err := chat.GetSession(ctx, userID, sessionID); err != nil {
			return nil, err
		}
	}
	parents := make(map[string]string)
	parent := ""
	known := chat == nil
	for _, msg := range page {
		switch strings.ToLower(strings.TrimSpace(msg.Role)) {
		case "user":
			if chat != nil {
				parent = msg.ID
			}
			known = true
		case "assistant":
			// Only the first group of replies can have its parent outside the page.
			if !known {
				id, err := pageBoundaryParent(ctx, chat, userID, sessionID, msg.ID)
				if err != nil {
					return nil, err
				}
				parent = id
				known = true
			}
			parents[msg.ID] = parent
		}
	}
	return parents, nil
}

func pageBoundaryParent(ctx context.Context, chat persistence.ChatStore, userID *int64, sessionID, assistantID string) (string, error) {
	if lookup, ok := chat.(interface {
		precedingUserID(context.Context, string, string) (string, error)
	}); ok {
		return lookup.precedingUserID(ctx, sessionID, assistantID)
	}
	id, _, err := parentUserMessageIDForAssistantMessage(ctx, chat, userID, sessionID, assistantID)
	return id, err
}
