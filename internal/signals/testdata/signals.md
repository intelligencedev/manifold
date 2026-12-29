# Signal contract, version 1

This file is written by `go test ./internal/signals -run TestCatalogDocument -update`.
Change `internal/signals`, then run that command. Do not edit the file by hand.

A producer reports typed events to a `signals.Recorder`. The quantities below are
derived from those events by `internal/observability/rollup`, which implements the
counting rules once. `internal/signals` imports the standard library only.

## Events

The fields of an event are all it can carry. There is no free text.

| Event | Go type | Fields |
|---|---|---|
| `app.launch.started` | `signals.LaunchStarted` | none |
| `app.launch.phase.ended` | `signals.LaunchPhaseEnded` | `Phase`, `Duration`, `Outcome`, `Error` |
| `app.launch.ended` | `signals.LaunchEnded` | `Duration`, `Outcome`, `Error` |
| `app.sleep.started` | `signals.SleepStarted` | none |
| `app.wake.observed` | `signals.WakeObserved` | `Duration` |
| `app.window.hidden` | `signals.WindowHidden` | none |
| `app.window.shown` | `signals.WindowShown` | none |
| `app.launch.forwarded` | `signals.LaunchForwarded` | none |
| `app.tray.unavailable` | `signals.TrayUnavailable` | none |
| `app.shutdown.started` | `signals.ShutdownStarted` | none |
| `setup.step.ended` | `signals.SetupStepEnded` | `Step`, `Duration`, `Outcome`, `Error`, `Retryable` |
| `run.started` | `signals.RunStarted` | none |
| `run.state.changed` | `signals.RunStateChanged` | `State` |
| `run.first_visible` | `signals.RunFirstVisible` | `Duration`, `Mode` |
| `run.ended` | `signals.RunEnded` | `Outcome`, `Error`, `Mode`, `Wall`, `Active`, `QueueWait`, `HumanWait`, `Resumed`, `Interrupted` |
| `run.interrupted` | `signals.RunInterrupted` | `Reason` |
| `provider.attempt.started` | `signals.AttemptStarted` | `Attempt.Call`, `Attempt.Try`, `Attempt.Provider`, `Attempt.Slot`, `Attempt.Billing`, `Attempt.DirectAPI`, `Attempt.Model`, `Attempt.Streamed` |
| `provider.attempt.first_content` | `signals.AttemptFirstContent` | `Attempt.Call`, `Attempt.Try`, `Attempt.Provider`, `Attempt.Slot`, `Attempt.Billing`, `Attempt.DirectAPI`, `Attempt.Model`, `Attempt.Streamed`, `Duration` |
| `provider.attempt.ended` | `signals.AttemptEnded` | `Attempt.Call`, `Attempt.Try`, `Attempt.Provider`, `Attempt.Slot`, `Attempt.Billing`, `Attempt.DirectAPI`, `Attempt.Model`, `Attempt.Streamed`, `Outcome`, `Error`, `Retryable`, `Duration`, `Usage.State`, `Usage.Input`, `Usage.Output`, `Usage.Cached`, `Usage.Reasoning`, `Composition.Estimated`, `Composition.Images`, `Composition.ToolSchemas`, `Composition.ToolArguments`, `Composition.FreshToolResults`, `Composition.ReplayedToolResults`, `Composition.SavedToolResults`, `Detail.Step`, `Detail.StepTry`, `Detail.VisibleChars`, `Detail.PendingToolCalls`, `Detail.ToolArgumentBytes`, `Detail.Terminal`, `Detail.Stop`, `Detail.Limit`, `Detail.Recovery`, `Detail.Idle` |
| `tool.ended` | `signals.ToolEnded` | `Class`, `Duration`, `Outcome`, `Error` |
| `browser.ended` | `signals.BrowserEnded` | `Driver`, `Action`, `Outcome`, `Duration`, `Partial`, `Stale` |

## Correlation

Identifiers travel in the context (`signals.WithCorrelation`) and are attached to
every event and log record. They are opaque, local to one installation and never a
metric dimension. Across a queue, a checkpoint or IPC use `Correlation.Carrier` and
`signals.FromCarrier`.

| Field | Log key | Meaning |
|---|---|---|
| `RunID` | `run_id` | One accepted root operation. Child agents, retries, reconnects and resumed checkpoints keep it. |
| `TaskID` | `task_id` | The unit of work inside the run that is executing now. |
| `Attempt` | `attempt` | The 1-based try of that unit. A provider request is identified by `Attempt.Call` and `Attempt.Try` on its events. |
| `Operation` | `operation` | `app.launch`, `setup.verify`, `chat` |
| `TraceID`, `SpanID`, `ParentSpanID` | `trace_id`, `span_id`, `parent_span_id` | Lowercase hexadecimal, 32, 16 and 16 characters. A resumed execution keeps the run and starts a new trace. |

