import { beforeEach, describe, expect, it, vi } from "vitest";
import { createChatStoreState } from "@/stores/chatStoreState";
import { submitInputRequest } from "@/stores/chatInputRequests";
import type { ChatMessage } from "@/types/chat";

const chatApiMocks = vi.hoisted(() => ({
  answerChatInputRequest: vi.fn(async () => {}),
  updateChatSessionCommandPolicyAllowAll: vi.fn(),
}));

vi.mock("@/api/chat", () => ({
  answerChatInputRequest: chatApiMocks.answerChatInputRequest,
  updateChatSessionCommandPolicyAllowAll:
    chatApiMocks.updateChatSessionCommandPolicyAllowAll,
}));

function seededState() {
  const state = createChatStoreState();
  state.sessions.value = [
    {
      id: "session-1",
      name: "Session",
      createdAt: "2026-07-28T12:00:00.000Z",
      updatedAt: "2026-07-28T12:00:00.000Z",
      commandPolicyAllowAll: false,
    },
  ];
  state.activeSessionId.value = "session-1";
  const assistant: ChatMessage = {
    id: "assistant-1",
    role: "assistant",
    content: "",
    createdAt: "2026-07-28T12:00:00.000Z",
    inputRequests: [
      {
        id: "req-1",
        question: "Approve command execution: curl",
        choices: [
          { id: "approve_once", label: "Approve once" },
          { id: "allow_all_session", label: "Allow all in this session" },
        ],
        allowFreeText: true,
        multiple: false,
        status: "pending",
        createdAt: "2026-07-28T12:00:00.000Z",
      },
    ],
  };
  state.setMessages("session-1", [assistant]);
  return state;
}

function allowAllFor(state: ReturnType<typeof seededState>) {
  return state.sessions.value.find((s) => s.id === "session-1")
    ?.commandPolicyAllowAll;
}

describe("approval answer keeps session command policy in sync", () => {
  beforeEach(() => {
    chatApiMocks.answerChatInputRequest.mockClear();
    chatApiMocks.updateChatSessionCommandPolicyAllowAll.mockReset();
    chatApiMocks.updateChatSessionCommandPolicyAllowAll.mockResolvedValue({
      id: "session-1",
      name: "Session",
      createdAt: "2026-07-28T12:00:00.000Z",
      updatedAt: "2026-07-28T12:00:00.000Z",
      commandPolicyAllowAll: true,
    });
  });

  // Answering "allow all in this session" grants the same policy as the
  // composer lock, so the lock icon and its warning must light up too.
  it("turns the session lock on when allow_all_session is answered", async () => {
    const state = seededState();
    expect(allowAllFor(state)).toBe(false);

    await submitInputRequest(state, "session-1", "assistant-1", "req-1", "", [
      "allow_all_session",
    ]);

    expect(
      chatApiMocks.updateChatSessionCommandPolicyAllowAll,
    ).toHaveBeenCalledWith("session-1", true);
    expect(allowAllFor(state)).toBe(true);
  });

  it("leaves the session lock alone for a one-off approval", async () => {
    const state = seededState();

    await submitInputRequest(state, "session-1", "assistant-1", "req-1", "", [
      "approve_once",
    ]);

    expect(
      chatApiMocks.updateChatSessionCommandPolicyAllowAll,
    ).not.toHaveBeenCalled();
    expect(allowAllFor(state)).toBe(false);
  });

  // The answer has already been accepted at this point, so a failure to persist
  // the session setting must not undo it -- reflect it locally instead, and let
  // the resuming run apply the same policy server-side.
  it("still reflects the lock locally when the policy write fails", async () => {
    const state = seededState();
    const failure = new Error("network down");
    chatApiMocks.updateChatSessionCommandPolicyAllowAll.mockRejectedValue(
      failure,
    );
    const warned = vi.spyOn(console, "warn").mockImplementation(() => {});

    await submitInputRequest(state, "session-1", "assistant-1", "req-1", "", [
      "allow_all_session",
    ]);

    expect(allowAllFor(state)).toBe(true);
    const request = (state.messagesBySession.value["session-1"] || [])[0]
      .inputRequests?.[0];
    expect(request?.status).toBe("answered");
    expect(warned).toHaveBeenCalledExactlyOnceWith(
      "failed to persist session command policy allow-all",
      failure,
    );
  });
});
