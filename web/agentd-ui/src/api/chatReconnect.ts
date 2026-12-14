import {
  resumeChatRun,
  streamChatRunEvents,
  type ChatStreamEvent,
} from "./chat";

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
  initialAfterSequence?: number;
  current: () => boolean;
  message: () =>
    | { streaming?: boolean; error?: string; lastRunSequence?: number }
    | undefined;
  onEvent: (event: ChatStreamEvent) => void;
  onRetry: (sequence: number) => void;
};

export async function reconnectRun(options: Connection) {
  const { runId, signal, current, message, onRetry } = options;
  const sequence = () => numericSequence(message()?.lastRunSequence);
  const onEvent = (event: ChatStreamEvent) => {
    if (!signal.aborted && current()) options.onEvent(event);
  };
  let consecutiveFailures = 0;
  let offlineSince = 0;
  let nextAfterSequence = numericSequence(options.initialAfterSequence);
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
      if (!current()) return;
      signal.throwIfAborted();
      try {
        const resumed = await resumeChatRun(runId, signal);
        if (!current()) return;
        signal.throwIfAborted();
        const retrySequence = resumed.retried
          ? numericSequence(resumed.last_retry_sequence)
          : 0;
        nextAfterSequence = Math.max(
          nextAfterSequence,
          sequence(),
          retrySequence,
        );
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

    const beforeSequence = Math.max(nextAfterSequence, sequence());
    const connectedAt = Date.now();
    try {
      await streamChatRunEvents({
        runId,
        after: beforeSequence,
        signal,
        onEvent,
      });
      signal.throwIfAborted();
      if (!current() || !message()?.streaming) return;
      lastError = new Error("Stream closed before run completed");
    } catch (error) {
      signal.throwIfAborted();
      if (isAbortError(error)) throw error;
      lastError = error;
    }

    if (!current()) return;
    const currentMessage = message();
    const afterSequence = sequence();
    // A run parked on an approval prompt emits no events for as long as the
    // user takes to answer, so new sequences alone cannot prove the connection
    // is healthy -- a connection that stayed open counts too. Without this the
    // retry budget only ever drains while a run waits for input, and the client
    // gives up exactly when the approval card is about to arrive.
    if (
      afterSequence > beforeSequence ||
      Date.now() - connectedAt >= healthyStreamMs
    ) {
      noteHealthy();
    }
    const fatal = isFatalStreamError(lastError);
    if (!currentMessage?.streaming && !(currentMessage?.error && !fatal))
      return;

    if (fatal) throw lastError;
    noteFailure();
    if (recoveryWindowElapsed()) throw lastError;
    nextAfterSequence = Math.max(nextAfterSequence, afterSequence);
    needsAttach = true;
    onRetry(0);
  }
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