## Quantities

| Name | Event | Unit | Aggregation | Dimensions | Retention | Privacy | Shown in | Producer | Recorded when | Rule |
|---|---|---|---|---|---|---|---|---|---|---|
| `app_launches_started_total` | `app.launch.started` | count | counter | none | rollup | aggregate | Overview > Diagnostics | desktop host and runtime start | process start, as soon as a recorder exists | One per process. Started minus ended is the number of interrupted launches. |
| `app_launches_ended_total` | `app.launch.ended` | count | counter | `outcome`, `error_code` | rollup | aggregate | Overview > Diagnostics; startup repair view | desktop host and runtime start | first interactive frame shown, or launch failed | One per process at most. |
| `app_window_hides_total` | `app.window.hidden` | count | counter | none | rollup | aggregate | Diagnostics | desktop host and runtime start | window hide issued after microphone shutdown | Count hides after the final activation check. |
| `app_window_shows_total` | `app.window.shown` | count | counter | none | rollup | aggregate | Diagnostics | desktop host and runtime start | initial show or explicit foreground activation | Count the first show and subsequent activations, including focus while already visible. |
| `app_launches_forwarded_total` | `app.launch.forwarded` | count | counter | none | rollup | aggregate | Diagnostics | desktop host and runtime start | second launch received by the running host | Count successful handoffs in the primary process. Never record launch arguments. |
| `app_tray_failures_total` | `app.tray.unavailable` | count | counter | none | rollup | aggregate | Diagnostics | desktop host and runtime start | first notification of tray failure | Count at most once per process, even for repeated warnings. |
| `app_shutdowns_started_total` | `app.shutdown.started` | count | counter | none | rollup | aggregate | Diagnostics | desktop host and runtime start | host begins releasing the main window | Count at most once per process. This does not assert that shutdown completed. |
| `run_interruptions_total` | `run.interrupted` | count | counter | `interrupt_reason` | rollup | aggregate | Diagnostics; run detail | chat run coordinator | a worker stops executing a run that has not ended | Count each lost claim, stopped worker and pause for system sleep once. The run stays active. |
| `app_sleep_started_total` | `app.sleep.started` | count | counter | none | rollup | aggregate | Diagnostics | desktop host and runtime start | system suspend notification | Count the first sleep notification until the system wakes. |
| `app_wakes_total` | `app.wake.observed` | count | counter | none | rollup | aggregate | Diagnostics | desktop host and runtime start | system resume notification | Count a wake even when the preceding sleep notification was missed. |
| `app_sleep_seconds` | `app.wake.observed` | seconds | histogram | none | rollup | aggregate | Diagnostics | desktop host and runtime start | system resume notification | Observe positive wall time between paired events. Exclude missing pairs and clock regressions. |
| `app_launch_seconds` | `app.launch.ended` | seconds | histogram | `outcome` | rollup | aggregate | Overview > Diagnostics | desktop host and runtime start | first interactive frame shown, or launch failed | Measured from process start on the Go monotonic clock. |
| `app_launch_phases_total` | `app.launch.phase.ended` | count | counter | `phase`, `outcome`, `error_code` | rollup | aggregate | startup repair view; Overview > Needs attention | desktop host and runtime start | a launch phase succeeds or fails | One per phase per launch. A phase that never ends was interrupted. |
| `app_launch_phase_seconds` | `app.launch.phase.ended` | seconds | histogram | `phase`, `outcome` | rollup | aggregate | Overview > Diagnostics | desktop host and runtime start | a launch phase succeeds or fails | Time in that phase alone. Phases are not summed into the launch time. |
| `setup_step_attempts_total` | `setup.step.ended` | count | counter | `step`, `outcome`, `error_code` | rollup | aggregate | onboarding; Settings > Models; Overview > Needs attention | onboarding and Settings | a try of a setup step ends | One per try. A repeated try is counted again. |
| `setup_step_seconds` | `setup.step.ended` | seconds | histogram | `step`, `outcome` | rollup | aggregate | onboarding; Settings > Models | onboarding and Settings | a try of a setup step ends | Time of one try. |
| `runs_started_total` | `run.started` | count | counter | `operation` | rollup | aggregate | Overview > Ended runs (context line) | chat run coordinator | a root operation is accepted | One per run id, counted at acceptance. Child agents, retries, reconnects and resumed checkpoints add nothing. |
| `runs_ended_total` | `run.ended` | count | counter | `operation`, `outcome`, `error_code`, `response_mode` | rollup | aggregate | Overview > Ended runs, Success rate, Run outcomes, Needs attention, Recent runs | chat run coordinator | the terminal transition of a run | One per run id, counted at finish time. Success rate is success / (success + failed + timeout); cancelled is shown apart; no rate when the denominator is zero. |
| `runs_resumed_total` | `run.ended` | count | counter | `operation` | rollup | aggregate | run detail; Overview > Diagnostics | chat run coordinator | the terminal transition of a run | Ended runs that continued after the process stopped or slept. Their durations are kept out of the latency histograms. |
| `runs_active` | `run.started` | count | gauge | `operation` | live | aggregate | Overview header; Overview > Ended runs (context line) | chat run coordinator | acceptance and terminal transition | Runs started and not ended, now. |
| `runs_waiting` | `run.state.changed` | count | gauge | `state` | live | aggregate | Overview > Needs attention; Overview > Queue and memory | chat run coordinator | a run starts waiting or starts executing | Active runs whose latest state is queued or waiting_human. |
| `run_wall_seconds` | `run.ended` | seconds | histogram | `operation`, `outcome` | rollup | aggregate | Overview > Recent runs; run detail | chat run coordinator | the terminal transition of a run | Acceptance to terminal transition, waits included, on one monotonic clock. |
| `run_active_seconds` | `run.ended` | seconds | histogram | `operation`, `outcome` | rollup | aggregate | run detail | chat run coordinator | the terminal transition of a run | Time a worker spent executing. Overlapping child work is counted once. |
| `run_queue_wait_seconds` | `run.ended` | seconds | histogram | `operation` | rollup | aggregate | run detail; Overview > Queue and memory | chat run coordinator | the terminal transition of a run | Time accepted and not yet executing. |
| `run_human_wait_seconds` | `run.ended` | seconds | histogram | `operation` | rollup | aggregate | run detail | chat run coordinator | the terminal transition of a run | Time waiting for an approval or other input. |
| `run_first_visible_seconds` | `run.first_visible` | seconds | histogram | `response_mode` | rollup | aggregate | Overview > Median first response, Response latency | embedded UI, over private IPC | first nonempty assistant text is rendered | Submit to first rendered text, both on the WebView clock, once per run. Streamed and nonstream are separate series; a tool-only run has none. |
| `browser_events_total` | `browser.ended` | count | counter | `browser_driver`, `browser_action`, `outcome` | rollup | aggregate | Overview > Browser activity | browser service | a browser action or permission decision ends | Count the terminal outcome once. Only executed actions contribute to tool totals. Report partial successes and stale failures as subsets. |
| `browser_activity_seconds` | `browser.ended` | seconds | histogram | `browser_driver`, `browser_action` | rollup | aggregate | Overview > Browser activity | browser service | a browser action or permission decision ends | Separate human review time from driver execution. Exclude checkpoint replay. |
| `tool_dispatches_total` | `tool.ended` | count | counter | `tool_class`, `outcome` | rollup | aggregate | Overview > Tool reliability | tool registry | after tool invocation | Count each dispatched tool once. Exclude wrapper fan-out, policy refusals and checkpoint replay. |
| `tool_dispatch_seconds` | `tool.ended` | seconds | histogram | `tool_class` | rollup | aggregate | Overview > Tool reliability | tool registry | after tool invocation | Measure dispatch through return or panic with a monotonic clock. |
| `provider_attempts_total` | `provider.attempt.ended` | count | counter | `provider`, `model_slot`, `outcome`, `error_code` | rollup | aggregate | Overview > Model usage; run detail (retry history) | provider clients | a provider request ends, on every return path | One per (call, try). An attempt error rate is not the run failure rate. |
| `provider_attempt_seconds` | `provider.attempt.ended` | seconds | histogram | `provider`, `model_slot`, `outcome` | rollup | aggregate | run detail | provider clients | a provider request ends, on every return path | Request sent to last byte or failure, on the Go monotonic clock. |
| `provider_first_content_seconds` | `provider.attempt.first_content` | seconds | histogram | `provider`, `model_slot` | rollup | aggregate | run detail; Overview > Response latency (provider series) | provider clients | the first content delta of a streamed request arrives | Request sent to first content delta on the Go clock, once per attempt. Never subtracted from or added to a WebView duration. |
| `provider_input_tokens_total` | `provider.attempt.ended` | tokens | counter | `provider`, `model_slot`, `usage_state` | rollup | aggregate | Overview > Tokens (measured only), Model usage | provider clients | a provider request ends, on every return path | Provider-reported input once per (call, try), failed and delegated attempts included. Measured and estimated are separate series. |
| `provider_output_tokens_total` | `provider.attempt.ended` | tokens | counter | `provider`, `model_slot`, `usage_state` | rollup | aggregate | Overview > Tokens (measured only), Model usage | provider clients | a provider request ends, on every return path | Provider-reported output once per (call, try), with the same separation. |
| `provider_cached_input_tokens_total` | `provider.attempt.ended` | tokens | counter | `provider`, `model_slot` | rollup | aggregate | Overview > Model usage (annotation); run detail | provider clients | a provider request ends, on every return path | Part of measured input that was read from a cache. An annotation: already inside the input total, never added to it. |
| `provider_reasoning_output_tokens_total` | `provider.attempt.ended` | tokens | counter | `provider`, `model_slot` | rollup | aggregate | Overview > Model usage (annotation); run detail | provider clients | a provider request ends, on every return path | Part of measured output spent on reasoning. An annotation: already inside the output total, never added to it. |
| `provider_usage_attempts_total` | `provider.attempt.ended` | count | counter | `provider`, `model_slot`, `usage_state`, `billing` | rollup | aggregate | Overview > Tokens (coverage line), Model usage (priced coverage) | provider clients | a provider request ends, on every return path | Attempts by where their usage came from. Unavailable is shown as missing, never as zero tokens. |
| `request_estimate_tokens` | `provider.attempt.ended` | tokens | record | `category` | detail | scoped | run detail > selected attempt | provider clients | a provider request ends, on every return path | Estimates for one attempt. Never summed into usage, never a basis for cost; saved_tool_result_tokens is never subtracted from a billed total. Missing is shown apart from zero. |
| `estimated_cost_currency` | derived | currency | derived | `provider`, `currency` | rollup | aggregate | Overview > Model usage (estimated spend and priced coverage) | local diagnostics | computed on query from measured usage and configured rates | Metered attempts with measured usage and an explicit rate in force at their time. Shown with priced coverage and the rate source. No total across currencies; a missing price is never free. |

