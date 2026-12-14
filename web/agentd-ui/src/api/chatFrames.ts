import type { ChatStreamEvent } from "./chatStream";

// Media can be inline. Limit a single unterminated frame independently of
// the duration of the stream. Decode split code points only after assembly.
const frameLimit = 32 * 1024 * 1024;
const estimates = [
  "images",
  "tool_schemas",
  "tool_arguments",
  "fresh_tool_results",
  "replayed_tool_results",
  "saved_tool_result_tokens",
] as const;
function natural(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function eventFrom(value: unknown): ChatStreamEvent | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  if (typeof raw.type !== "string" || !raw.type || raw.type.length > 80)
    return null;
  if (raw.sequence !== undefined && !natural(raw.sequence)) return null;
  switch (raw.type) {
    case "delta":
    case "final":
      if (typeof raw.data !== "string") return null;
      break;
    case "delta_rollback":
      if (!natural(raw.count)) return null;
      break;
    case "run_started":
      if (typeof raw.run_id !== "string" || !raw.run_id.trim()) return null;
      break;
    case "context_metrics": {
      const input = raw.request_token_estimates;
      delete raw.request_token_estimates;
      if (input && typeof input === "object") {
        const accepted: NonNullable<
          ChatStreamEvent["request_token_estimates"]
        > = {};
        for (const field of estimates) {
          const count = (input as Record<string, unknown>)[field];
          if (natural(count)) accepted[field] = count;
        }
        if (Object.keys(accepted).length)
          raw.request_token_estimates = accepted;
      }
      break;
    }
  }
  // Keep extension fields and the sequence of future events so the durable
  // cursor can advance even if this UI has no presentation for them yet.
  return raw as unknown as ChatStreamEvent;
}

export function extractEventPayload(raw: string): ChatStreamEvent | null {
  const data = raw
    .split(/\r\n|\r|\n/)
    .filter((line) => line.startsWith("data:"))
    .map((line) => line.slice(5).replace(/^ /, ""))
    .join("\n");
  if (!data.trim()) return null;
  try {
    return eventFrom(JSON.parse(data));
  } catch {
    // Parser errors can contain fragments of prompts or binary content.
    return null;
  }
}

export async function readEventStream(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  decoder: TextDecoder,
  onEvent: (event: ChatStreamEvent) => void,
) {
  let bytes = new Uint8Array(4096);
  let used = 0;
  let prevCR = false;
  let empty = true;
  function flush() {
    if (!used) return;
    const payload = extractEventPayload(
      decoder.decode(bytes.subarray(0, used)),
    );
    used = 0;
    if (payload) onEvent(payload);
  }
  function append(byte: number) {
    if (used === frameLimit)
      throw new RangeError("Chat event exceeds the frame size limit");
    if (used === bytes.length) {
      const bigger = new Uint8Array(bytes.length * 2);
      bigger.set(bytes);
      bytes = bigger;
    }
    bytes[used++] = byte;
  }
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      for (const byte of value) {
        if (prevCR && byte === 10) {
          prevCR = false;
          continue;
        }
        prevCR = byte === 13;
        if (prevCR || byte === 10) {
          if (empty) flush();
          else append(10);
          empty = true;
        } else {
          empty = false;
          append(byte);
        }
      }
    }
    flush();
  } catch (error) {
    void reader.cancel().catch(() => undefined);
    throw error;
  } finally {
    reader.releaseLock();
  }
}
