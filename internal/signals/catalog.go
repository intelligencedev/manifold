package signals

import "slices"

// Unit is the unit of a catalog quantity. It is part of the quantity's name.
type Unit string

const (
	UnitCount    Unit = "count"
	UnitSeconds  Unit = "seconds"
	UnitTokens   Unit = "tokens"
	UnitCurrency Unit = "currency"
)

// Aggregation says how observations of a quantity are combined.
type Aggregation string

const (
	// AggCounter adds one or a reported amount per event. Counts are stored
	// per interval and summed; they are never cumulative across launches.
	AggCounter Aggregation = "counter"
	// AggGauge is the current value. It is not summed over time.
	AggGauge Aggregation = "gauge"
	// AggHistogram stores counts in the buckets of [DurationBuckets] plus an
	// overflow bucket, with the sample count and the sum. Histograms are
	// merged by adding buckets; a percentile is computed after merging.
	AggHistogram Aggregation = "histogram"
	// AggRecord is kept with one attempt and is never combined.
	AggRecord Aggregation = "record"
	// AggDerived is computed from other quantities by a stated rule.
	AggDerived Aggregation = "derived"
)

// Retention says what happens to a quantity over time.
type Retention string

const (
	// RetainRollup resets when the process starts and is kept as per-interval
	// rollups in local diagnostics.
	RetainRollup Retention = "rollup"
	// RetainLive is the state of the running process. It is unknown after a
	// restart until durable state is reconciled, and is then shown as stale.
	RetainLive Retention = "live"
	// RetainDetail is kept as a sanitized detail record for a shorter time.
	RetainDetail Retention = "detail"
)

// Privacy is the privacy class of a quantity.
type Privacy string

const (
	// PrivacyAggregate is a number with bounded dimensions and no identifier.
	PrivacyAggregate Privacy = "aggregate"
	// PrivacyScoped is a record joined by opaque local identifiers. An export
	// remaps those identifiers.
	PrivacyScoped Privacy = "scoped"
)

// Dimension is a bounded label of a quantity. Every dimension has a fixed
// set of values; identifiers, names, paths and free text are never
// dimensions.
type Dimension string

const (
	DimOperation     Dimension = "operation"
	DimOutcome       Dimension = "outcome"
	DimErrorCode     Dimension = "error_code"
	DimPhase         Dimension = "phase"
	DimStep          Dimension = "step"
	DimRunState      Dimension = "state"
	DimResponseMode  Dimension = "response_mode"
	DimBrowserDriver Dimension = "browser_driver"
	DimBrowserAction Dimension = "browser_action"
	DimToolClass     Dimension = "tool_class"
	DimProvider      Dimension = "provider"
	DimModelSlot     Dimension = "model_slot"
	DimUsageState    Dimension = "usage_state"
	DimBilling       Dimension = "billing"
	DimCategory      Dimension = "category"
	DimCurrency      Dimension = "currency"
	DimInterrupt     Dimension = "interrupt_reason"
)

// Request estimate categories. They are the keys of request_token_estimates
// in the chat stream.
const (
	CategoryImages              = "images"
	CategoryToolSchemas         = "tool_schemas"
	CategoryToolArguments       = "tool_arguments"
	CategoryFreshToolResults    = "fresh_tool_results"
	CategoryReplayedToolResults = "replayed_tool_results"
	CategorySavedToolResults    = "saved_tool_result_tokens"
)

// Values returns every value d can take, or nil when d is unknown. The
// currency dimension holds ISO 4217 codes from configured rates and is
// bounded by that configuration; it returns an empty, non-nil list.
func (d Dimension) Values() []string {
	switch d {
	case DimOperation:
		return stringsOf(operations)
	case DimOutcome:
		return stringsOf(outcomes)
	case DimErrorCode:
		return errorCodeValues()
	case DimPhase:
		return stringsOf(launchPhases)
	case DimStep:
		return stringsOf(setupSteps)
	case DimRunState:
		return stringsOf(runStates)
	case DimResponseMode:
		return stringsOf(responseModes)
	case DimBrowserDriver:
		return stringsOf(browserDrivers)
	case DimBrowserAction:
		return stringsOf(browserActions)
	case DimToolClass:
		return stringsOf(toolClasses)
	case DimProvider:
		return stringsOf(providerFamilies)
	case DimModelSlot:
		return stringsOf(modelSlots)
	case DimUsageState:
		return stringsOf(usageStates)
	case DimBilling:
		return stringsOf(billings)
	case DimCategory:
		return []string{
			CategoryImages, CategoryToolSchemas, CategoryToolArguments,
			CategoryFreshToolResults, CategoryReplayedToolResults, CategorySavedToolResults,
		}
	case DimInterrupt:
		return stringsOf(interruptReasons)
	case DimCurrency:
		return []string{}
	}
	return nil
}

