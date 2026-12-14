import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { createChatStoreState } from "@/stores/chatStoreState";
import { createChatStreamActions } from "@/stores/chatStreamActions";
import type { ChatStreamEvent } from "@/api/chat";

const chatApiMocks = vi.hoisted(() => ({
  cancelChatRun: vi.fn(async () => {}),
  resumeChatRun: vi.fn(),
  startChatRun: vi.fn(),
  streamChatRunEvents: vi.fn(),
}));

vi.mock("@/api/chat", () => ({
  cancelChatRun: chatApiMocks.cancelChatRun,
  generateChatSessionTitle: vi.fn(async () => ({
    id: "session-1",
    name: "Session",
  })),
  resumeChatRun: chatApiMocks.resumeChatRun,
  startChatRun: chatApiMocks.startChatRun,
  streamAgentVisionRun: vi.fn(async () => {}),
  streamChatRunEvents: chatApiMocks.streamChatRunEvents,
}));

function newState() {
  const state = createChatStoreState();
  state.sessions.value = [
    {
      id: "session-1",
      name: "Session",
      createdAt: "2026-07-28T12:00:00.000Z",
      updatedAt: "2026-07-28T12:00:00.000Z",
    },
  ];
  state.activeSessionId.value = "session-1";
  return state;
}

const sessionActionsStub = {
  loadMessagesFromServer: vi.fn(async () => {}),
  deleteMessagesAfter: vi.fn(async () => {}),
} as never;

describe("chat stream outage recovery", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    chatApiMocks.resumeChatRun.mockReset();
    chatApiMocks.startChatRun.mockReset();
    chatApiMocks.streamChatRunEvents.mockReset();
    chatApiMocks.startChatRun.mockResolvedValue({
      run_id: "run-1",
      session_id: "session-1",
    });
    chatApiMocks.resumeChatRun.mockResolvedValue({
      run_id: "run-1",
      status: "waiting",
      retried: false,
      last_sequence: 0,
      last_retry_sequence: 0,
    });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // A run parked on an approval prompt emits no events, so reconnects cannot
  // earn back a budget that only resets on new events. The old six-attempt
  // budget was exhausted by roughly 30s offline, permanently abandoning a run
  // that was merely waiting for the user to approve a command.
  it("keeps reconnecting through an outage that outlasts the old retry budget", async () => {
    const state = newState();
    const actions = createChatStreamActions(
      state,
      { invalidateQueries: () => undefined },
      sessionActionsStub,
    );

    let attempts = 0;
    const deliverApproval = 12;
    chatApiMocks.streamChatRunEvents.mockImplementation(
      async (options: { onEvent: (event: ChatStreamEvent) => void }) => {
        attempts += 1;
        if (attempts < deliverApproval) {
          throw new Error("Failed to fetch");
        }
        options.onEvent({
          type: "input_request",
          request_id: "req-1",
          question: "Approve command execution: curl",
          choices: [{ id: "approve_once", label: "Approve once" }],
          sequence: 540,
        } as never);
        options.onEvent({ type: "final", data: "done", sequence: 541 });
      },
    );

    const pending = actions.sendPrompt("run a command");
    await vi.runAllTimersAsync();
    await pending;

    expect(attempts).toBeGreaterThanOrEqual(deliverApproval);
    const assistant = (state.messagesBySession.value["session-1"] || []).find(
      (message) => message.role === "assistant",
    );
    expect(assistant?.inputRequests?.map((r) => r.id)).toEqual(["req-1"]);
  });

  it("does not attach a stale run if ownership changes during backoff", async () => {
    const state = newState();
    const actions = createChatStreamActions(
      state,
      { invalidateQueries: () => undefined },
      sessionActionsStub,
    );
    chatApiMocks.streamChatRunEvents.mockRejectedValue(new Error("offline"));
    const pending = actions.sendPrompt("first");
    await vi.advanceTimersByTimeAsync(10);
    state.clearStreamingState("session-1");
    await vi.runAllTimersAsync();
    await pending;
    expect(chatApiMocks.resumeChatRun).not.toHaveBeenCalled();
    expect(chatApiMocks.streamChatRunEvents).toHaveBeenCalledOnce();
  });

  it("stopping while resume is pending aborts the request and ignores late success", async () => {
    const state = newState();
    const actions = createChatStreamActions(
      state,
      { invalidateQueries: () => undefined },
      sessionActionsStub,
    );
    chatApiMocks.streamChatRunEvents.mockRejectedValue(new Error("offline"));
    let finish!: (result: { retried: boolean }) => void;
    chatApiMocks.resumeChatRun.mockReturnValue(
      new Promise((resolve) => {
        finish = resolve;
      }),
    );
    const pending = actions.sendPrompt("first");
    await vi.advanceTimersByTimeAsync(520);
    const signal = state.streamingStateFor("session-1")!.abortController.signal;
    actions.stopStreaming();
    finish({ retried: false });
    await pending;
    expect(signal.aborted).toBe(true);
    expect(chatApiMocks.resumeChatRun).toHaveBeenCalledWith("run-1", signal);
    expect(chatApiMocks.streamChatRunEvents).toHaveBeenCalledOnce();
    expect(state.messagesBySession.value["session-1"]?.at(-1)?.streaming).toBe(
      false,
    );
  });

  it("preserves the abort reason and removes backoff listeners", async () => {
    const { reconnectRun } = await import("@/api/chatReconnect");
    const controller = new AbortController();
    chatApiMocks.streamChatRunEvents.mockRejectedValue(new Error("offline"));
    const pending = reconnectRun({
      runId: "run",
      signal: controller.signal,
      current: () => true,
      message: () => ({ streaming: true }),
      onRetry: vi.fn(),
      onEvent: vi.fn(),
    });
    await vi.advanceTimersByTimeAsync(10);
    const reason = new DOMException("Interrupted in realtime", "AbortError");
    controller.abort(reason);
    await expect(pending).rejects.toBe(reason);
    window.dispatchEvent(new Event("online"));
    await vi.runAllTimersAsync();
    expect(chatApiMocks.resumeChatRun).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });

  // Auth and routing failures are not worth retrying.
  it("gives up immediately on a fatal stream error", async () => {
    const state = newState();
    const actions = createChatStreamActions(
      state,
      { invalidateQueries: () => undefined },
      sessionActionsStub,
    );

    let attempts = 0;
    const failure = new Error("chat run events failed (401)");
    chatApiMocks.streamChatRunEvents.mockImplementation(async () => {
      attempts += 1;
      throw failure;
    });
    const warned = vi.spyOn(console, "warn").mockImplementation(() => {});

    const pending = actions.sendPrompt("run a command");
    await vi.runAllTimersAsync();
    await pending;

    expect(attempts).toBe(1);
    expect(warned).toHaveBeenCalledExactlyOnceWith("chat stream error");
    const assistant = (state.messagesBySession.value["session-1"] || []).find(
      (message) => message.role === "assistant",
    );
    expect(assistant?.error).toContain("401");
  });
});
