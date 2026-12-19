package signals

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "rewrite docs/observability/signals.md from the catalog")

// The catalog document is written from the code, so the two cannot drift.
// After a change to the contract run
//
//	go test ./internal/signals -run TestCatalogDocument -update
//
// and review the difference like any other change to the contract.
func TestCatalogDocument(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "observability", "signals.md")
	want := catalogDocument()
	if *update {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(want), 0o644))
	}
	got, err := os.ReadFile(path)
	require.NoError(t, err, "run this test with -update to write the document")
	assert.Equal(t, want, strings.ReplaceAll(string(got), "\r\n", "\n"),
		"docs/observability/signals.md is out of date; run this test with -update")
}

func catalogDocument() string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	cell := func(s string) string { return strings.ReplaceAll(s, "|", "\\|") }
	code := func(values []string) string {
		if len(values) == 0 {
			return "none"
		}
		return "`" + strings.Join(values, "`, `") + "`"
	}

	line("# Signal contract, version %d", SchemaVersion)
	line("")
	line("This file is written by `go test ./internal/signals -run TestCatalogDocument -update`.")
	line("Change `internal/signals`, then run that command. Do not edit the file by hand.")
	line("")
	line("A producer reports typed events to a `signals.Recorder`. The quantities below are")
	line("derived from those events by `internal/observability/rollup`, which implements the")
	line("counting rules once. `internal/signals` imports the standard library only.")
	line("")

	line("## Events")
	line("")
	line("The fields of an event are all it can carry. There is no free text.")
	line("")
	line("| Event | Go type | Fields |")
	line("|---|---|---|")
	for _, e := range allEvents {
		t := reflect.TypeOf(e)
		line("| `%s` | `signals.%s` | %s |", e.Name(), t.Name(), code(fieldNames(t, "")))
	}
	line("")

	line("## Correlation")
	line("")
	line("Identifiers travel in the context (`signals.WithCorrelation`) and are attached to")
	line("every event and log record. They are opaque, local to one installation and never a")
	line("metric dimension. Across a queue, a checkpoint or IPC use `Correlation.Carrier` and")
	line("`signals.FromCarrier`.")
	line("")
	line("| Field | Log key | Meaning |")
	line("|---|---|---|")
	line("| `RunID` | `run_id` | One accepted root operation. Child agents, retries, reconnects and resumed checkpoints keep it. |")
	line("| `TaskID` | `task_id` | The unit of work inside the run that is executing now. |")
	line("| `Attempt` | `attempt` | The 1-based try of that unit. A provider request is identified by `Attempt.Call` and `Attempt.Try` on its events. |")
	line("| `Operation` | `operation` | %s |", code(DimOperation.Values()))
	line("| `TraceID`, `SpanID`, `ParentSpanID` | `trace_id`, `span_id`, `parent_span_id` | Lowercase hexadecimal, 32, 16 and 16 characters. A resumed execution keeps the run and starts a new trace. |")
	line("")

	line("## Quantities")
	line("")
	line("| Name | Event | Unit | Aggregation | Dimensions | Retention | Privacy | Shown in | Producer | Recorded when | Rule |")
	line("|---|---|---|---|---|---|---|---|---|---|---|")
	for _, s := range Catalog() {
		dims := make([]string, len(s.Dimensions))
		for i, d := range s.Dimensions {
			dims[i] = string(d)
		}
		event := "derived"
		if s.Event != "" {
			event = "`" + string(s.Event) + "`"
		}
		line("| `%s` | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |",
			s.Name, event, s.Unit, s.Aggregation, code(dims), s.Retention, s.Privacy,
			cell(s.Consumer), cell(s.Producer), cell(s.Point), cell(s.Rule))
	}
	line("")

	line("## Aggregation, retention and privacy classes")
	line("")
	line("| Class | Meaning |")
	line("|---|---|")
	line("| `%s` | Adds per event. Stored per interval and summed; never cumulative across launches. |", AggCounter)
	line("| `%s` | The current value. Not summed over time. |", AggGauge)
	line("| `%s` | Bucket counts with the bounds below, an overflow bucket, the sample count and the sum. Merged by adding buckets; a percentile is computed after merging. |", AggHistogram)
	line("| `%s` | Kept with one attempt. Never combined. |", AggRecord)
	line("| `%s` | Computed from other quantities by the stated rule. |", AggDerived)
	line("| `%s` | Resets when the process starts. Kept as per-interval rollups in local diagnostics. |", RetainRollup)
	line("| `%s` | State of the running process. Unknown after a restart until durable state is reconciled, then shown as stale. |", RetainLive)
	line("| `%s` | Kept as a sanitized detail record for a shorter time. |", RetainDetail)
	line("| `%s` | A number with bounded dimensions and no identifier. |", PrivacyAggregate)
	line("| `%s` | A record joined by opaque local identifiers. An export remaps them. |", PrivacyScoped)
	line("")

	line("## Dimensions")
	line("")
	line("Every dimension has a fixed set of values. Identifiers, model names, project names,")
	line("paths, URLs and free text are never dimensions.")
	line("")
	line("| Dimension | Values |")
	line("|---|---|")
	for _, d := range []Dimension{
		DimOperation, DimOutcome, DimPhase, DimStep, DimRunState, DimResponseMode,
		DimProvider, DimModelSlot, DimUsageState, DimBilling, DimCategory, DimInterrupt, DimErrorCode,
	} {
		line("| `%s` | %s |", d, code(d.Values()))
	}
	line("| `%s` | ISO 4217 codes of the configured rates |", DimCurrency)
	line("")

	line("## Error codes")
	line("")
	line("An error is recorded as one of these codes and nothing else. Each code leads to one")
	line("fixed action in the app.")
	line("")
	line("| `error_code` | `recovery_action` |")
	line("|---|---|")
	for _, row := range errorCodes {
		line("| `%s` | `%s` |", row.code, row.action)
	}
	line("")

	line("## Duration buckets")
	line("")
	line("Upper bounds in seconds, shared by every histogram, plus one overflow bucket:")
	line("")
	bounds := make([]string, len(durationBuckets))
	for i, bound := range durationBuckets {
		bounds[i] = strconv.FormatFloat(bound, 'f', -1, 64)
	}
	line("%s", code(bounds))
	line("")

	b.WriteString(countingRules)
	return b.String()
}