## Aggregation, retention and privacy classes

| Class | Meaning |
|---|---|
| `counter` | Adds per event. Stored per interval and summed; never cumulative across launches. |
| `gauge` | The current value. Not summed over time. |
| `histogram` | Bucket counts with the bounds below, an overflow bucket, the sample count and the sum. Merged by adding buckets; a percentile is computed after merging. |
| `record` | Kept with one attempt. Never combined. |
| `derived` | Computed from other quantities by the stated rule. |
| `rollup` | Resets when the process starts. Kept as per-interval rollups in local diagnostics. |
| `live` | State of the running process. Unknown after a restart until durable state is reconciled, then shown as stale. |
| `detail` | Kept as a sanitized detail record for a shorter time. |
| `aggregate` | A number with bounded dimensions and no identifier. |
| `scoped` | A record joined by opaque local identifiers. An export remaps them. |

## Dimensions

Every dimension has a fixed set of values. Identifiers, model names, project names,
paths, URLs and free text are never dimensions.

| Dimension | Values |
|---|---|
| `operation` | `app.launch`, `setup.verify`, `chat` |
| `outcome` | `success`, `failed`, `timeout`, `cancelled` |
| `phase` | `settings`, `credential_store`, `local_database`, `migrations`, `minimal_ui`, `first_interactive_frame` |
| `step` | `connection`, `model_validation`, `commit`, `activation` |
| `state` | `queued`, `executing`, `waiting_human` |
| `response_mode` | `streamed`, `nonstream`, `tool_only` |
| `provider` | `openai`, `anthropic`, `google`, `local`, `other` |
| `model_slot` | `primary`, `summary`, `agent`, `memory`, `other` |
| `usage_state` | `measured`, `estimated`, `unavailable` |
| `billing` | `metered`, `subscription`, `local`, `unknown` |
| `category` | `images`, `tool_schemas`, `tool_arguments`, `fresh_tool_results`, `replayed_tool_results`, `saved_tool_result_tokens` |
| `interrupt_reason` | `lease_expired`, `worker_stopped`, `system_sleep` |
| `error_code` | `provider_timeout`, `provider_rate_limited`, `provider_auth`, `provider_unavailable`, `provider_rejected`, `model_not_found`, `context_overflow`, `output_limit`, `network_unreachable`, `settings_invalid`, `credential_missing`, `credential_store_unavailable`, `storage_unavailable`, `storage_busy`, `storage_corrupt`, `migration_failed`, `disk_full`, `log_unavailable`, `interrupted`, `internal`, `unknown` |
| `currency` | ISO 4217 codes of the configured rates |

