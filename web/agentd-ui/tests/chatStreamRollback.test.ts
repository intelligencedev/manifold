import fixture from "./fixtures/chat-events.json";
import { streamChatRunEvents, type ChatStreamEvent } from "@/api/chatStream";
import { describe, expect, it, vi } from "vitest";
import { createChatStoreState } from "@/stores/chatStoreState";
import { handleStreamEvent } from "@/stores/chatStreamEvents";
import {
  emitAssistantRollback,
  onAssistantRollback,
} from "@/lib/tts/supertonic/speechBus";

const streamId = "stream-1";
const sessionId = "session-1";
const assistantId = "assistant-1";

function makeStreamingState() {
  const state = createChatStoreState();
  state.setStreamingState(sessionId, {
    streamId,
    runId: "run-1",
    controller: undefined,
  } as never);
  state.setMessages(sessionId, [
    {
      id: assistantId,
      role: "assistant",
      content: "",
      createdAt: "2026-07-18T00:00:00.000Z",
      streaming: true,
    },
  ]);
  return state;
}

function feed(state: ReturnType<typeof createChatStoreState>, event: object) {
  handleStreamEvent(
    state,
    { invalidateQueries: () => {} },
    event as never,
    sessionId,
    assistantId,
    streamId,
  );
}

describe("delta_rollback stream event", () => {
  it("truncates the streamed assistant content by count", () => {
    const state = makeStreamingState();

    feed(state, { type: "delta", data: "too soon" });
    expect(state.messagesBySession.value[sessionId][0].content).toBe(
      "too soon",
    );

    feed(state, { type: "delta_rollback", count: "too soon".length });
    expect(state.messagesBySession.value[sessionId][0].content).toBe("");

    feed(state, { type: "delta", data: "accepted text" });
    expect(state.messagesBySession.value[sessionId][0].content).toBe(
      "accepted text",
    );
  });

  it("removes only the rejected text when it is not ASCII", () => {
    const state = makeStreamingState();
    feed(state, { type: "delta", data: "前の文。" });
    feed(state, { type: "delta", data: "日本語 👍" });

    // The server counts UTF-16 code units: 3 CJK + 1 space + 2 for the emoji.
    // A byte count (13) would also delete the earlier, accepted text.
    feed(state, { type: "delta_rollback", count: 6 });

    expect(state.messagesBySession.value[sessionId][0].content).toBe(
      "前の文。",
    );
  });

  it("ignores a rollback with a non-positive count", () => {
    const state = makeStreamingState();
    feed(state, { type: "delta", data: "keep me" });

    feed(state, { type: "delta_rollback", count: 0 });

    expect(state.messagesBySession.value[sessionId][0].content).toBe("keep me");
  });
});

describe("speechBus rollback", () => {
  it("delivers rollback notifications to listeners", () => {
    const received: Array<[string, string, number]> = [];
    const off = onAssistantRollback((s, a, chars) =>
      received.push([s, a, chars]),
    );

    emitAssistantRollback(sessionId, assistantId, 5);
    off();
    emitAssistantRollback(sessionId, assistantId, 9);

    expect(received).toEqual([[sessionId, assistantId, 5]]);
  });
});

it("decodes Go chat frames byte by byte and resumes after rollback", async () => {
  const state = makeStreamingState();
  const frames = fixture.map((event, index) => ({
    ...event,
    run_id: "run-1",
    session_id: sessionId,
    sequence: index + 2,
  }));
  const seen: ChatStreamEvent[] = [];
  const fetchImpl = vi.fn(async () => {
    const chunk = seen.length === 0 ? frames.slice(0, 4) : frames.slice(4);
    const bytes = new TextEncoder().encode(
      ": open\r\n\r\n" +
        chunk.map((frame) => "data: " + JSON.stringify(frame)).join("\r\n\r\n"),
    );
    return new Response(
      new ReadableStream<Uint8Array>({
        start(controller) {
          for (const byte of bytes) controller.enqueue(Uint8Array.of(byte));
          controller.close();
        },
      }),
      { headers: { "Content-Type": "text/event-stream" } },
    );
  });
  const options = {
    runId: "run-1",
    fetchImpl,
    onEvent(event: ChatStreamEvent) {
      seen.push(event);
      feed(state, event);
    },
  };
  await streamChatRunEvents(options);
  expect(state.messagesBySession.value[sessionId][0].content).toBe("東京 ");
  await streamChatRunEvents({
    ...options,
    after: Number(seen.at(-1)?.sequence),
  });
  expect(fetchImpl).toHaveBeenLastCalledWith(
    expect.stringContaining("/run-1/events?after=5"),
    expect.anything(),
  );
  expect(seen).toEqual(frames);
  expect(state.messagesBySession.value[sessionId][0].content).toBe("東京 ✓");
});

it("drops repeated and out-of-order deltas and rollbacks before presentation", () => {
  const state = makeStreamingState();
  feed(state, { type: "delta", sequence: 4, data: "abc" });
  feed(state, { type: "delta", sequence: 4, data: "abc" });
  feed(state, { type: "delta", sequence: 3, data: "stale" });
  feed(state, { type: "delta_rollback", sequence: 5, count: 1 });
  feed(state, { type: "delta_rollback", sequence: 5, count: 1 });
  expect(state.messagesBySession.value[sessionId][0].content).toBe("ab");
});