// fieldNames lists the fields of an event type, with nested structs
// flattened as Outer.Inner.
func fieldNames(t reflect.Type, prefix string) []string {
	var out []string
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Type.Kind() == reflect.Struct {
			out = append(out, fieldNames(f.Type, prefix+f.Name+".")...)
			continue
		}
		out = append(out, prefix+f.Name)
	}
	return out
}

const countingRules = `## Counting rules

| Quantity | Rule as implemented |
|---|---|
| Run | One accepted root operation with a stable run id. Started is counted once at acceptance and ended once at the terminal transition (` + "`rollup.Summary`" + ` keeps the first of each per run id). Child agents, retries, reconnects and resumed checkpoints carry the run id of their root and never record ` + "`run.started`" + `. Active and waiting are gauges. |
| Completion | Outcomes are success, failed, timeout and cancelled, counted by finish time. Success rate = success / (success + failed + timeout) (` + "`Summary.SuccessRate`" + `); cancelled is shown apart; no rate when the denominator is zero. The run failure rate is not the provider attempt error rate. |
| Latency | Durations are measured with one monotonic clock in one process. Wall, active, queue wait and human wait are separate fields of ` + "`run.ended`" + `. A resumed run sets ` + "`Resumed`" + ` and ` + "`Interrupted`" + `; its durations are kept out of the histograms. Child spans are never summed into a run duration. |
| First visible response | ` + "`run.first_visible`" + ` is submit to first nonempty assistant text rendered, both read on the WebView clock. ` + "`provider.attempt.first_content`" + ` is request to first content delta on the Go clock. They are separate quantities and are never subtracted. Streamed and nonstream are separate series; tool-only runs are counted by ` + "`response_mode`" + ` and have no first visible response. |
| Usage | Provider-reported input and output are counted once per (call, try), failed and delegated attempts included. Cached and reasoning tokens are annotations already inside the totals. Measured, estimated and unavailable are separate; unavailable is missing, not zero. A replay or a repeated delivery adds nothing. |
| Request composition | The categories of ` + "`request_token_estimates`" + ` are kept as per-attempt estimates on ` + "`provider.attempt.ended`" + `. They are never added to measured usage, ` + "`saved_tool_result_tokens`" + ` is never subtracted from a billed total, and no cost is derived from them. A missing estimate is shown apart from zero. |
| Cost | ` + "`rollup.EstimateCost`" + ` prices metered attempts with measured usage and an explicit rate (provider, model, currency, effective date, source). It reports priced coverage and the reason each other attempt is unpriced. Local, subscription, unmeasured and unpriced attempts have no cost, which is not the same as free. Amounts in different currencies are never added. |
| Distribution | ` + "`rollup.Histogram`" + ` stores bucket counts with explicit bounds and overflow, the sample count and the sum. Histograms merge by adding buckets and a percentile is computed over the merged counts; percentiles are never averaged. A quantile carries its sample size and an approximate flag. The q quantile needs at least 1/(1-q) samples, so no p95 for fewer than 20. |
| Time | Times are UTC. Intervals are half-open, [start, end) (` + "`rollup.Interval`" + `), and an event is grouped by its own time. ` + "`rollup.Cover`" + ` marks the parts of a window with no observation, such as the time the app was closed; nothing is interpolated across them. Local time and zone are applied only where a time is displayed. A rate is always shown with its denominator and unit. |
| Recording coverage | Each successful diagnostics transaction marks one UTC minute at most once. The idle writer also checks in once per minute. The Overview table shows recorded minutes out of the minutes intersecting each displayed interval, including its partial edge minutes. A check-in does not prove uninterrupted collection or imply any running work. Missing samples and dropped events mark coverage partial. See [recording history upgrades](logging.md#recording-history-upgrades). |
`
