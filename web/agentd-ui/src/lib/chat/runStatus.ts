import type {
  ChatMessage,
  ChatRunFailure,
  ChatRunPhase,
  ChatRunStatus,
} from "@/types/chat";

// What a run is doing between its visible outputs. The server reports model
// phases, recovery, pauses and reclaims as run_status events; tool execution
// and pending questions are read from the message itself.

/** No meaningful progress for this long is shown as a stall. */
export const RUN_STALL_AFTER_MS = 90_000;

const phases: ReadonlySet<string> = new Set<ChatRunPhase>([
  "waiting_provider",
  "reasoning",
  "generating_text",
  "generating_tool_arguments",
  "recovering_output_limit",
  "retrying",
  "resumed",
  "paused_sleep",
  "reclaimed",
  "recovery_exhausted",
]);

/** Phases in which the run is making no progress by design. */
const suspended: ReadonlySet<ChatRunPhase> = new Set<ChatRunPhase>([
  "paused_sleep",
  "reclaimed",
  "recovery_exhausted",
]);

type RunStatusFields = {
  phase?: string;
  try?: number;
  max_tries?: number;
  attempt?: number;
  interrupted?: number;
  strategy?: string;
  kind?: string;
  reason?: string;
  at?: string;
};

/** The status an event describes, or undefined for a phase this UI ignores. */
export function runStatusFromEvent(
  event: RunStatusFields,
  now = Date.now(),
): ChatRunStatus | undefined {
  const phase = (event.phase || "").trim();
  if (!phases.has(phase)) return undefined;
  const at = event.at ? Date.parse(event.at) : Number.NaN;
  const status: ChatRunStatus = {
    phase: phase as ChatRunPhase,
    at: Number.isFinite(at) ? at : now,
  };
  if (event.try) status.try = event.try;
  if (event.max_tries) status.maxTries = event.max_tries;
  if (event.attempt) status.attempt = event.attempt;
  if (event.interrupted) status.interrupted = event.interrupted;
  if (event.strategy) status.strategy = event.strategy;
  if (event.kind) status.kind = event.kind;
  if (event.reason) status.reason = event.reason;
  return status;
}

/** The typed cause of a failed run, when the server classified it. */
export function runFailureFromEvent(event: {
  code?: string;
  reason?: string;
  kind?: string;
  tries?: number;
}): ChatRunFailure | undefined {
  if (event.code !== "recovery_exhausted" && event.code !== "output_limit")
    return undefined;
  const failure: ChatRunFailure = { code: event.code };
  if (event.reason) failure.reason = event.reason;
  if (event.kind) failure.kind = event.kind;
  if (event.tries) failure.tries = event.tries;
  return failure;
}

function hasRunningTool(message: ChatMessage) {
  return (message.responseParts || []).some(
    (part) => part.type === "tool" && part.status === "running",
  );
}

function hasPendingInput(message: ChatMessage) {
  return (message.inputRequests || []).some(
    (request) => request.status === "pending",
  );
}

function tryOf(status: ChatRunStatus) {
  if (!status.try) return "";
  return status.maxTries
    ? ` (attempt ${status.try} of ${status.maxTries})`
    : ` (attempt ${status.try})`;
}

/** The state a streaming message shows, in the user's words. */
export function runStateLabel(message: ChatMessage): string {
  const status = message.runStatus;
  const phase = status?.phase;
  if (phase && status && suspended.has(phase)) {
    if (phase === "paused_sleep") return "Paused due to system sleep";
    if (phase === "reclaimed") return "Waiting to resume after an interruption";
    return "Recovery exhausted";
  }
  if (hasPendingInput(message)) return "Waiting for user input";
  if (hasRunningTool(message)) return "Executing tool";
  if (!status) return "Working";
  switch (status.phase) {
    case "waiting_provider":
      return "Waiting for provider";
    case "reasoning":
      return "Reasoning";
    case "generating_text":
      return "Generating response";
    case "generating_tool_arguments":
      return "Generating tool arguments";
    case "recovering_output_limit":
      return `Recovering from output limit${tryOf(status)}`;
    case "retrying":
      return `Retrying inference${tryOf(status)}`;
    case "resumed":
      return `Resuming after an interruption${tryOf(status)}`;
    default:
      return "Working";
  }
}

/** A short explanation of the current state for a tooltip. */
export function runStateDetail(message: ChatMessage): string {
  const status = message.runStatus;
  if (!status) return "";
  switch (status.phase) {
    case "paused_sleep":
      return "The computer went to sleep. The run continues from its last saved step after wake.";
    case "reclaimed":
      return "The run lost its worker and continues from its last saved step.";
    case "recovering_output_limit":
      return `The model ran out of output${limitKind(status.kind)}. Trying again with a different approach${strategyText(status.strategy)}.`;
    case "retrying":
      return "The provider connection failed. Sending the request again.";
    case "resumed":
      return "An earlier request for this step was interrupted before it finished.";
    default:
      return "";
  }
}

function limitKind(kind?: string) {
  switch (kind) {
    case "reasoning":
      return " while reasoning";
    case "tool_arguments":
      return " while writing a tool call";
    case "text":
      return " while writing its answer";
    default:
      return "";
  }
}

function strategyText(strategy?: string) {
  switch (strategy) {
    case "reduce_reasoning":
      return ": less reasoning";
    case "split_tool_calls":
      return ": smaller tool calls";
    case "continue_text":
      return ": continuing the partial answer";
    case "minimal_step":
      return ": one small step";
    case "concise":
      return ": a shorter reply";
    default:
      return "";
  }
}

/**
 * Milliseconds since the run last made meaningful progress, or 0 when it is
 * not expected to: finished, suspended, or waiting for the user or a tool.
 */
export function runStalledForMs(message: ChatMessage, now: number): number {
  if (!message.streaming || !message.lastProgressAt) return 0;
  const phase = message.runStatus?.phase;
  if (phase && suspended.has(phase)) return 0;
  if (hasPendingInput(message) || hasRunningTool(message)) return 0;
  const idle = now - message.lastProgressAt;
  return idle >= RUN_STALL_AFTER_MS ? idle : 0;
}

/** Whether the failure is one a different model or effort may avoid. */
export function suggestsOtherModel(message: ChatMessage): boolean {
  const failure = message.runFailure;
  if (!failure) return false;
  return failure.code === "output_limit" || failure.reason === "output_limit";
}

/** A whole-unit duration such as "2 min" for stall text. */
export function formatIdle(ms: number): string {
  const seconds = Math.floor(ms / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min`;
  return `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}
