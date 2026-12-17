package observability

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"manifold/internal/signals"
)

// EventQuery filters sanitized detail. The cursor is an exclusive (time, ID)
// boundary. The original as-of time travels with it.
type EventQuery struct {
	Outcome             signals.Outcome
	Window, Cursor, Run string
	// Level selects records at or above one severity: warn or error.
	Level string
	Kind  signals.Name
	Limit int
}

type EventPage struct {
	Events  []json.RawMessage `json:"events"`
	Next    string            `json:"next,omitempty"`
	Partial bool              `json:"partial"`
}

// levels maps a minimum severity to the stored levels it includes.
var levels = map[string][]string{"": nil, "warn": {"warn", "error"}, "error": {"error"}}

type boundary struct {
	asOf, at int64
	id       string
}

func (q EventQuery) bounds() (boundary, error) {
	now := time.Now().UnixMicro()
	if _, ok := windows[q.Window]; !ok || q.Limit < 1 || q.Limit > 100 || len(q.Cursor) > 96 || q.Run != "" && !opaquePattern.MatchString(q.Run) {
		return boundary{}, ErrQuery
	}
	if _, ok := descriptions[q.Kind]; !ok && q.Kind != "" {
		return boundary{}, ErrQuery
	}
	if q.Outcome != "" && !q.Outcome.Valid() {
		return boundary{}, ErrQuery
	}
	if _, ok := levels[q.Level]; !ok {
		return boundary{}, ErrQuery
	}
	if q.Cursor == "" {
		return boundary{now, now, ""}, nil
	}
	parts := strings.Split(q.Cursor, ".")
	if len(parts) != 3 || !opaquePattern.MatchString(parts[2]) {
		return boundary{}, ErrQuery
	}
	end, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || end <= 0 || end > now {
		return boundary{}, ErrQuery
	}
	at, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || at <= 0 || at >= end {
		return boundary{}, ErrQuery
	}
	return boundary{end, at, parts[2]}, nil
}

func (p *EventPage) add(r logRecord) {
	p.Events = append(p.Events, json.RawMessage(SanitizeLogLine(r.line())))
}

// Events fetches a bounded page in descending order. Data is re-projected
// when read, including when the file was written by a previous version.
func (r *LogRecorder) Events(ctx context.Context, q EventQuery) (EventPage, error) {
	if err := ctx.Err(); err != nil {
		return EventPage{}, err
	}
	b, err := q.bounds()
	if err != nil {
		return EventPage{}, err
	}
	from := time.UnixMicro(b.asOf).Add(-windows[q.Window].period).UnixMicro()
	// Pair with writePending across the memory-to-disk handoff.
	r.recentMu.RLock()
	defer r.recentMu.RUnlock()
	h := r.history.Load()
	days := int(r.detailDays.Load())
	if days == 0 {
		days = 7
	}
	page := EventPage{Events: make([]json.RawMessage, 0, q.Limit), Partial: h == nil || r.degraded.Load() || r.Dropped() > 0 || windows[q.Window].period > time.Duration(days)*24*time.Hour}
	var items []logRecord
	if h != nil {
		ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
		defer cancel()
		sql := "SELECT d.at,d.id,d.line,coalesce(s.trace,''),coalesce(s.span,''),coalesce(s.parent,'') FROM detail d LEFT JOIN span s ON d.id=s.id WHERE d.at>=? AND (d.at,d.id)<(?,?)"
		args := []any{from, b.at, b.id}
		if q.Run != "" {
			sql += " AND d.run=?"
			args = append(args, q.Run)
		}
		if q.Kind != "" {
			sql += " AND json_extract(CAST(d.line AS TEXT),'$.event')=?"
			args = append(args, q.Kind)
		}
		if q.Outcome != "" {
			sql += " AND json_extract(CAST(d.line AS TEXT),'$.outcome')=?"
			args = append(args, q.Outcome)
		}
		if q.Level != "" {
			sql += " AND json_extract(CAST(d.line AS TEXT),'$.level') IN (" + strings.Repeat("?,", len(levels[q.Level])-1) + "?)"
			for _, level := range levels[q.Level] {
				args = append(args, level)
			}
		}
		sql += " ORDER BY d.at DESC,d.id DESC LIMIT ?"
		rows, err := h.db.QueryContext(ctx, sql, append(args, q.Limit+1)...)
		if err != nil {
			return EventPage{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var at int64
			var id, trace, span, parent string
			var line []byte
			if err := rows.Scan(&at, &id, &line, &trace, &span, &parent); err != nil {
				return EventPage{}, err
			}
			var item logRecord
			if !opaquePattern.MatchString(id) || len(line) > maxLogInput || json.Unmarshal(line, &item) != nil {
				page.Partial = true
				continue
			}
			item.Time = time.UnixMicro(at).UTC()
			item.EventID, item.Trace, item.Span, item.Parent = id, trace, span, parent
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return EventPage{}, err
		}
	}
	if page.Partial {
		for _, item := range r.recent {
			at := item.Time.UnixMicro()
			if at < from || at > b.at || at == b.at && item.EventID >= b.id {
				continue
			}
			if (q.Run != "" && q.Run != item.Run) ||
				(q.Kind != "" && q.Kind != item.Event) ||
				(q.Outcome != "" && q.Outcome != item.Outcome) ||
				(q.Level != "" && !slices.Contains(levels[q.Level], item.Level)) {
				continue
			}
			items = append(items, item)
		}
		slices.SortFunc(items, func(a, b logRecord) int {
			if d := cmp.Compare(b.Time.UnixMicro(), a.Time.UnixMicro()); d != 0 {
				return d
			}
			return cmp.Compare(b.EventID, a.EventID)
		})
	}
	if len(items) > q.Limit {
		items = items[:q.Limit]
		last := items[len(items)-1]
		page.Next = strconv.FormatInt(b.asOf, 10) + "." + strconv.FormatInt(last.Time.UnixMicro(), 10) + "." + last.EventID
	}
	for _, item := range items {
		page.add(item)
	}
	return page, nil
}