## Error codes

An error is recorded as one of these codes and nothing else. Each code leads to one
fixed action in the app.

| `error_code` | `recovery_action` |
|---|---|
| `provider_timeout` | `open_model_settings` |
| `provider_rate_limited` | `wait_and_retry` |
| `provider_auth` | `open_provider_settings` |
| `provider_unavailable` | `retry` |
| `provider_rejected` | `open_model_settings` |
| `model_not_found` | `open_model_settings` |
| `context_overflow` | `start_new_chat` |
| `output_limit` | `open_model_settings` |
| `network_unreachable` | `check_network` |
| `settings_invalid` | `open_settings` |
| `credential_missing` | `open_provider_settings` |
| `credential_store_unavailable` | `open_storage_recovery` |
| `storage_unavailable` | `open_storage_recovery` |
| `storage_busy` | `retry` |
| `storage_corrupt` | `open_storage_recovery` |
| `migration_failed` | `open_storage_recovery` |
| `disk_full` | `free_disk_space` |
| `log_unavailable` | `open_diagnostics` |
| `interrupted` | `retry` |
| `internal` | `open_diagnostics` |
| `unknown` | `open_diagnostics` |

## Duration buckets

Upper bounds in seconds, shared by every histogram, plus one overflow bucket:

`0.005`, `0.01`, `0.025`, `0.05`, `0.1`, `0.25`, `0.5`, `0.75`, `1`, `1.5`, `2`, `3`, `5`, `7.5`, `10`, `15`, `20`, `30`, `45`, `60`, `90`, `120`, `180`, `300`, `600`, `1200`, `1800`, `3600`

