import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatStreamEvent } from "@/api/chatEvents";
import { createChatStoreState } from "@/stores/chatStoreState";
import { createChatStreamActions } from "@/stores/chatStreamActions";
import { onAssistantDelta } from "@/lib/tts/supertonic/speechBus";

// The reconnect loop and stream leases are exercised against a fake transport.
// The loop owns the sequence cursor; the store only sees what it delivers.

const api = vi.hoisted(() => ({
  cancelChatRun: vi.fn(async () => {}),
  resumeChatRun: vi.fn(),
  startChatRun: vi.fn(),
  streamChatRunEvents: vi.fn(),
}));

const timing = vi.hoisted(() => ({
  predicates: [] as Array<() => boolean>,
}));
vi.mock("@/composables/responseTiming", () => ({
  responseTiming: (_assistantId: string, current: () => boolean) => {
    timing.predicates.push(current);
    return () => undefined;
  },
}));

vi.mock("@/api/chat", () => ({
  cancelChatRun: api.cancelChatRun,
  generateChatSessionTitle: vi.fn(async () => ({ id: "s1", name: "Chat" })),
  resumeChatRun: api.resumeChatRun,
  startChatRun: api.startChatRun,
  streamAgentVisionRun: vi.fn(async () => {}),
  streamChatRunEvents: api.streamChatRunEvents,
}));

type StreamCall = {
  runId: string;
  after?: number;
  signal?: AbortSignal;
  onEvent: (event: ChatStreamEvent) => void;
};

function script(
  ...attempts: Array<(call: StreamCall) => Promise<void> | void>
) {
  for (const attempt of attempts) {
    api.streamChatRunEvents.mockImplementationOnce(async (call: StreamCall) =>
      attempt(call),
    );
  }
}

function newState(...sessionIds: string[]) {
  const state = createChatStoreState();
  state.sessions.value = sessionIds.map((id) => ({
    id,
    name: id,
    createdAt: "2026-12-16T10:00:00.000Z",
    updatedAt: "2026-12-16T10:00:00.000Z",
  }));
  state.activeSessionId.value = sessionIds[0];
  return state;
}

function newActions(state: ReturnType<typeof createChatStoreState>) {
  return createChatStreamActions(
    state,
    { invalidateQueries: () => undefined },
    {
      loadMessagesFromServer: vi.fn(async () => {}),
      deleteMessagesAfter: vi.fn(async () => {}),
    } as never,
  );
}

function assistants(
  state: ReturnType<typeof createChatStoreState>,
  sessionId: string,
) {
  return (state.messagesBySession.value[sessionId] || []).filter(
    (message) => message.role === "assistant",
  );
}

beforeEach(() => {
  api.cancelChatRun.mockClear();
  api.resumeChatRun.mockReset();
  api.startChatRun.mockReset();
  api.streamChatRunEvents.mockReset();
  api.resumeChatRun.mockResolvedValue({ run_id: "run-1", retried: false });
  let run = 0;
  api.startChatRun.mockImplementation(
    async (options: { sessionId: string }) => {
      run += 1;
      return { run_id: `run-${run}`, session_id: options.sessionId };
    },
  );
});

