package agentd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/observability"
)

type testLogMetricsProvider struct {
	source string
	logs   []LogEntry
	detail *LogEntry
}

func (p testLogMetricsProvider) Logs(context.Context, time.Duration, int) ([]LogEntry, time.Duration, error) {
	return p.logs, time.Hour, nil
}

func (p testLogMetricsProvider) LogDetail(context.Context, time.Duration, string) (*LogEntry, time.Duration, error) {
	return p.detail, time.Hour, nil
}

func (p testLogMetricsProvider) Source() string { return p.source }

func TestMetricsLogsHandlerPrefersLiveProcessLogs(t *testing.T) {
	t.Parallel()

	liveEntry := LogEntry{ID: "live", Timestamp: time.Now().Unix(), Level: "info", Message: "live event"}
	app := &app{
		cfg: &config.Config{},
		logMetrics: []logMetricsProvider{
			testLogMetricsProvider{source: "clickhouse", logs: []LogEntry{{ID: "delayed", Message: "delayed event"}}},
			testLogMetricsProvider{source: "process", logs: []LogEntry{liveEntry}},
		},
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/metrics/logs?window=1h", nil)

	app.metricsLogsHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response logMetricsResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Source != "process" {
		t.Fatalf("expected live process source, got %q", response.Source)
	}
	if len(response.Logs) != 1 || response.Logs[0].ID != liveEntry.ID {
		t.Fatalf("expected live process logs, got %+v", response.Logs)
	}
}

func TestMetricsLogDetailHandlerPrefersLiveProcessLogs(t *testing.T) {
	t.Parallel()

	liveEntry := &LogEntry{ID: "shared-id", Timestamp: time.Now().Unix(), Level: "info", Message: "live detail"}
	app := &app{
		cfg: &config.Config{},
		logMetrics: []logMetricsProvider{
			testLogMetricsProvider{source: "clickhouse", detail: &LogEntry{ID: "shared-id", Message: "delayed detail"}},
			testLogMetricsProvider{source: "process", detail: liveEntry},
		},
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/metrics/logs/detail?id=shared-id&window=1h", nil)

	app.metricsLogDetailHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response logDetailResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Source != "process" {
		t.Fatalf("expected live process source, got %q", response.Source)
	}
	if response.Log == nil || response.Log.Message != liveEntry.Message {
		t.Fatalf("expected live process detail, got %+v", response.Log)
	}
}

func TestFailedLogWriterDoesNotHideBehindReadableFile(t *testing.T) {
	observability.InitLogger(filepath.Join(t.TempDir(), "absent", "private.log"), "info")
	t.Cleanup(observability.CloseLogger)
	process := newProcessLogMetrics(10)
	observability.AddLogWriter(process)
	a := &app{cfg: &config.Config{}, logMetrics: []logMetricsProvider{testLogMetricsProvider{source: "file"}, process}}
	w := httptest.NewRecorder()
	a.metricsLogsHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/metrics/logs", nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"fileUnavailable":true`)
	require.Contains(t, w.Body.String(), `"source":"process"`)
	require.Contains(t, w.Body.String(), "log_unavailable")
	require.NotContains(t, w.Body.String(), "private.log")
}

func TestHistoricalExportUsesSafeProjection(t *testing.T) {
	now := time.Now()
	secret := "fixture-private.invalid"
	entry := historicalLogEntry(now, secret, secret, secret, secret)
	raw, err := json.Marshal(entry)
	require.NoError(t, err)
	require.NotContains(t, string(raw), secret)
	require.Equal(t, "diagnostics.legacy", entry.Attributes["event"])
	require.Equal(t, entry.ID, historicalLogEntry(now, secret, secret, secret, secret).ID)
	require.NotEqual(t, entry.ID, historicalLogEntry(now.Add(time.Nanosecond), secret, secret, secret, secret).ID)
	require.Equal(t, "mcp.refresh.failed", historicalLogEntry(now, "warn", "mcp.refresh.failed", "", "").Attributes["event"])
}

func TestRecentRunProjectionExcludesPayloads(t *testing.T) {
	query := recentRunsQuery("traces")
	require.NotContains(t, query, "prompt_preview")
	require.NotContains(t, query, "prompt_raw")
	require.Equal(t, "LLM run", agentRunFromClickHouseRow(recentRunRow{}).Prompt)
}
