import { narrowChatEvent, type ChatStreamEvent } from "./chatEvents";
import { frameData, readFrames } from "./eventFrames";

export function extractEventPayload(raw: string): ChatStreamEvent | null {
  return narrowChatEvent(frameData(raw));
}

export function readEventStream(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  decoder: TextDecoder,
  onEvent: (event: ChatStreamEvent) => void,
) {
  return readFrames(reader, decoder, (value) => {
    const event = narrowChatEvent(value);
    if (event) onEvent(event);
  });
}
