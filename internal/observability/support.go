package observability

import (
	"context"
	"encoding/json"

	"manifold/internal/signals"
)

// SupportPreview returns only the latest bounded page. Every linked field,
// including a parent reference, uses the same per-report mapping. Never
// include the cursor, which contains a local event ID.
func (r *LogRecorder) SupportPreview(ctx context.Context, window string) (string, error) {
	page, err := r.Events(ctx, EventQuery{Window: window, Limit: 100})
	if err != nil {
		return "", err
	}
	report := struct {
		Window  string      `json:"window"`
		Partial bool        `json:"partial"`
		Capped  bool        `json:"capped"`
		Events  []logRecord `json:"events"`
	}{window, page.Partial, page.Next != "", make([]logRecord, 0, len(page.Events))}
	names := make(map[string]string)
	rename := func(id string) string {
		if id == "" {
			return ""
		}
		if names[id] == "" {
			names[id] = signals.NewID("ref")
		}
		return names[id]
	}
	for _, raw := range page.Events {
		var event logRecord
		if err := json.Unmarshal(raw, &event); err != nil {
			return "", errHistory
		}
		event.EventID = rename(event.EventID)
		event.BootID = rename(event.BootID)
		event.Run = rename(event.Run)
		event.Task = rename(event.Task)
		event.Call = rename(event.Call)
		event.Trace = rename(event.Trace)
		event.Span = rename(event.Span)
		event.Parent = rename(event.Parent)
		report.Events = append(report.Events, event)
	}
	output, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return "", errHistory
	}
	return string(output) + "\n", nil
}
