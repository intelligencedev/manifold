package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"

	"manifold/internal/config"
)

// LogEntry represents a single log entry returned to the UI.
type LogEntry struct {
	ID                 string            `json:"id"`
	Timestamp          int64             `json:"timestamp"`
	Level              string            `json:"level"`
	Message            string            `json:"message"`
	Service            string            `json:"service,omitempty"`
	TraceID            string            `json:"traceId,omitempty"`
	SpanID             string            `json:"spanId,omitempty"`
	Tags               []string          `json:"tags,omitempty"`
	Attributes         map[string]string `json:"attributes,omitempty"`
	ResourceAttributes map[string]string `json:"resourceAttributes,omitempty"`
}

type clickhouseLogMetrics struct {
	conn    clickhouse.Conn
	table   string
	timeout time.Duration
}

func newClickHouseLogMetrics(ctx context.Context, cfg config.ClickHouseConfig) (*clickhouseLogMetrics, error) {
	dsn := strings.TrimSpace(cfg.DSN)
	if dsn == "" {
		return nil, nil
	}

	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse clickhouse dsn: %w", err)
	}
	if cfg.Database != "" {
		opts.Auth.Database = cfg.Database
	} else if opts.Auth.Database == "" {
		if opts.Settings != nil {
			if raw, ok := opts.Settings["database"]; ok {
				opts.Auth.Database = fmt.Sprint(raw)
				delete(opts.Settings, "database")
			}
		}
	}

	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open clickhouse connection: %w", err)
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	tableName := strings.TrimSpace(cfg.LogsTable)
	if tableName == "" {
		tableName = "logs"
	}
	table, err := sanitizeIdentifier(tableName, true)
	if err != nil {
		return nil, fmt.Errorf("invalid logs table: %w", err)
	}

	ctxPing, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := conn.Ping(ctxPing); err != nil {
		return nil, fmt.Errorf("clickhouse ping: %w", err)
	}

	return &clickhouseLogMetrics{conn: conn, table: table, timeout: timeout}, nil
}

func (c *clickhouseLogMetrics) Source() string {
	return "clickhouse"
}

func (c *clickhouseLogMetrics) Logs(ctx context.Context, window time.Duration, limit int) ([]LogEntry, time.Duration, error) {
	if c == nil || c.conn == nil {
		return nil, 0, errors.New("clickhouse connection is nil")
	}
	if limit <= 0 {
		limit = 200
	}
	if window <= 0 {
		window = 24 * time.Hour
	}

	start := time.Now().Add(-window)
	query := fmt.Sprintf(`
SELECT
  Timestamp,
  left(SeverityText, 16),
  left(LogAttributes['event'], 64),
  left(TraceId, 64),
  left(SpanId, 32)
FROM %s
WHERE Timestamp >= ?
  AND (ServiceName = 'manifold' OR ResourceAttributes['service.instance.id'] = 'manifold')
ORDER BY Timestamp DESC
LIMIT ?
`, c.table)

	execCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rows, err := c.conn.Query(execCtx, query, start, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []LogEntry
	for rows.Next() {
		var ts time.Time
		var level, event, traceID, spanID string
		if err := rows.Scan(&ts, &level, &event, &traceID, &spanID); err != nil {
			return nil, 0, err
		}
		entry := historicalLogEntry(ts, level, event, traceID, spanID)
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return out, window, nil
}

func (c *clickhouseLogMetrics) LogDetail(ctx context.Context, window time.Duration, id string) (*LogEntry, time.Duration, error) {
	if c == nil || c.conn == nil {
		return nil, 0, errors.New("clickhouse connection is nil")
	}
	if window <= 0 {
		window = 24 * time.Hour
	}
	needle := strings.TrimSpace(id)
	if needle == "" {
		return nil, window, nil
	}

	start := time.Now().Add(-window)
	query := fmt.Sprintf(`
SELECT
  Timestamp,
  left(SeverityText, 16),
  left(LogAttributes['event'], 64),
  left(TraceId, 64),
  left(SpanId, 32)
FROM %s
WHERE Timestamp >= ?
  AND (ServiceName = 'manifold' OR ResourceAttributes['service.instance.id'] = 'manifold')
ORDER BY Timestamp DESC
LIMIT 1000
`, c.table)

	execCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	rows, err := c.conn.Query(execCtx, query, start)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	for rows.Next() {
		var ts time.Time
		var level, event, traceID, spanID string
		if err := rows.Scan(&ts, &level, &event, &traceID, &spanID); err != nil {
			return nil, 0, err
		}
		entry := historicalLogEntry(ts, level, event, traceID, spanID)
		if entry.ID == needle {
			return &entry, window, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return nil, window, nil
}

// Historical collectors can contain unsanitized bodies, service names and
// resource attributes. Fetch only protocol fields and reapply the local allowlist.
func historicalLogEntry(ts time.Time, level, event, traceID, spanID string) LogEntry {
	raw, _ := json.Marshal(map[string]any{"time": ts.UTC(), "level": level, "event": event, "trace_id": traceID, "span_id": spanID})
	entry := parseProcessLogEntry(raw)
	// Synthetic event and boot IDs assigned by the legacy decoder do not
	// identify the original export. Use a stable lookup key for detail requests.
	delete(entry.Attributes, "boot_id")
	delete(entry.Attributes, "event_id")
	entry.ID = buildLogEntryID(ts.UnixNano(), entry.Level, entry.Message, entry.Service, entry.TraceID, entry.SpanID)
	return entry
}