// Signal is one row of the catalog: a quantity that may be derived from an
// event, and everything a consumer needs to show it correctly.
type Signal struct {
	// Name is the stable name. It ends in its unit.
	Name string
	// Event is the event the quantity is read from; empty for a derived one.
	Event Name
	// Producer is the boundary that records the event.
	Producer string
	// Point is the lifecycle point at which it is recorded.
	Point       string
	Unit        Unit
	Aggregation Aggregation
	Dimensions  []Dimension
	Retention   Retention
	Privacy     Privacy
	// Consumer is the place in the app that shows the quantity.
	Consumer string
	// Rule is the counting rule in one or two sentences.
	Rule string
}

// durationBuckets are the upper bounds, in seconds, of every duration
// histogram. Observations above the last bound go to the overflow bucket.
var durationBuckets = []float64{
	0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 5, 7.5, 10,
	15, 20, 30, 45, 60, 90, 120, 180, 300, 600, 1200, 1800, 3600,
}

// DurationBuckets returns the upper bounds, in seconds, shared by every
// duration histogram in the catalog. One layout keeps all of them mergeable.
// Changing it raises [SchemaVersion].
func DurationBuckets() []float64 { return slices.Clone(durationBuckets) }

var names = []Name{
	NameLaunchStarted, NameLaunchPhaseEnded, NameLaunchEnded, NameSleepStarted, NameWakeObserved,
	NameWindowHidden, NameWindowShown, NameLaunchForwarded, NameTrayUnavailable, NameShutdownStarted,
	NameSetupStepEnded,
	NameRunStarted, NameRunStateChanged, NameRunFirstVisible, NameRunEnded, NameRunInterrupted,
	NameAttemptStarted, NameAttemptFirstContent, NameAttemptEnded, NameToolEnded, NameBrowserEnded,
}

// Names returns the name of every event, in lifecycle order.
func Names() []Name { return slices.Clone(names) }

// Catalog returns every quantity of this schema version, in a stable order.
func Catalog() []Signal {
	out := slices.Clone(catalog)
	for i := range out {
		out[i].Dimensions = slices.Clone(out[i].Dimensions)
	}
	return out
}

const (
	producerHost     = "desktop host and runtime start"
	producerSetup    = "onboarding and Settings"
	producerChat     = "chat run coordinator"
	producerUI       = "embedded UI, over private IPC"
	producerProvider = "provider clients"
	producerLocal    = "local diagnostics"
)

