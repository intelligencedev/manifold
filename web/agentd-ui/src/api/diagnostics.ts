import { apiClient } from "./clientCore";

export const windows = ["1h", "24h", "7d", "30d"] as const;
export type HistoryWindow = (typeof windows)[number];

export interface Outcomes {
  ended: number;
  success: number;
  failed: number;
  timeout: number;
  cancelled: number;
}

export interface Latency {
  samples: number;
  medianSeconds: number | null;
  p95Seconds: number | null;
}

interface Counts {
  attempts: number;
  input: number;
  output: number;
  cached: number;
  reasoning: number;
}

export interface RecordingCoverage {
  sampled: number;
  minutes: number;
}

export interface Interval {
  coverage: RecordingCoverage;
  at: string;
  observed: boolean;
  runs: Outcomes;
  firstVisible: Latency;
}

export interface BrowserSummary extends Outcomes, Latency {
  driver: "chrome" | "managed" | "safari";
  action: string;
  partial: number;
  stale: number;
}

export interface AppActivity {
  starts: number;
  launches: Outcomes;
  startup: Latency;
  shows: number;
  hides: number;
  handoffs: number;
  trayFailures: number;
  sleeps: number;
  wakes: number;
  shutdownsStarted: number;
}

export interface HostSample {
  sampledAt: string;
  heapBytes: number;
  goroutines: number;
  lastGCPauseSeconds: number | null;
  residentBytes: number | null;
  profileFreeBytes: number | null;
}

export interface Snapshot {
  host?: HostSample | null;
  lifecycle?: AppActivity;
  estimates?: { currency: string; amount: number; priced: number }[];
  coverage: RecordingCoverage;
  activeRuns?: number | null;
  pendingInputs?: number | null;
  browser: BrowserSummary[] | null;
  browserGrants: number | null;
  asOf: string;
  start: string;
  requestedStart: string;
  resolutionSeconds: number;
  partial: boolean;
  persistent: boolean;
  degraded: boolean;
  dropped: number;
  queued: number;
  bytes: number;
  oldest?: string;
  latest?: string;
  runs: Outcomes;
  successRate: number | null;
  firstVisible: Latency;
  measured: Counts;
  estimated: Counts;
  missingUsage: number;
  /** Provider attempt outcomes. Absent from older hosts. */
  attempts?: Outcomes;
  providers: (Counts & { provider: string })[];
  tools: (Latency & Outcomes & { class: string })[];
  queue: { running: number; queued: number; waiting: number } | null;
  memory: { hits: number; searches: number; evolveErrors: number } | null;
  points: Interval[];
}

export interface DiagnosticEvent {
  state?: string;
  attempt?: number;
  level?: string;
  component?: string;
  resumed?: boolean;
  active_ms?: number;
  queue_wait_ms?: number;
  human_wait_ms?: number;
  interrupted_ms?: number;
  cached_tokens?: number;
  reasoning_tokens?: number;
  time: string;
  event_id: string;
  event: string;
  run_id?: string;
  outcome?: string;
  message: string;
  duration_ms?: number;
  provider?: string;
  provider_try?: number;
  tool_class?: string;
  browser_driver?: string;
  browser_action?: string;
  partial?: boolean;
  stale?: boolean;
  usage_state?: string;
  input_tokens?: number;
  output_tokens?: number;
  error_code?: string;
  recovery_action?: string;
  span_id?: string;
  parent_span_id?: string;
  call_id?: string;
  /** Frozen at record time from the rates then in effect. */
  estimated_cost?: number;
  cost_currency?: string;
  /** Estimated make-up of the request. Absent means no estimate was made. */
  request_estimates?: RequestEstimates;
}

export interface RequestEstimates {
  images: number;
  tool_schemas: number;
  tool_arguments: number;
  fresh_tool_results: number;
  replayed_tool_results: number;
  saved_tool_result_tokens: number;
}

export type Severity = "warn" | "error";

export type RunOutcome = "failed" | "timeout" | "cancelled" | "success";

export interface EventPage {
  events: DiagnosticEvent[];
  partial: boolean;
  next?: string;
}

export async function fetchOverview(
  window: HistoryWindow,
  signal: AbortSignal,
) {
  const { data } = await apiClient.get<Snapshot>("/diagnostics/overview", {
    params: { window },
    signal,
  });
  if (!Array.isArray(data?.points) || !data.runs)
    throw new Error("Snapshot unavailable");
  return data;
}

export async function fetchEvents(
  window: HistoryWindow,
  filters: {
    outcome?: RunOutcome;
    kind?: string;
    run?: string;
    level?: Severity;
    limit: number;
    cursor?: string;
  },
  signal: AbortSignal,
) {
  const { data } = await apiClient.get<EventPage>("/diagnostics/events", {
    params: { window, ...filters },
    signal,
  });
  if (!Array.isArray(data?.events)) throw new Error("History unavailable");
  return data;
}
