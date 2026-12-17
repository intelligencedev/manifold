package agentd

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"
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

// Bound each read even when the persistent log has grown for months. Read the
// file afresh so appends, truncation and rotation are visible on the next poll.
const maxLogTailBytes int64 = 8 << 20

type fileLogMetrics struct {
	path    string
	maxLogs int
}

func newFileLogMetrics(path string, maxLogs int) *fileLogMetrics {
	if maxLogs <= 0 {
		maxLogs = 5000
	}
	return &fileLogMetrics{path: path, maxLogs: maxLogs}
}

func (p *fileLogMetrics) Source() string { return "file" }

func (p *fileLogMetrics) Logs(ctx context.Context, window time.Duration, limit int) ([]LogEntry, time.Duration, error) {
	if limit <= 0 {
		limit = 200
	}
	return p.read(ctx, window, min(limit, p.maxLogs), "")
}

func (p *fileLogMetrics) LogDetail(ctx context.Context, window time.Duration, id string) (*LogEntry, time.Duration, error) {
	entries, applied, err := p.read(ctx, window, p.maxLogs, id)
	if err != nil || len(entries) == 0 {
		return nil, applied, err
	}
	return &entries[0], applied, nil
}

func (p *fileLogMetrics) read(ctx context.Context, window time.Duration, limit int, id string) ([]LogEntry, time.Duration, error) {
	if window <= 0 {
		window = 24 * time.Hour
	}
	file, err := os.Open(p.path)
	if err != nil {
		return nil, window, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, window, err
	}
	start := max(int64(0), info.Size()-maxLogTailBytes)
	tail, err := io.ReadAll(io.NewSectionReader(file, start, info.Size()-start))
	if err != nil {
		return nil, window, err
	}
	if start > 0 {
		// The bounded read can start in the middle of a JSON record.
		first := bytes.IndexByte(tail, '\n')
		if first < 0 {
			return []LogEntry{}, window, nil
		}
		start += int64(first + 1)
		tail = tail[first+1:]
	}
	// Ignore an in-flight write until its terminating newline arrives.
	end := bytes.LastIndexByte(tail, '\n')
	cutoff := time.Now().Add(-window).Unix()
	entries := make([]LogEntry, 0, min(limit, 200))
	for end >= 0 && len(entries) < limit {
		if err := ctx.Err(); err != nil {
			return nil, window, err
		}
		begin := bytes.LastIndexByte(tail[:end], '\n') + 1
		line := tail[begin:end]
		if len(bytes.TrimSpace(line)) > 0 {
			entry := parseProcessLogEntry(line)
			// Seconds + message is not unique: bursts often repeat the same
			// event with different fields. File position and content preserve
			// identity across polls while distinguishing those occurrences.
			hash := sha1.New()
			_, _ = fmt.Fprintf(hash, "%d:", start+int64(begin))
			_, _ = hash.Write(line)
			entry.ID = "file-" + hex.EncodeToString(hash.Sum(nil))
			if entry.Timestamp >= cutoff && (id == "" || entry.ID == id) {
				entries = append(entries, entry)
				if id != "" {
					break
				}
			}
		}
		end = begin - 1
	}
	return entries, window, nil
}