describe("reconnectRun without a store", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  async function follow(
    options: { initialAfterSequence?: number; current?: () => boolean } = {},
  ) {
    const { reconnectRun } = await import("@/api/chatReconnect");
    const controller = new AbortController();
    const delivered: ChatStreamEvent[] = [];
    const onRetry = vi.fn();
    const pending = reconnectRun({
      runId: "run-1",
      signal: controller.signal,
      current: options.current ?? (() => true),
      initialAfterSequence: options.initialAfterSequence,
      onEvent: (event) => delivered.push(event),
      onRetry,
    });
    return { pending, delivered, onRetry, controller };
  }

  it("delivers each sequence once across duplicate frames and replay", async () => {
    script(
      ({ onEvent }) => {
        onEvent({ type: "delta", data: "a", sequence: 1 });
        onEvent({ type: "delta", data: "a", sequence: 1 });
        onEvent({ type: "delta", data: "b", sequence: 2 });
        throw new TypeError("network error");
      },
      ({ after, onEvent }) => {
        expect(after).toBe(2);
        // A server that replays from an older point must not duplicate text.
        onEvent({ type: "delta", data: "a", sequence: 1 });
        onEvent({ type: "delta", data: "b", sequence: 2 });
        onEvent({ type: "final", data: "abc", sequence: 3 });
      },
    );
    const { pending, delivered, onRetry } = await follow();
    await vi.runAllTimersAsync();
    await expect(pending).resolves.toBe("done");
    expect(delivered.map((event) => event.sequence)).toEqual([1, 2, 3]);
    expect(onRetry).toHaveBeenNthCalledWith(1, 0);
    expect(onRetry).toHaveBeenNthCalledWith(2, 0);
  });

  it("starts after the presented sequence and skips past a retry boundary", async () => {
    api.resumeChatRun.mockResolvedValue({
      run_id: "run-1",
      retried: true,
      last_retry_sequence: 9,
    });
    script(
      ({ after }) => {
        expect(after).toBe(4);
        throw new Error("chat run events failed (503)");
      },
      ({ after, onEvent }) => {
        expect(after).toBe(9);
        onEvent({ type: "delta", data: "stale", sequence: 8 });
        onEvent({ type: "final", data: "fresh", sequence: 10 });
      },
    );
    const { pending, delivered, onRetry } = await follow({
      initialAfterSequence: 4,
    });
    await vi.runAllTimersAsync();
    await expect(pending).resolves.toBe("done");
    expect(delivered).toEqual([{ type: "final", data: "fresh", sequence: 10 }]);
    expect(onRetry).toHaveBeenLastCalledWith(9);
  });

  it("finishes on a final-only response without reconnecting", async () => {
    script(({ onEvent }) => {
      onEvent({ type: "final", data: "whole answer", sequence: 1 });
    });
    const { pending, delivered } = await follow();
    await expect(pending).resolves.toBe("done");
    expect(delivered).toHaveLength(1);
    expect(api.resumeChatRun).not.toHaveBeenCalled();
  });

  it("ends on a run error but retries a transport error", async () => {
    script(
      ({ onEvent }) => {
        // The transport reports a failed response as an error event, then
        // throws. That is an outage, not the run's outcome.
        onEvent({ type: "error", data: "chat run events failed (502)" });
        throw new Error("chat run events failed (502)");
      },
      ({ onEvent }) => {
        onEvent({ type: "error", data: "provider refused", sequence: 1 });
      },
    );
    const { pending, delivered } = await follow();
    await vi.runAllTimersAsync();
    await expect(pending).resolves.toBe("failed");
    expect(delivered).toHaveLength(2);
    expect(api.streamChatRunEvents).toHaveBeenCalledTimes(2);
  });

  it("keeps following when only a delegated agent fails", async () => {
    script(
      ({ onEvent }) => {
        onEvent({
          type: "agent_error",
          parent_call_id: "call-1",
          error: "child failed",
          sequence: 1,
        });
      },
      ({ onEvent }) => onEvent({ type: "final", data: "ok", sequence: 2 }),
    );
    const { pending } = await follow();
    await vi.runAllTimersAsync();
    await expect(pending).resolves.toBe("done");
  });

  it("advances the cursor past kinds it does not present", async () => {
    script(
      ({ onEvent }) => {
        onEvent({ type: "unrecognized", kind: "llm_request", sequence: 5 });
      },
      ({ after, onEvent }) => {
        expect(after).toBe(5);
        onEvent({ type: "final", data: "ok", sequence: 6 });
      },
    );
    const { pending } = await follow();
    await vi.runAllTimersAsync();
    await expect(pending).resolves.toBe("done");
  });

  it("an interrupt during backoff rejects without resuming", async () => {
    script(() => {
      throw new TypeError("network error");
    });
    const { pending, controller } = await follow();
    await vi.advanceTimersByTimeAsync(100);
    controller.abort(new DOMException("Interrupted", "AbortError"));
    await expect(pending).rejects.toMatchObject({ name: "AbortError" });
    expect(api.resumeChatRun).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("reports detached and delivers nothing once it stops being current", async () => {
    let current = true;
    script(({ onEvent }) => {
      current = false;
      onEvent({ type: "delta", data: "late", sequence: 1 });
    });
    const { pending, delivered } = await follow({ current: () => current });
    await expect(pending).resolves.toBe("detached");
    expect(delivered).toEqual([]);
  });
});

describe("stream leases", () => {
  it("fences callbacks and release to the newest lease of a session", () => {
    const state = newState("s1");
    const first = state.openStream("s1", { assistantId: "a1" });
    const seen: string[] = [];
    const late = first.guard((value: string) => seen.push(value));
    late("first");
    const second = state.openStream("s1", { assistantId: "a2" });
    late("stale");
    first.release();
    expect(seen).toEqual(["first"]);
    expect(first.current()).toBe(false);
    expect(second.current()).toBe(true);
    expect(state.streamingStateFor("s1")?.assistantId).toBe("a2");
    second.release();
    expect(state.isSessionStreaming("s1")).toBe(false);
  });

  it("an aborted lease is no longer current", () => {
    const state = newState("s1");
    const lease = state.openStream("s1", { assistantId: "a1" });
    state.streamingStateFor("s1")!.abortController.abort("interrupt");
    expect(lease.current()).toBe(false);
  });
});

describe("store wiring", () => {
  it("a stale stream never updates the assistant that replaced it", async () => {
    const state = newState("s1");
    const actions = newActions(state);
    let firstCall!: StreamCall;
    let releaseFirst!: () => void;
    script(
      (call) => {
        firstCall = call;
        call.onEvent({ type: "delta", data: "one", sequence: 1 });
        return new Promise<void>((resolve) => {
          releaseFirst = resolve;
        });
      },
      ({ onEvent }) => {
        onEvent({ type: "final", data: "two", sequence: 1 });
      },
    );
    const first = actions.sendPrompt("first");
    await vi.waitFor(() => expect(firstCall).toBeDefined());
    await actions.sendPrompt("second");
    // The old transport keeps talking after the user moved on.
    firstCall.onEvent({ type: "delta", data: " stale", sequence: 2 });
    firstCall.onEvent({ type: "final", data: "stale final", sequence: 3 });
    releaseFirst();
    await first;

    const [old, current] = assistants(state, "s1");
    expect(old.content).toBe("one");
    expect(old.error).toBe("Interrupted by user");
    expect(current.content).toBe("two");
    expect(current.error).toBeUndefined();
    expect(firstCall.signal?.aborted).toBe(true);
    expect(state.isSessionStreaming("s1")).toBe(false);
  });

  it("switching chats mid-stream keeps each run on its own conversation", async () => {
    const state = newState("s1", "s2");
    const actions = newActions(state);
    let firstCall!: StreamCall;
    let finishFirst!: () => void;
    script(
      (call) => {
        firstCall = call;
        return new Promise<void>((resolve) => {
          finishFirst = resolve;
        });
      },
      ({ onEvent }) => onEvent({ type: "final", data: "in s2", sequence: 1 }),
    );
    const first = actions.sendPrompt("in s1");
    await vi.waitFor(() => expect(firstCall).toBeDefined());
    state.activeSessionId.value = "s2";
    await actions.sendPrompt("in s2");
    firstCall.onEvent({ type: "delta", data: "s1 text", sequence: 1 });
    firstCall.onEvent({ type: "final", data: "s1 text", sequence: 2 });
    finishFirst();
    await first;

    expect(assistants(state, "s1").map((m) => m.content)).toEqual(["s1 text"]);
    expect(assistants(state, "s2").map((m) => m.content)).toEqual(["in s2"]);
    expect(state.isSessionStreaming("s1")).toBe(false);
    expect(state.isSessionStreaming("s2")).toBe(false);
  });

  it("presents and speaks a replayed delta once after an outage", async () => {
    vi.useFakeTimers();
    try {
      const state = newState("s1");
      const actions = newActions(state);
      const spoken: string[] = [];
      const off = onAssistantDelta((_session, _assistant, delta) =>
        spoken.push(delta),
      );
      script(
        ({ onEvent }) => {
          onEvent({ type: "delta", data: "Hel", sequence: 1 });
          throw new TypeError("network error");
        },
        ({ onEvent }) => {
          onEvent({ type: "delta", data: "Hel", sequence: 1 });
          onEvent({ type: "delta", data: "lo", sequence: 2 });
          onEvent({ type: "final", data: "Hello", sequence: 3 });
        },
      );
      const pending = actions.sendPrompt("greet");
      await vi.runAllTimersAsync();
      await pending;
      off();
      const [assistant] = assistants(state, "s1");
      expect(assistant.content).toBe("Hello");
      expect(assistant.streaming).toBe(false);
      expect(spoken).toEqual(["Hel", "lo"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("keeps an approval pending across a reconnect and cancels it on stop", async () => {
    vi.useFakeTimers();
    try {
      const state = newState("s1");
      const actions = newActions(state);
      let parked!: StreamCall;
      script(
        ({ onEvent }) => {
          onEvent({
            type: "input_request",
            request_id: "req-1",
            question: "Approve command execution: ls",
            choices: [{ id: "approve_once", label: "Approve once" }],
            sequence: 1,
          });
          throw new TypeError("network error");
        },
        (call) => {
          parked = call;
          call.onEvent({
            type: "input_request",
            request_id: "req-1",
            question: "Approve command execution: ls",
            sequence: 1,
          });
          return new Promise<void>((_resolve, reject) => {
            call.signal?.addEventListener("abort", () =>
              reject(new DOMException("aborted", "AbortError")),
            );
          });
        },
      );
      const pending = actions.sendPrompt("list files");
      await vi.advanceTimersByTimeAsync(600);
      expect(parked.after).toBe(1);
      let [assistant] = assistants(state, "s1");
      expect(assistant.inputRequests?.map((r) => [r.id, r.status])).toEqual([
        ["req-1", "pending"],
      ]);
      actions.stopStreaming("s1");
      await pending;
      [assistant] = assistants(state, "s1");
      expect(assistant.inputRequests?.[0].status).toBe("cancelled");
      expect(api.cancelChatRun).toHaveBeenCalledWith("run-1");
    } finally {
      vi.useRealTimers();
    }
  });

  it("an interrupt during backoff leaves the replacement run alone", async () => {
    vi.useFakeTimers();
    try {
      const state = newState("s1");
      const actions = newActions(state);
      script(
        () => {
          throw new TypeError("network error");
        },
        ({ onEvent }) =>
          onEvent({ type: "final", data: "second", sequence: 1 }),
      );
      const first = actions.sendPrompt("first");
      await vi.advanceTimersByTimeAsync(100);
      const second = actions.sendPrompt("second");
      await vi.runAllTimersAsync();
      await Promise.all([first, second]);
      expect(api.resumeChatRun).not.toHaveBeenCalled();
      expect(api.streamChatRunEvents).toHaveBeenCalledTimes(2);
      const [old, current] = assistants(state, "s1");
      expect(old.error).toBe("Interrupted by user");
      expect(current.content).toBe("second");
      expect(current.error).toBeUndefined();
    } finally {
      vi.useRealTimers();
    }
  });

  it("still measures a final-only reply after its stream is released", async () => {
    const state = newState("s1");
    const actions = newActions(state);
    timing.predicates.length = 0;
    script(({ onEvent }) => onEvent({ type: "final", data: "all at once" }));
    await actions.sendPrompt("one shot");
    const [visible] = timing.predicates;
    // Timing is checked a few frames later, after the lease was released.
    expect(state.isSessionStreaming("s1")).toBe(false);
    expect(visible()).toBe(true);
    state.openStream("s1", { assistantId: "newer" });
    expect(visible()).toBe(false);
  });
});
