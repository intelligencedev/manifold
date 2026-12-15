package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"manifold/internal/signals"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/noop"
	"go.opentelemetry.io/otel/trace"
)

func TestSanitizeLogLine(t *testing.T) {
	t.Parallel()
	const marker = "fixture-secret"
	for _, raw := range []string{
		marker, "{\xFF" + marker, strings.Repeat(marker, 10000),
		`{"time":"not-time","error":"fixture-secret"}`,
		`{"level":"fixture-secret","message":"fixture-secret","component":"fixture-secret","event":"fixture-secret","service":"fixture-secret","app_version":"fixture-secret","boot_id":"fixture-secret","event_id":"fixture-secret"}`,
		`{"run_id":"fixture-secret","task_id":"fixture-secret","call_id":"fixture-secret","provider_try":3,"parent_span_id":"fixture-secret","trace_id":"fixture-secret","span_id":"fixture-secret"}`,
		`{"event":"run.ended","model":"fixture-secret","message":"fixture-secret","error_code":"fixture-secret","outcome":"fixture-secret","recovery_action":"fixture-secret","provider":"fixture-secret","operation":"fixture-secret","phase":"fixture-secret","step":"fixture-secret","state":"fixture-secret","model_slot":"fixture-secret","duration_ms":-1}`,
		`{"level":"fatal","url":"https://fixture-secret.invalid","origin":"fixture-secret","title":"fixture-secret","page":"fixture-secret","reference":"fixture-secret","approval":"fixture-secret","screenshot":"fixture-secret","tool":{"args":["fixture-secret"]},"cookie":"fixture-secret","authorization":"fixture-secret","headers":{"X-Manifold-Desktop-Token":"fixture-secret"}}`,
	} {
		line := SanitizeLogLine([]byte(raw))
		require.True(t, utf8.Valid(line))
		require.True(t, json.Valid(line))
		assert.Less(t, len(line), 2048)
		assert.Equal(t, 1, bytes.Count(line, []byte("\n")))
		assert.NotContains(t, string(line), marker)
		assert.Equal(t, line, SanitizeLogLine(line))
		var record logRecord
		require.NoError(t, json.Unmarshal(line, &record))
		assert.Equal(t, signals.SchemaVersion, record.Schema)
		assert.Equal(t, time.UTC, record.Time.Location())
		for _, field := range []string{record.Component, record.Message, record.EventID, record.Version, record.BootID, record.Level, string(record.Event)} {
			assert.NotEmpty(t, field)
		}
	}
}

