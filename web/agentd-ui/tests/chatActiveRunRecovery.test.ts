import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ChatStreamEvent } from "@/api/chat";
import { createChatSessionActions } from "@/stores/chatSessionActions";
import { createChatStoreState } from "@/stores/chatStoreState";

const chatApiMocks = vi.hoisted(() => ({
  fetchChatActivities: vi.fn(async () => []),
  fetchChatMessages: vi.fn(),
  listActiveChatRuns: vi.fn(),
  streamChatRunEvents: vi.fn(),
}));

vi.mock("@/api/chat", () => chatApiMocks);
vi.mock("@/lib/desktopNotifications", () => ({
  notifyDesktopApprovalRequested: vi.fn(async () => {}),
}));

const sessionId = "session-1";

function newState() {
  const state = createChatStoreState();
  state.sessions.value = [
    {
      id: sessionId,
      name: "Session",
      createdAt: "2026-12-16T00:06:31.000Z",
      updatedAt: "2026-12-16T00:06:31.000Z",
    },
  ];
  state.activeSessionId.value = sessionId;
  return state;
}

const approvalRequest: ChatStreamEvent = {
  type: "input_request",
  sequence: 46,
  run_id: "run-1",
  request_id: "request-1",
  question: "Approve command execution: touch /tmp/probe",
  choices: [
    { id: "approve_once", label: "Approve once" },
    { id: "deny", label: "Deny" },
  ],
};

async function flush() {
  for (let i = 0; i < 10; i++) await Promise.resolve();
}

describe("active chat run recovery", () => {
  beforeEach(() => {
    chatApiMocks.fetchChatMessages.mockReset();
    chatApiMocks.listActiveChatRuns.mockReset();
    chatApiMocks.streamChatRunEvents.mockReset();
    chatApiMocks.fetchChatMessages.mockResolvedValue([
      {
        id: "user-1",
        role: "user",
        content: "touch /tmp/probe",
        createdAt: "2026-12-16T00:06:31.000Z",
      },
    ]);
  });

  // After a restart the reply exists only as run events. Seeding the
  // placeholder with the run's last sequence made every replayed event look
  // already shown, so the approval prompt never came back and the reply sat
  // empty and "streaming" for good.
  it("replays a waiting run from the start and restores its approval prompt", async () => {
    chatApiMocks.listActiveChatRuns.mockResolvedValue([
      {
        run_id: "run-1",
        status: "waiting",
        assistant_message_id: "assistant-1",
        last_sequence: 46,
        last_retry_sequence: 0,
      },
    ]);
    let replayedAfter = -1;
    chatApiMocks.streamChatRunEvents.mockImplementation(
      async (options: {
        after?: number;
        onEvent: (event: ChatStreamEvent) => void;
      }) => {
        replayedAfter = options.after ?? 0;
        options.onEvent({ type: "run_started", sequence: 1, run_id: "run-1" });
        options.onEvent(approvalRequest);
      },
    );
    const state = newState();
    const actions = createChatSessionActions(state);

    await actions.loadMessagesFromServer(sessionId, { force: true });
    await flush();

    expect(replayedAfter).toBe(0);
    const reply = state.messagesBySession.value[sessionId].find(
      (message) => message.id === "assistant-1",
    );
    expect(reply?.inputRequests?.map((request) => request.id)).toEqual([
      "request-1",
    ]);
    expect(reply?.inputRequests?.[0].status).toBe("pending");
    expect(reply?.lastRunSequence).toBe(46);
  });

  // A quit mid-reply leaves the first attempt's text in the log. The next
  // attempt records a delta_rollback for it before writing the step again, so
  // a replay shows only the new text, not the two stitched together.
  it("drops an interrupted attempt's text when replaying its restart", async () => {
    chatApiMocks.listActiveChatRuns.mockResolvedValue([
      {
        run_id: "run-1",
        status: "running",
        assistant_message_id: "assistant-1",
        last_sequence: 6,
        last_retry_sequence: 0,
      },
    ]);
    chatApiMocks.streamChatRunEvents.mockImplementation(
      async (options: { onEvent: (event: ChatStreamEvent) => void }) => {
        options.onEvent({ type: "run_started", sequence: 1, run_id: "run-1" });
        options.onEvent({ type: "delta", sequence: 2, data: "The keeper " });
        options.onEvent({ type: "delta", sequence: 3, data: "climbed 🌊" });
        options.onEvent({
          type: "delta_rollback",
          sequence: 4,
          count: "The keeper climbed 🌊".length,
          attempt: 2,
        });
        options.onEvent({ type: "delta", sequence: 5, data: "# Eleven " });
        options.onEvent({ type: "delta", sequence: 6, data: "Minutes" });
      },
    );
    const state = newState();
    const actions = createChatSessionActions(state);

    await actions.loadMessagesFromServer(sessionId, { force: true });
    await flush();

    const reply = state.messagesBySession.value[sessionId].find(
      (message) => message.id === "assistant-1",
    );
    expect(reply?.content).toBe("# Eleven Minutes");
    expect(
      reply?.responseParts
        ?.filter((part) => part.type === "text")
        .map((part) => (part as { content: string }).content)
        .join(""),
    ).toBe("# Eleven Minutes");
  });

  it("does not replay a failed run and records its last sequence for retry", async () => {
    chatApiMocks.listActiveChatRuns.mockResolvedValue([
      {
        run_id: "run-1",
        status: "failed",
        assistant_message_id: "assistant-1",
        error: "provider unavailable",
        last_sequence: 12,
        last_retry_sequence: 0,
      },
    ]);
    const state = newState();
    const actions = createChatSessionActions(state);

    await actions.loadMessagesFromServer(sessionId, { force: true });
    await flush();

    expect(chatApiMocks.streamChatRunEvents).not.toHaveBeenCalled();
    const reply = state.messagesBySession.value[sessionId].find(
      (message) => message.id === "assistant-1",
    );
    expect(reply?.streaming).toBe(false);
    expect(reply?.error).toBe("provider unavailable");
    expect(reply?.lastRunSequence).toBe(12);
  });

  it("a superseded recovery stream does not mark the reply failed", async () => {
    chatApiMocks.listActiveChatRuns.mockResolvedValue([
      {
        run_id: "run-1",
        status: "running",
        assistant_message_id: "assistant-1",
        last_sequence: 2,
        last_retry_sequence: 0,
      },
    ]);
    let fail!: (error: Error) => void;
    chatApiMocks.streamChatRunEvents.mockImplementation(
      async (options: { onEvent: (event: ChatStreamEvent) => void }) => {
        options.onEvent({ type: "delta", sequence: 1, data: "partial" });
        return new Promise<void>((_resolve, reject) => {
          fail = reject;
        });
      },
    );
    const state = newState();
    const actions = createChatSessionActions(state);

    await actions.loadMessagesFromServer(sessionId, { force: true });
    await flush();
    // Another stream takes the conversation over, then the old one breaks.
    const replacement = state.openStream(sessionId, {
      assistantId: "assistant-2",
    });
    fail(new TypeError("network error"));
    await flush();

    const reply = state.messagesBySession.value[sessionId].find(
      (message) => message.id === "assistant-1",
    );
    expect(reply?.content).toBe("partial");
    expect(reply?.error).toBeUndefined();
    expect(replacement.current()).toBe(true);
  });
});
