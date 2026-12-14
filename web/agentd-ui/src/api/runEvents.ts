import { fetchDesktopStream } from "./desktopStream";
import { readFrames } from "./eventFrames";

type RunEvent = { run_id: string; sequence: number; type: string };
const terminal = new Set(["run_completed", "run_failed", "run_cancelled"]);

// Both services persist numbered events. The caller decides how to refresh
// after a transport error, and disposal must never signal a failed run.
export function subscribeRun<T extends RunEvent>(
  service: "warpp" | "codeqa",
  id: string,
  onEvent: (value: T) => void,
  onEnd: (complete: boolean) => void,
) {
  const abort = new AbortController();
  const { signal } = abort;
  let reader: ReadableStreamDefaultReader<Uint8Array> | undefined;
  let sequence = 0;
  function close() {
    if (signal.aborted) return;
    abort.abort();
    void reader?.cancel().catch(() => undefined);
  }
  function receive(value: unknown) {
    if (signal.aborted || !value || typeof value !== "object") return;
    const e = value as Partial<RunEvent>;
    if (
      e.run_id !== id ||
      typeof e.type !== "string" ||
      !e.type ||
      typeof e.sequence !== "number" ||
      !Number.isSafeInteger(e.sequence) ||
      e.sequence <= sequence
    )
      return;
    sequence = e.sequence;
    const done = terminal.has(e.type);
    if (done) close();
    onEvent(value as T);
    if (done) onEnd(true);
  }
  async function listen() {
    const path =
      "/api/" + service + "/runs/" + encodeURIComponent(id) + "/events";
    const response = await fetchDesktopStream(path, {
      signal,
      headers: { Accept: "text/event-stream" },
    });
    if (!response.ok || !response.body || signal.aborted) {
      await response.body?.cancel();
      return;
    }
    reader = response.body.getReader();
    try {
      await readFrames(reader, new TextDecoder(), receive);
    } finally {
      reader = undefined;
    }
  }
  function interrupted() {
    if (signal.aborted) return;
    close();
    onEnd(false);
  }
  void listen().then(interrupted, interrupted);
  return close;
}
