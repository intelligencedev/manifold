package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	stdlog "log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"manifold/internal/config"
	"manifold/internal/desktop/ui"
)

func TestFileLogsThroughDesktopProxy(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manifold.log")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	logger := zerolog.New(file).With().Timestamp().Logger()
	// This retained logger bypasses the later process buffer, like stdlog and
	// subsystem loggers created before initMetrics in production.
	standard := stdlog.New(logger, "", 0)
	logger.Info().Msg("agentd listening")
	process := newProcessLogMetrics(5000)
	app := &app{cfg: &config.Config{}, logMetrics: []logMetricsProvider{
		testLogMetricsProvider{source: "clickhouse"}, process, newFileLogMetrics(path, 5000),
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/metrics/logs", app.metricsLogsHandler())
	mux.HandleFunc("/api/metrics/logs/detail", app.metricsLogDetailHandler())
	backend := httptest.NewServer(desktopAccessHandler("test-token", false, mux))
	t.Cleanup(backend.Close)
	proxy, err := ui.NewHandler(ui.Options{BackendURL: backend.URL, AccessToken: "test-token"})
	if err != nil {
		t.Fatal(err)
	}
	read := func(path string, response any) {
		t.Helper()
		rr := httptest.NewRecorder()
		proxy.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusOK || rr.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status=%d headers=%v body=%s", rr.Code, rr.Header(), rr.Body.String())
		}
		if err := json.Unmarshal(rr.Body.Bytes(), response); err != nil {
			t.Fatal(err)
		}
	}
	var first logMetricsResponse
	read("/api/metrics/logs?window=1h", &first)
	if first.Source != "file" || len(first.Logs) != 1 || first.Logs[0].Attributes["event"] != "runtime.listening" {
		t.Fatalf("startup logs missing: %+v", first)
	}
	standard.Print("standard_logger_after_first_poll")
	logger.Info().Str("decision", "keep").Msg("jev_evaluation")
	logger.Info().Str("decision", "discard").Msg("jev_evaluation")
	var next logMetricsResponse
	read("/api/metrics/logs?window=1h", &next)
	if next.Source != "file" || len(next.Logs) != 4 || next.Logs[2].Attributes["event"] != "diagnostics.legacy" {
		t.Fatalf("appended logs missing: %+v", next)
	}
	if next.Logs[0].ID == next.Logs[1].ID || next.Logs[3].ID != first.Logs[0].ID {
		t.Fatal("log IDs must be unique per occurrence and stable across polls")
	}
	var detail logDetailResponse
	read("/api/metrics/logs/detail?window=1h&id="+next.Logs[0].ID, &detail)
	if detail.Log == nil || detail.Log.Attributes["decision"] != "discard" {
		t.Fatalf("wrong log detail: %+v", detail)
	}
}

func TestFileLogsFollowPartialWritesAndRotation(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manifold.log")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	provider := newFileLogMetrics(path, 2)
	write("{\"message\":\"llm_request\"}\n{\"message\":\"summary")
	logs, _, err := provider.Logs(t.Context(), time.Hour, 200)
	if err != nil || len(logs) != 1 || logs[0].Attributes["event"] != "runtime.request" {
		t.Fatalf("partial record included: %+v, %v", logs, err)
	}
	write("{\"message\":\"llm_request\"}\n{\"message\":\"summary_failed\"}\n")
	logs, _, err = provider.Logs(t.Context(), time.Hour, 1)
	if err != nil || len(logs) != 1 || logs[0].Attributes["event"] != "runtime.summary.failed" {
		t.Fatalf("completed append missing: %+v, %v", logs, err)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	write("{\"message\":\"agentd listening\"}\n")
	logs, _, err = provider.Logs(t.Context(), time.Hour, 200)
	if err != nil || len(logs) != 1 || logs[0].Attributes["event"] != "runtime.listening" {
		t.Fatalf("rotation not followed: %+v, %v", logs, err)
	}
	write("")
	logs, _, err = provider.Logs(t.Context(), 0, 0)
	if err != nil || len(logs) != 0 {
		t.Fatalf("truncated file retained old logs: %+v, %v", logs, err)
	}
}

func TestFileLogsBoundedTailAndWindow(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "manifold.log")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.CopyN(file, strings.NewReader(strings.Repeat("x", int(maxLogTailBytes)+100)), maxLogTailBytes+100)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString("\n{\"time\":\"2000-01-01T00:00:00Z\",\"message\":\"expired\"}\n{\"message\":\"jev_evaluation\"}\n")
	_ = file.Close()
	provider := newFileLogMetrics(path, 2)
	logs, _, err := provider.Logs(t.Context(), time.Hour, 200)
	if err != nil || len(logs) != 1 || logs[0].Attributes["event"] != "runtime.evaluation" {
		t.Fatalf("tail/window filtering failed: %+v, %v", logs, err)
	}
	entry, _, err := provider.LogDetail(t.Context(), time.Hour, "missing")
	if err != nil || entry != nil {
		t.Fatalf("missing detail: %+v, %v", entry, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := provider.Logs(ctx, time.Hour, 200); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestFileLogsMissingFileFallsBackToProcess(t *testing.T) {
	t.Parallel()
	process := newProcessLogMetrics(10)
	_, _ = process.Write([]byte(`{"message":"fallback"}`))
	app := &app{cfg: &config.Config{}, logMetrics: []logMetricsProvider{
		newFileLogMetrics(filepath.Join(t.TempDir(), "missing"), 10), process,
	}}
	rr := httptest.NewRecorder()
	app.metricsLogsHandler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/metrics/logs", nil))
	var response logMetricsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Source != "process" || len(response.Logs) != 1 || response.Logs[0].Attributes["event"] != "diagnostics.legacy" {
		t.Fatalf("fallback failed: %+v", response)
	}
}
