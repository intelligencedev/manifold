import type { ChatStreamEvent } from "./chatStream";

import { frameData, readFrames } from "./eventFrames";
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
  return eventFrom(frameData(raw));
}
export function readEventStream(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  decoder: TextDecoder,
  onEvent: (event: ChatStreamEvent) => void,
) {
  return readFrames(reader, decoder, (value) => {
    const event = eventFrom(value);
    if (event) onEvent(event);
  });
}