// The agent engine logs "step" as a number while setup steps are names. A field
// whose type differs must not discard the rest of an otherwise readable record.
func TestSanitizeLogLineKeepsRecordWithMismatchedField(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"level":"warn","step":3,"final_len":42,"time":"2026-12-15T19:23:57Z","message":"engine_stream_final"}`,
		`{"level":"error","partial":"{\"path\":\"fixture-secret\"}","index":1,"time":"2026-12-15T19:23:57Z","message":"anthropic_tool_delta"}`,
	} {
		line := SanitizeLogLine([]byte(raw))
		assert.NotContains(t, string(line), "fixture-secret")
		var record logRecord
		require.NoError(t, json.Unmarshal(line, &record))
		assert.Equal(t, signals.Name("diagnostics.legacy"), record.Event, raw)
		assert.NotEqual(t, "info", record.Level, "the original level survives")
		assert.Equal(t, time.Date(2026, 12, 15, 19, 23, 57, 0, time.UTC), record.Time)
		assert.Empty(t, record.Step)
		assert.False(t, record.Partial)
	}
	for _, raw := range []string{`"fixture-secret"`, `42`, `["fixture-secret"]`} {
		var record logRecord
		require.NoError(t, json.Unmarshal(SanitizeLogLine([]byte(raw)), &record))
		assert.Equal(t, signals.Name("diagnostics.invalid"), record.Event, raw)
	}
}

func TestLogRecorderLifecycle(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	var sink bytes.Buffer
	InitLogger("", "info")
	AddLogWriter(&sink)
	r := NewLogRecorder()
	c := signals.Correlation{RunID: signals.NewID("run"), TaskID: signals.NewID("task"), Attempt: 2, Operation: signals.OperationChat}.ChildSpan().ChildSpan()
	ctx := signals.WithCorrelation(t.Context(), c)
	ref := signals.AttemptRef{Call: signals.NewID("call"), Try: 1, Provider: signals.ProviderOpenAI, Slot: signals.SlotPrimary, Billing: signals.BillingMetered, Model: "fixture-secret", Streamed: true}
	events := []signals.Event{
		signals.LaunchStarted{},
		signals.LaunchPhaseEnded{Phase: signals.PhaseSettings, Outcome: signals.OutcomeSuccess},
		signals.LaunchEnded{Outcome: signals.OutcomeSuccess},
		signals.SetupStepEnded{Step: signals.StepCommit, Outcome: signals.OutcomeSuccess},
		signals.RunStarted{},
		signals.RunStateChanged{State: signals.RunExecuting},
		signals.AttemptStarted{Attempt: ref},
		signals.AttemptFirstContent{Attempt: ref, Duration: time.Millisecond},
		signals.AttemptEnded{Attempt: ref, Duration: 1500 * time.Microsecond, Outcome: signals.OutcomeTimeout, Retryable: true, Error: signals.ErrProviderTimeout},
		signals.RunFirstVisible{Mode: signals.ModeStreamed, Duration: time.Second},
		signals.RunEnded{Outcome: signals.OutcomeFailed, Error: signals.ErrProviderTimeout, Wall: time.Second},
	}
	for i, event := range events {
		if i < 4 {
			r.Record(t.Context(), event)
		} else {
			r.Record(ctx, event)
		}
	}
	r.Record(ctx, signals.RunEnded{Outcome: "fixture-secret"})
	require.NoError(t, r.Shutdown(t.Context()))
	require.NoError(t, r.Shutdown(t.Context()))
	r.Record(ctx, signals.RunStarted{})
	assert.Equal(t, uint64(2), r.Dropped())
	assert.NotContains(t, sink.String(), "fixture-secret")
	lines := bytes.Split(bytes.TrimSpace(sink.Bytes()), []byte("\n"))
	require.Len(t, lines, len(events))
	seen := map[string]bool{}
	for i, line := range lines {
		var record logRecord
		require.NoError(t, json.Unmarshal(line, &record))
		assert.Equal(t, events[i].Name(), record.Event)
		assert.Equal(t, bootID, record.BootID)
		assert.False(t, seen[record.EventID])
		seen[record.EventID] = true
		if i < 4 {
			assert.Empty(t, record.Run)
		} else {
			assert.Equal(t, c.TraceID, record.Trace)
			assert.Equal(t, c.SpanID, record.Span)
			assert.Equal(t, c.ParentSpanID, record.Parent)
			assert.Equal(t, c.Attempt, record.Attempt)
			assert.Equal(t, c.RunID, record.Run)
			assert.Equal(t, c.TaskID, record.Task)
		}
		if record.Event == signals.NameAttemptEnded {
			assert.Equal(t, "warn", record.Level)
			assert.True(t, record.Retryable)
			require.NotNil(t, record.Duration)
			assert.Equal(t, 1.5, *record.Duration)
			assert.Equal(t, signals.RecoverOpenModelSettings, record.Recovery)
			assert.Equal(t, ref.Call, record.Call)
			assert.Equal(t, ref.Try, record.Try)
		}
	}
}

func TestLogRecorderPressureAndConcurrentShutdown(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	var first sync.Once
	r := newLogRecorder(func([]byte) { first.Do(func() { close(started); <-release }) })
	ctx := t.Context()
	r.Record(ctx, signals.LaunchStarted{})
	<-started
	for range cap(r.queue) + 1 {
		r.Record(ctx, signals.LaunchStarted{})
	}
	assert.Equal(t, uint64(1), r.Dropped())
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	assert.ErrorIs(t, r.Shutdown(cancelled), context.Canceled)
	close(release)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { r.Record(ctx, signals.LaunchStarted{}); assert.NoError(t, r.Shutdown(ctx)) })
	}
	wg.Wait()
	assert.Equal(t, uint64(9), r.Dropped())
}

func TestLoggerWithTraceBridgesContextsAndReopens(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	path := filepath.Join(t.TempDir(), "log")
	InitLogger(path, "warning")
	old := outputs.file
	require.NotNil(t, old)
	c := signals.Correlation{RunID: signals.NewID("run"), TaskID: signals.NewID("task"), Attempt: 1, Operation: signals.OperationChat}.ChildSpan()
	ctx := signals.WithCorrelation(t.Context(), c)
	retained := LoggerWithTrace(ctx)
	InitLogger(path, "info")
	_, err := old.Stat()
	require.Error(t, err)
	retained.Info().Msg("summary_failed")
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	LoggerWithTrace(trace.ContextWithSpanContext(t.Context(), sc)).Info().Msg("llm_request")
	CloseLogger()
	CloseLogger()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, 2, bytes.Count(data, []byte("\n")))
	for _, id := range []string{c.RunID, c.TaskID, c.TraceID, c.SpanID, sc.TraceID().String(), sc.SpanID().String()} {
		assert.Contains(t, string(data), id)
	}
}

type captureLogger struct {
	noop.Logger
	output strings.Builder
}

func (l *captureLogger) Emit(ctx context.Context, record otellog.Record) {
	fmt.Fprintln(&l.output, record.Body().AsString(), trace.SpanContextFromContext(ctx).TraceID())
	record.WalkAttributes(func(kv otellog.KeyValue) bool { fmt.Fprintln(&l.output, kv.Key, kv.Value); return true })
}

func TestOTelWriterRejectsRawPayloads(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	EnableOTelLogging("manifold")
	writer := outputs.export
	EnableOTelLogging("manifold")
	assert.Same(t, writer, outputs.export)
	capture := &captureLogger{}
	w := NewOTelWriter("manifold")
	w.logger = capture
	for _, data := range []string{"fixture-secret", `{"message":"fixture-secret","trace_id":"1234567890abcdef1234567890abcdef","span_id":"abcdef1234567890","nested":{"cookie":"fixture-secret"}}`} {
		n, err := w.Write([]byte(data))
		require.NoError(t, err)
		require.Equal(t, len(data), n)
	}
	assert.NotContains(t, capture.output.String(), "fixture-secret")
	assert.Contains(t, capture.output.String(), "1234567890abcdef1234567890abcdef")
}

func TestWriteFailureKeepsProcessViewer(t *testing.T) {
	resetLoggerGlobals(t, io.Discard)
	var sink bytes.Buffer
	InitLogger(filepath.Join(t.TempDir(), "log"), "debug")
	AddLogWriter(&sink)
	require.NoError(t, outputs.file.Close())
	LoggerWithTrace(t.Context()).Error().Msg("fixture-secret")
	assert.Contains(t, sink.String(), "log_unavailable")
	assert.NotContains(t, sink.String(), "fixture-secret")
	assert.Equal(t, 2, bytes.Count(sink.Bytes(), []byte("\n")))
}

func TestLaunchDiagnosticsUseFixedMessages(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"app.profile.busy", "app.start.failed", "app.host.panic", "runtime.export.failed"} {
		var r logRecord
		data := fmt.Appendf(nil, `{"level":"warn","event":%q,"message":"fixture-secret","error":"fixture-secret"}`, name)
		require.NoError(t, json.Unmarshal(SanitizeLogLine(data), &r))
		assert.Equal(t, name, string(r.Event))
		assert.NotEmpty(t, r.Message)
		assert.NotContains(t, r.Message, "fixture-secret")
	}
}

func TestRunBreakdownProjection(t *testing.T) {
	t.Parallel()
	ctx := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "run_fixture", Operation: signals.OperationChat})
	event := signals.RunEnded{Outcome: signals.OutcomeSuccess, Mode: signals.ModeStreamed, Wall: 10 * time.Second, Active: 6 * time.Second, HumanWait: 3 * time.Second, QueueWait: time.Second}
	record, ok := signalRecord(ctx, event)
	require.True(t, ok)
	var got map[string]any
	require.NoError(t, json.Unmarshal(SanitizeLogLine(record.line()), &got))
	require.Equal(t, 6000., got["active_ms"])
	require.Equal(t, 1000., got["queue_wait_ms"])
	require.Equal(t, 3000., got["human_wait_ms"])
	for _, raw := range []string{
		`{"event":"run.ended","active_ms":2}`,
		`{"event":"run.ended","duration_ms":1,"queue_wait_ms":2}`,
		`{"event":"run.ended","duration_ms":9,"human_wait_ms":-1}`,
		`{"event":"run.started","duration_ms":3,"active_ms":2}`,
	} {
		require.NotContains(t, string(SanitizeLogLine([]byte(raw))), "active_ms")
		require.NotContains(t, string(SanitizeLogLine([]byte(raw))), "wait_ms")
	}
}

func TestSleepTimingRecords(t *testing.T) {
	t.Parallel()
	sleep, ok := signalRecord(t.Context(), signals.SleepStarted{})
	require.True(t, ok)
	require.Equal(t, signals.NameSleepStarted, sleep.Event)
	require.Nil(t, sleep.Duration)
	wake, ok := signalRecord(t.Context(), signals.WakeObserved{Duration: time.Minute})
	require.True(t, ok)
	require.Equal(t, signals.NameWakeObserved, wake.Event)
	require.Equal(t, new(60000.0), wake.Duration)
	orphan, ok := signalRecord(t.Context(), signals.WakeObserved{})
	require.True(t, ok)
	require.Nil(t, orphan.Duration)
	ctx := signals.WithCorrelation(t.Context(), signals.Correlation{RunID: "root", Operation: signals.OperationChat})
	event, ok := signalRecord(ctx, signals.RunEnded{Outcome: signals.OutcomeCancelled, Wall: time.Minute, Resumed: true, Interrupted: time.Second})
	require.True(t, ok)
	require.Equal(t, new(1000.0), event.Interrupted)
}

func TestWindowSignalsHaveStableDiagnostics(t *testing.T) {
	t.Parallel()
	for _, e := range []signals.Event{signals.WindowHidden{}, signals.WindowShown{}, signals.LaunchForwarded{}, signals.TrayUnavailable{}, signals.ShutdownStarted{}} {
		record, ok := signalRecord(t.Context(), e)
		require.True(t, ok)
		require.Equal(t, e.Name(), record.Event)
		require.Contains(t, string(SanitizeLogLine(record.line())), string(e.Name()))
	}
}
