import {
  resumeChatRun,
  streamChatRunEvents,
  type ChatStreamEvent,
} from "./chat";
import { chatEventSequence } from "./chatEvents";

export function numericSequence(value: unknown) {
  const sequence = typeof value === "number" ? value : Number(value);
  return Number.isSafeInteger(sequence) && sequence > 0 ? sequence : 0;
}

const streamReconnectBackoffMs = [500, 1000, 2000, 4000, 8000, 15000, 30000];
// A stream that stayed open this long reached a healthy server, even if the run
// produced no events while it was connected.
const healthyStreamMs = 20000;
// How long to keep reaching for a run that has not finished. The old budget was
// six attempts, which a network drop of more than ~30s exhausted -- and because
// it only reset when new events arrived, a run parked on an approval prompt
// (which emits nothing) could never earn the budget back. Recovery is bounded
// by time offline instead, so an outage the run outlives is survivable.
const streamReconnectWindowMs = 5 * 60 * 1000;

type Connection = {
  runId: string;
  signal: AbortSignal;
  /** Highest sequence the caller has already presented. */
  initialAfterSequence?: number;
  /** False once another stream owns the conversation. Read-only. */
  current: () => boolean;
  onEvent: (event: ChatStreamEvent) => void;
  /** Called before a reattach (with the server's retry boundary, or 0). */
  onRetry: (sequence: number) => void;
};

/** How the attachment ended. "detached" means it stopped being current. */
export type RunOutcome = "done" | "failed" | "detached";

/**
 * Follows a durable run's events across dropped connections. The loop owns
 * the sequence cursor and decides from the events it delivered whether the run
 * reached a terminal outcome, so it never reads or writes presentation state.
 * Frames at or below the cursor (replays and duplicates) are not delivered.
 */
export async function reconnectRun(options: Connection): Promise<RunOutcome> {
  const { runId, signal, current, onRetry } = options;
  let cursor = numericSequence(options.initialAfterSequence);
  let outcome: Exclude<RunOutcome, "detached"> | undefined;
  const onEvent = (event: ChatStreamEvent) => {
    if (signal.aborted || !current()) return;
    const sequence = chatEventSequence(event);
    if (sequence > 0) {
      if (sequence <= cursor) return;
      cursor = sequence;
    }
    const terminal = terminalOutcome(event);
    if (terminal) outcome = terminal;
    options.onEvent(event);
  };
  let consecutiveFailures = 0;
  let offlineSince = 0;
  let needsAttach = false;
  let lastError: unknown;

  const noteHealthy = () => {
    consecutiveFailures = 0;
    offlineSince = 0;
  };
  const noteFailure = () => {
    if (!offlineSince) offlineSince = Date.now();
    consecutiveFailures += 1;
  };
  const recoveryWindowElapsed = () =>
    offlineSince > 0 && Date.now() - offlineSince >= streamReconnectWindowMs;

  while (current()) {
    signal.throwIfAborted();

    if (needsAttach) {
      const delay = reconnectDelay(consecutiveFailures);
      await sleep(delay, signal);
      if (!current()) return "detached";
      signal.throwIfAborted();
      try {
        const resumed = await resumeChatRun(runId, signal);
        if (!current()) return "detached";
        signal.throwIfAborted();
        const retrySequence = resumed.retried
          ? numericSequence(resumed.last_retry_sequence)
          : 0;
        cursor = Math.max(cursor, retrySequence);
        outcome = undefined;
        onRetry(retrySequence);
        needsAttach = false;
      } catch (error) {
        signal.throwIfAborted();
        if (isAbortError(error)) throw error;
        lastError = error;
        if (isFatalStreamError(error)) throw error;
        noteFailure();
        if (recoveryWindowElapsed()) throw error;
        continue;
      }
    }

    const beforeSequence = cursor;
    const connectedAt = Date.now();
    let threw = false;
    try {
      await streamChatRunEvents({
        runId,
        after: beforeSequence,
        signal,
        onEvent,
      });
      signal.throwIfAborted();
      if (!current()) return "detached";
      if (outcome) return outcome;
      lastError = new Error("Stream closed before run completed");
    } catch (error) {
      signal.throwIfAborted();
      if (isAbortError(error)) throw error;
      lastError = error;
      threw = true;
    }

    if (!current()) return "detached";
    // A run parked on an approval prompt emits no events for as long as the
    // user takes to answer, so new sequences alone cannot prove the connection
    // is healthy -- a connection that stayed open counts too. Without this the
    // retry budget only ever drains while a run waits for input, and the client
    // gives up exactly when the approval card is about to arrive.
    if (
      cursor > beforeSequence ||
      Date.now() - connectedAt >= healthyStreamMs
    ) {
      noteHealthy();
    }
    // The answer arrived before the connection failed: nothing to recover.
    if (threw && outcome === "done") return outcome;
    if (isFatalStreamError(lastError)) throw lastError;
    noteFailure();
    if (recoveryWindowElapsed()) throw lastError;
    needsAttach = true;
    onRetry(0);
  }
  return "detached";
}

// A run ends with its final answer or its error. A delegated agent's error
// (with a parent call) only ends that agent's thread.
function terminalOutcome(event: ChatStreamEvent) {
  if (event.type === "final") return "done" as const;
  if (event.type === "error") return "failed" as const;
  if (event.type === "agent_error" && !event.parent_call_id?.trim())
    return "failed" as const;
  return undefined;
}

// Errors worth giving up on immediately. Everything else -- a dropped
// connection, a timeout, a 5xx -- is treated as recoverable and retried until
// the recovery window elapses.
function isFatalStreamError(error: unknown) {
  if (isAbortError(error)) return true;
  const message = error instanceof Error ? error.message : String(error || "");
  const statusMatch = message.match(/\((\d{3})\)/);
  if (!statusMatch) {
    const lower = message.toLowerCase();
    return (
      lower.includes("unauthorized") ||
      lower.includes("forbidden") ||
      lower.includes("not found")
    );
  }
  const status = Number(statusMatch[1]);
  return !(status === 408 || status === 409 || status === 429 || status >= 500);
}

function reconnectDelay(failures: number) {
  const index = Math.max(
    0,
    Math.min(failures - 1, streamReconnectBackoffMs.length - 1),
  );
  return streamReconnectBackoffMs[index];
}

function sleep(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    if (signal.aborted) {
      reject(signal.reason);
      return;
    }
    const done = () => {
      window.clearTimeout(timeout);
      signal.removeEventListener("abort", onAbort);
      window.removeEventListener("online", onOnline);
    };
    const timeout = window.setTimeout(() => {
      done();
      resolve();
    }, ms);
    // Coming back online is the signal we are waiting for -- take it rather
    // than sitting out the rest of the backoff.
    const onOnline = () => {
      done();
      resolve();
    };
    const onAbort = () => {
      done();
      reject(signal.reason);
    };
    signal.addEventListener("abort", onAbort, { once: true });
    window.addEventListener("online", onOnline, { once: true });
  });
}

function isAbortError(error: unknown) {
  return error instanceof DOMException && error.name === "AbortError";
}
