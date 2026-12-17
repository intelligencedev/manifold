package observability

import (
	"context"
	"io"
	stdlog "log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"manifold/internal/signals"
)

// Install the bridge just once. A logger retained before the dashboard starts
// sees the same current sinks as the global and standard library loggers.
var outputs = &logOutputs{fallback: os.Stderr, console: os.Stdout}

func init() {
	log.Logger = zerolog.New(outputs)
	stdlog.SetFlags(0)
	stdlog.SetOutput(&libraryLog{})
}

// The standard logger carries arbitrary library text, even JSON-looking text.
// It has no authority to emit application events. Sample bursts (for example
// during model initialization) without inspecting or storing the payload.
type libraryLog struct{ last atomic.Int64 }

func (l *libraryLog) Write(p []byte) (int, error) {
	now := time.Now().Unix()
	if prev := l.last.Load(); prev != now && l.last.CompareAndSwap(prev, now) {
		outputs.send(SanitizeLogLine([]byte(`{"level":"debug","event":"diagnostics.library"}`)))
	}
	return len(p), nil
}

type logOutputs struct {
	size, limit                     int64
	mu                              sync.Mutex
	file                            *os.File
	fallback, console, side, export io.Writer
	tee                             bool
	unavailable                     bool
}

const EnvLogStdout = "MANIFOLD_LOG_STDOUT"

// ConsoleLoggingRequested reports an explicit developer console request.
func ConsoleLoggingRequested() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvLogStdout))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// InitLogger replaces the previous destinations. Never print the attempted
// path or the OS error, both of which can contain personal information.
func InitLogger(logPath string, level string) {
	outputs.mu.Lock()
	outputs.close()
	outputs.tee = ConsoleLoggingRequested()
	outputs.unavailable = logPath != "" && outputs.open(logPath) != nil
	if outputs.unavailable {
		outputs.reportFailure()
	}
	outputs.mu.Unlock()
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "warning" {
		level = "warn"
	}
	lvl := zerolog.InfoLevel
	if parsed, err := zerolog.ParseLevel(level); level != "" && err == nil {
		lvl = parsed
	}
	zerolog.SetGlobalLevel(lvl)
}

// CloseLogger closes the owned file once, leaving only sanitized stderr.
func CloseLogger() {
	outputs.mu.Lock()
	defer outputs.mu.Unlock()
	outputs.close()
}

func (w *logOutputs) close() {
	if w.file != nil {
		_ = w.file.Close()
	}
	w.file, w.side, w.export = nil, nil, nil
	w.tee, w.unavailable = false, false
}

// EnableOTelLogging adds at most one exporter to this logger generation.
func EnableOTelLogging(serviceName string) {
	outputs.mu.Lock()
	defer outputs.mu.Unlock()
	if outputs.export == nil {
		outputs.export = NewOTelWriter(serviceName)
	}
}

// AddLogWriter replaces the process viewer and reports a startup file error
// that may have occurred before that viewer was ready.
func AddLogWriter(writer io.Writer) {
	outputs.mu.Lock()
	defer outputs.mu.Unlock()
	outputs.side = writer
	if outputs.unavailable && writer != nil {
		_, _ = writer.Write(fileErrorLine())
	}
}

func fileErrorLine() []byte {
	r := logRecord{Time: time.Now().UTC(), Level: "warn", Event: "diagnostics.file.failed", Error: signals.ErrLogUnavailable, EventID: signals.NewID("ev"), BootID: bootID, Version: appVersion}
	r.classify()
	return r.line()
}

func (w *logOutputs) reportFailure() {
	line := fileErrorLine()
	_, _ = w.fallback.Write(line)
	if w.side != nil {
		_, _ = w.side.Write(line)
	}
}

func (w *logOutputs) Write(data []byte) (int, error) {
	w.send(SanitizeLogLine(data))
	return len(data), nil
}

func (w *logOutputs) send(line []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		if err := w.appendLine(line); err != nil {
			if w.file != nil {
				_ = w.file.Close()
			}
			w.file = nil
			w.unavailable = true
			w.reportFailure()
		}
	}
	if w.file == nil {
		_, _ = w.fallback.Write(line)
	}
	if w.tee {
		_, _ = w.console.Write(line)
	}
	if w.side != nil {
		_, _ = w.side.Write(line)
	}
	if w.export != nil {
		_, _ = w.export.Write(line)
	}
}

// LogRecorder queues only projected fields, never a context or an input
// payload. Its worker owns delivery. Log sinks are shared with legacy logs.
type LogRecorder struct {
	prices     atomic.Pointer[PriceBook]
	desktop    bool
	detailDays atomic.Int32
	history    atomic.Pointer[history]
	degraded   atomic.Bool
	recentMu   sync.RWMutex
	recent     []logRecord
	queue      chan delivery
	done       chan struct{}
	mu         sync.RWMutex
	closed     bool
	dropped    atomic.Uint64
}

// NewLogRecorder starts one bounded writer. The owner calls Shutdown before
// closing the shared file and exporter.
func NewLogRecorder() *LogRecorder {
	return newLogRecorder(outputs.send)
}

func makeRecorder() *LogRecorder {
	return &LogRecorder{queue: make(chan delivery, 256), done: make(chan struct{})}
}

func newLogRecorder(send func([]byte)) *LogRecorder {
	r := makeRecorder()
	go func() {
		defer close(r.done)
		for item := range r.queue {
			send(item.record.line())
		}
	}()
	return r
}

// Record captures a validated signal without waiting for I/O.
func (r *LogRecorder) Record(ctx context.Context, event signals.Event) {
	record, ok := signalRecord(ctx, event)
	if !ok {
		r.dropped.Add(1)
		return
	}
	if end, isEnd := event.(signals.AttemptEnded); isEnd {
		record.setCharge(r.prices.Load().estimate(record.Time, end))
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed || (r.desktop && len(r.queue) >= cap(r.queue)-32 && reserveTerminalSpace(record)) {
		r.dropped.Add(1)
		return
	}
	select {
	case r.queue <- delivery{record: record}:
	default:
		r.dropped.Add(1)
	}
}

// Dropped counts invalid, late and over-capacity events.
func (r *LogRecorder) Dropped() uint64 { return r.dropped.Load() }

// Shutdown stops acceptance once and joins the writer, bounded by ctx.
func (r *LogRecorder) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	if !r.closed {
		close(r.queue)
		r.closed = true
	}
	r.mu.Unlock()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// LogFileUnavailable reports an open or write failure in this logger generation.
// A readable file can contain only old records after a failed append.
func LogFileUnavailable() bool {
	outputs.mu.Lock()
	defer outputs.mu.Unlock()
	return outputs.unavailable
}