var catalog = []Signal{
	{
		Name: "app_launches_started_total", Event: NameLaunchStarted,
		Producer: producerHost, Point: "process start, as soon as a recorder exists",
		Unit: UnitCount, Aggregation: AggCounter,
		Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Diagnostics",
		Rule:     "One per process. Started minus ended is the number of interrupted launches.",
	},
	{
		Name: "app_launches_ended_total", Event: NameLaunchEnded,
		Producer: producerHost, Point: "first interactive frame shown, or launch failed",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimOutcome, DimErrorCode},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Diagnostics; startup repair view",
		Rule:     "One per process at most.",
	},
	{
		Name: "app_window_hides_total", Event: NameWindowHidden,
		Producer: producerHost, Point: "window hide issued after microphone shutdown",
		Unit: UnitCount, Aggregation: AggCounter, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Count hides after the final activation check.",
	}, {
		Name: "app_window_shows_total", Event: NameWindowShown,
		Producer: producerHost, Point: "initial show or explicit foreground activation",
		Unit: UnitCount, Aggregation: AggCounter, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Count the first show and subsequent activations, including focus while already visible.",
	}, {
		Name: "app_launches_forwarded_total", Event: NameLaunchForwarded,
		Producer: producerHost, Point: "second launch received by the running host",
		Unit: UnitCount, Aggregation: AggCounter, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Count successful handoffs in the primary process. Never record launch arguments.",
	}, {
		Name: "app_tray_failures_total", Event: NameTrayUnavailable,
		Producer: producerHost, Point: "first notification of tray failure",
		Unit: UnitCount, Aggregation: AggCounter, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Count at most once per process, even for repeated warnings.",
	}, {
		Name: "app_shutdowns_started_total", Event: NameShutdownStarted,
		Producer: producerHost, Point: "host begins releasing the main window",
		Unit: UnitCount, Aggregation: AggCounter, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Count at most once per process. This does not assert that shutdown completed.",
	}, {
		Name: "run_interruptions_total", Event: NameRunInterrupted,
		Producer: producerChat, Point: "a worker stops executing a run that has not ended",
		Unit: UnitCount, Aggregation: AggCounter, Dimensions: []Dimension{DimInterrupt},
		Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics; run detail",
		Rule:     "Count each lost claim, stopped worker and pause for system sleep once. The run stays active.",
	}, {
		Name: "app_sleep_started_total", Event: NameSleepStarted,
		Producer: producerHost, Point: "system suspend notification",
		Unit: UnitCount, Aggregation: AggCounter, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Count the first sleep notification until the system wakes.",
	}, {
		Name: "app_wakes_total", Event: NameWakeObserved,
		Producer: producerHost, Point: "system resume notification",
		Unit: UnitCount, Aggregation: AggCounter, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Count a wake even when the preceding sleep notification was missed.",
	}, {
		Name: "app_sleep_seconds", Event: NameWakeObserved,
		Producer: producerHost, Point: "system resume notification",
		Unit: UnitSeconds, Aggregation: AggHistogram, Retention: RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Diagnostics", Rule: "Observe positive wall time between paired events. Exclude missing pairs and clock regressions.",
	}, {
		Name: "app_launch_seconds", Event: NameLaunchEnded,
		Producer: producerHost, Point: "first interactive frame shown, or launch failed",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimOutcome},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Diagnostics",
		Rule:     "Measured from process start on the Go monotonic clock.",
	},
	{
		Name: "app_launch_phases_total", Event: NameLaunchPhaseEnded,
		Producer: producerHost, Point: "a launch phase succeeds or fails",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimPhase, DimOutcome, DimErrorCode},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "startup repair view; Overview > Needs attention",
		Rule:     "One per phase per launch. A phase that never ends was interrupted.",
	},
	{
		Name: "app_launch_phase_seconds", Event: NameLaunchPhaseEnded,
		Producer: producerHost, Point: "a launch phase succeeds or fails",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimPhase, DimOutcome},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Diagnostics",
		Rule:     "Time in that phase alone. Phases are not summed into the launch time.",
	},
	{
		Name: "setup_step_attempts_total", Event: NameSetupStepEnded,
		Producer: producerSetup, Point: "a try of a setup step ends",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimStep, DimOutcome, DimErrorCode},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "onboarding; Settings > Models; Overview > Needs attention",
		Rule:     "One per try. A repeated try is counted again.",
	},
	{
		Name: "setup_step_seconds", Event: NameSetupStepEnded,
		Producer: producerSetup, Point: "a try of a setup step ends",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimStep, DimOutcome},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "onboarding; Settings > Models",
		Rule:     "Time of one try.",
	},
	{
		Name: "runs_started_total", Event: NameRunStarted,
		Producer: producerChat, Point: "a root operation is accepted",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimOperation},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Ended runs (context line)",
		Rule:     "One per run id, counted at acceptance. Child agents, retries, reconnects and resumed checkpoints add nothing.",
	},
	{
		Name: "runs_ended_total", Event: NameRunEnded,
		Producer: producerChat, Point: "the terminal transition of a run",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimOperation, DimOutcome, DimErrorCode, DimResponseMode},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Ended runs, Success rate, Run outcomes, Needs attention, Recent runs",
		Rule:     "One per run id, counted at finish time. Success rate is success / (success + failed + timeout); cancelled is shown apart; no rate when the denominator is zero.",
	},
	{
		Name: "runs_resumed_total", Event: NameRunEnded,
		Producer: producerChat, Point: "the terminal transition of a run",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimOperation},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "run detail; Overview > Diagnostics",
		Rule:     "Ended runs that continued after the process stopped or slept. Their durations are kept out of the latency histograms.",
	},
	{
		Name: "runs_active", Event: NameRunStarted,
		Producer: producerChat, Point: "acceptance and terminal transition",
		Unit: UnitCount, Aggregation: AggGauge,
		Dimensions: []Dimension{DimOperation},
		Retention:  RetainLive, Privacy: PrivacyAggregate,
		Consumer: "Overview header; Overview > Ended runs (context line)",
		Rule:     "Runs started and not ended, now.",
	},
	{
		Name: "runs_waiting", Event: NameRunStateChanged,
		Producer: producerChat, Point: "a run starts waiting or starts executing",
		Unit: UnitCount, Aggregation: AggGauge,
		Dimensions: []Dimension{DimRunState},
		Retention:  RetainLive, Privacy: PrivacyAggregate,
		Consumer: "Overview > Needs attention; Overview > Queue and memory",
		Rule:     "Active runs whose latest state is queued or waiting_human.",
	},
	{
		Name: "run_wall_seconds", Event: NameRunEnded,
		Producer: producerChat, Point: "the terminal transition of a run",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimOperation, DimOutcome},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Recent runs; run detail",
		Rule:     "Acceptance to terminal transition, waits included, on one monotonic clock.",
	},
	{
		Name: "run_active_seconds", Event: NameRunEnded,
		Producer: producerChat, Point: "the terminal transition of a run",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimOperation, DimOutcome},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "run detail",
		Rule:     "Time a worker spent executing. Overlapping child work is counted once.",
	},
	{
		Name: "run_queue_wait_seconds", Event: NameRunEnded,
		Producer: producerChat, Point: "the terminal transition of a run",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimOperation},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "run detail; Overview > Queue and memory",
		Rule:     "Time accepted and not yet executing.",
	},
	{
		Name: "run_human_wait_seconds", Event: NameRunEnded,
		Producer: producerChat, Point: "the terminal transition of a run",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimOperation},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "run detail",
		Rule:     "Time waiting for an approval or other input.",
	},
	{
		Name: "run_first_visible_seconds", Event: NameRunFirstVisible,
		Producer: producerUI, Point: "first nonempty assistant text is rendered",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimResponseMode},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Median first response, Response latency",
		Rule:     "Submit to first rendered text, both on the WebView clock, once per run. Streamed and nonstream are separate series; a tool-only run has none.",
	},
	{
		Name: "browser_events_total", Event: NameBrowserEnded,
		Producer: "browser service", Point: "a browser action or permission decision ends",
		Unit: UnitCount, Aggregation: AggCounter, Dimensions: []Dimension{DimBrowserDriver, DimBrowserAction, DimOutcome},
		Retention: RetainRollup, Privacy: PrivacyAggregate, Consumer: "Overview > Browser activity",
		Rule: "Count the terminal outcome once. Only executed actions contribute to tool totals. Report partial successes and stale failures as subsets.",
	}, {
		Name: "browser_activity_seconds", Event: NameBrowserEnded,
		Producer: "browser service", Point: "a browser action or permission decision ends",
		Unit: UnitSeconds, Aggregation: AggHistogram, Dimensions: []Dimension{DimBrowserDriver, DimBrowserAction},
		Retention: RetainRollup, Privacy: PrivacyAggregate, Consumer: "Overview > Browser activity",
		Rule: "Separate human review time from driver execution. Exclude checkpoint replay.",
	}, {
		Name: "tool_dispatches_total", Event: NameToolEnded,
		Producer: "tool registry", Point: "after tool invocation",
		Unit: UnitCount, Aggregation: AggCounter, Dimensions: []Dimension{DimToolClass, DimOutcome},
		Retention: RetainRollup, Privacy: PrivacyAggregate, Consumer: "Overview > Tool reliability",
		Rule: "Count each dispatched tool once. Exclude wrapper fan-out, policy refusals and checkpoint replay.",
	}, {
		Name: "tool_dispatch_seconds", Event: NameToolEnded,
		Producer: "tool registry", Point: "after tool invocation",
		Unit: UnitSeconds, Aggregation: AggHistogram, Dimensions: []Dimension{DimToolClass},
		Retention: RetainRollup, Privacy: PrivacyAggregate, Consumer: "Overview > Tool reliability",
		Rule: "Measure dispatch through return or panic with a monotonic clock.",
	}, {
		Name: "provider_attempts_total", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimProvider, DimModelSlot, DimOutcome, DimErrorCode},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Model usage; run detail (retry history)",
		Rule:     "One per (call, try). An attempt error rate is not the run failure rate.",
	},
	{
		Name: "provider_attempt_seconds", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimProvider, DimModelSlot, DimOutcome},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "run detail",
		Rule:     "Request sent to last byte or failure, on the Go monotonic clock.",
	},
	{
		Name: "provider_first_content_seconds", Event: NameAttemptFirstContent,
		Producer: producerProvider, Point: "the first content delta of a streamed request arrives",
		Unit: UnitSeconds, Aggregation: AggHistogram,
		Dimensions: []Dimension{DimProvider, DimModelSlot},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "run detail; Overview > Response latency (provider series)",
		Rule:     "Request sent to first content delta on the Go clock, once per attempt. Never subtracted from or added to a WebView duration.",
	},
	{
		Name: "provider_input_tokens_total", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitTokens, Aggregation: AggCounter,
		Dimensions: []Dimension{DimProvider, DimModelSlot, DimUsageState},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Tokens (measured only), Model usage",
		Rule:     "Provider-reported input once per (call, try), failed and delegated attempts included. Measured and estimated are separate series.",
	},
	{
		Name: "provider_output_tokens_total", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitTokens, Aggregation: AggCounter,
		Dimensions: []Dimension{DimProvider, DimModelSlot, DimUsageState},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Tokens (measured only), Model usage",
		Rule:     "Provider-reported output once per (call, try), with the same separation.",
	},
	{
		Name: "provider_cached_input_tokens_total", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitTokens, Aggregation: AggCounter,
		Dimensions: []Dimension{DimProvider, DimModelSlot},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Model usage (annotation); run detail",
		Rule:     "Part of measured input that was read from a cache. An annotation: already inside the input total, never added to it.",
	},
	{
		Name: "provider_reasoning_output_tokens_total", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitTokens, Aggregation: AggCounter,
		Dimensions: []Dimension{DimProvider, DimModelSlot},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Model usage (annotation); run detail",
		Rule:     "Part of measured output spent on reasoning. An annotation: already inside the output total, never added to it.",
	},
	{
		Name: "provider_usage_attempts_total", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitCount, Aggregation: AggCounter,
		Dimensions: []Dimension{DimProvider, DimModelSlot, DimUsageState, DimBilling},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Tokens (coverage line), Model usage (priced coverage)",
		Rule:     "Attempts by where their usage came from. Unavailable is shown as missing, never as zero tokens.",
	},
	{
		Name: "request_estimate_tokens", Event: NameAttemptEnded,
		Producer: producerProvider, Point: "a provider request ends, on every return path",
		Unit: UnitTokens, Aggregation: AggRecord,
		Dimensions: []Dimension{DimCategory},
		Retention:  RetainDetail, Privacy: PrivacyScoped,
		Consumer: "run detail > selected attempt",
		Rule:     "Estimates for one attempt. Never summed into usage, never a basis for cost; saved_tool_result_tokens is never subtracted from a billed total. Missing is shown apart from zero.",
	},
	{
		Name:     "estimated_cost_currency",
		Producer: producerLocal, Point: "computed on query from measured usage and configured rates",
		Unit: UnitCurrency, Aggregation: AggDerived,
		Dimensions: []Dimension{DimProvider, DimCurrency},
		Retention:  RetainRollup, Privacy: PrivacyAggregate,
		Consumer: "Overview > Model usage (estimated spend and priced coverage)",
		Rule:     "Metered attempts with measured usage and an explicit rate in force at their time. Shown with priced coverage and the rate source. No total across currencies; a missing price is never free.",
	},
}