## Counting rules

| Quantity | Rule as implemented |
|---|---|
| Run | One accepted root operation with a stable run id. Started is counted once at acceptance and ended once at the terminal transition (`rollup.Summary` keeps the first of each per run id). Child agents, retries, reconnects and resumed checkpoints carry the run id of their root and never record `run.started`. Active and waiting are gauges. |
| Completion | Outcomes are success, failed, timeout and cancelled, counted by finish time. Success rate = success / (success + failed + timeout) (`Summary.SuccessRate`); cancelled is shown apart; no rate when the denominator is zero. The run failure rate is not the provider attempt error rate. |
| Latency | Durations are measured with one monotonic clock in one process. Wall, active, queue wait and human wait are separate fields of `run.ended`. A resumed run sets `Resumed` and `Interrupted`; its durations are kept out of the histograms. Child spans are never summed into a run duration. |
| First visible response | `run.first_visible` is submit to first nonempty assistant text rendered, both read on the WebView clock. `provider.attempt.first_content` is request to first content delta on the Go clock. They are separate quantities and are never subtracted. Streamed and nonstream are separate series; tool-only runs are counted by `response_mode` and have no first visible response. |
| Usage | Provider-reported input and output are counted once per (call, try), failed and delegated attempts included. Cached and reasoning tokens are annotations already inside the totals. Measured, estimated and unavailable are separate; unavailable is missing, not zero. A replay or a repeated delivery adds nothing. |
| Request composition | The categories of `request_token_estimates` are kept as per-attempt estimates on `provider.attempt.ended`. They are never added to measured usage, `saved_tool_result_tokens` is never subtracted from a billed total, and no cost is derived from them. A missing estimate is shown apart from zero. |
| Cost | `rollup.EstimateCost` prices metered attempts with measured usage and an explicit rate (provider, model, currency, effective date, source). It reports priced coverage and the reason each other attempt is unpriced. Local, subscription, unmeasured and unpriced attempts have no cost, which is not the same as free. Amounts in different currencies are never added. |
| Distribution | `rollup.Histogram` stores bucket counts with explicit bounds and overflow, the sample count and the sum. Histograms merge by adding buckets and a percentile is computed over the merged counts; percentiles are never averaged. A quantile carries its sample size and an approximate flag. The q quantile needs at least 1/(1-q) samples, so no p95 for fewer than 20. |
| Time | Times are UTC. Intervals are half-open, [start, end) (`rollup.Interval`), and an event is grouped by its own time. `rollup.Cover` marks the parts of a window with no observation, such as the time the app was closed; nothing is interpolated across them. Local time and zone are applied only where a time is displayed. A rate is always shown with its denominator and unit. |
| Recording coverage | Each successful diagnostics transaction marks one UTC minute at most once. The idle writer also checks in once per minute. The Overview table shows recorded minutes out of the minutes intersecting each displayed interval, including its partial edge minutes. A check-in does not prove uninterrupted collection or imply any running work. Missing samples and dropped events mark coverage partial. See [recording history upgrades](logging.md#recording-history-upgrades). |
