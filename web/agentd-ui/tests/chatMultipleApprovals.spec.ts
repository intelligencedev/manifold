import { mount } from "@vue/test-utils";
import { describe, expect, it, vi } from "vitest";
import ChatApprovalDock from "@/components/chat/ChatApprovalDock.vue";
import { handleInputRequestEvent } from "@/stores/chatInputRequests";
import { responsePartsForMessage } from "@/lib/chat/responseParts";
import type { ChatInputRequest, ChatMessage } from "@/types/chat";

vi.mock("@/lib/desktopNotifications", () => ({
  notifyDesktopApprovalRequested: vi.fn(async () => false),
}));

function fakeState(messages: ChatMessage[]) {
  const store = { value: { s1: messages } as Record<string, ChatMessage[]> };
  return {
    messagesBySession: store,
    activeSessionId: { value: "s1" },
    sessions: { value: [{ id: "s1", name: "Session" }] },
    updateMessage: (
      sessionId: string,
      messageId: string,
      fn: (m: ChatMessage) => ChatMessage,
    ) => {
      store.value[sessionId] = store.value[sessionId].map((m) =>
        m.id === messageId ? fn(m) : m,
      );
    },
    appendMessage: (sessionId: string, m: ChatMessage) => {
      store.value[sessionId] = [...store.value[sessionId], m];
    },
  } as never;
}

function pendingRequest(
  id: string,
  question: string,
  choices: ChatInputRequest["choices"] = [
    { id: "approve_once", label: "Approve once" },
    { id: "deny", label: "Deny" },
  ],
): ChatInputRequest {
  return {
    id,
    question,
    choices,
    allowFreeText: true,
    multiple: false,
    status: "pending",
    createdAt: "2026-07-20T00:00:00.000Z",
  };
}

const assistant: ChatMessage = {
  id: "assistant-1",
  role: "assistant",
  content: "",
  createdAt: "2026-07-20T00:00:00.000Z",
  streaming: true,
};

function mountDock(
  pending: { message: ChatMessage; request: ChatInputRequest }[],
  overrides: Record<string, unknown> = {},
) {
  return mount(ChatApprovalDock, {
    props: {
      pending,
      model: {
        agentNameFor: () => "Orchestrator",
        inputRequestFieldName: () => "field",
        inputRequestChoiceSelected: () => false,
        toggleInputRequestChoice: vi.fn(),
        isInputRequestSubmitting: () => false,
        inputRequestLocalError: () => "",
        inputRequestDraft: () => "",
        setInputRequestDraft: vi.fn(),
        canSubmitInputRequest: () => true,
        submitInputRequest: vi.fn(),
        ...overrides,
      } as never,
    },
  });
}

describe("approval dock", () => {
  it("keeps every request on the assistant message", () => {
    const state = fakeState([{ ...assistant }]);
    for (const id of ["req-a", "req-b"]) {
      handleInputRequestEvent(
        state,
        {
          type: "input_request",
          request_id: id,
          question: `Approve command execution: ${id}`,
          choices: [{ id: "approve_once", label: "Approve once" }],
          allow_free_text: true,
        } as never,
        "s1",
        "assistant-1",
      );
    }
    const updated = (
      state as never as {
        messagesBySession: { value: Record<string, ChatMessage[]> };
      }
    ).messagesBySession.value.s1[0];
    expect(updated.inputRequests?.map((r) => r.id)).toEqual(["req-a", "req-b"]);
    expect(
      responsePartsForMessage(updated).filter(
        (p) => p.type === "input_request",
      ),
    ).toHaveLength(2);
  });

  it("flags allow-all-session as dangerous and nothing else", () => {
    const request = pendingRequest("req-a", "Approve: curl", [
      { id: "approve_once", label: "Approve once" },
      { id: "always_allow", label: "Always allow" },
      { id: "allow_all_session", label: "Allow all in this session" },
      { id: "deny", label: "Deny" },
    ]);
    const wrapper = mountDock([{ message: assistant, request }]);

    // Stacking is a CSS concern (verified visually / in chat.css); this pins
    // the DOM structure the vertical-stack rule targets.
    expect(wrapper.get(".approval-dock-choices").element.tagName).toBe("DIV");
    const choices = wrapper.findAll(".approval-dock-choice");
    expect(choices).toHaveLength(4);

    const dangerous = choices.filter((choice) =>
      choice.classes("approval-dock-choice--danger"),
    );
    expect(dangerous).toHaveLength(1);
    expect(dangerous[0].text()).toContain("Allow all in this session");
  });

  it("shows one request at a time with a queue count", () => {
    const wrapper = mountDock([
      { message: assistant, request: pendingRequest("req-a", "Approve: ls") },
      { message: assistant, request: pendingRequest("req-b", "Approve: cat") },
    ]);
    expect(wrapper.findAll(".approval-dock")).toHaveLength(1);
    expect(wrapper.find(".approval-dock-question").text()).toBe("Approve: ls");
    expect(wrapper.find(".approval-dock-queue").text()).toBe("1 of 2");
  });

  it("renders nothing when no request is pending", () => {
    expect(mountDock([]).find(".approval-dock").exists()).toBe(false);
  });

  it("selects a choice by number key and submits on Enter", () => {
    const toggleInputRequestChoice = vi.fn();
    const submitInputRequest = vi.fn();
    const request = pendingRequest("req-a", "Approve: ls");
    mountDock([{ message: assistant, request }], {
      toggleInputRequestChoice,
      submitInputRequest,
    });

    window.dispatchEvent(new KeyboardEvent("keydown", { key: "2" }));
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
    expect(toggleInputRequestChoice).not.toHaveBeenCalled();
    expect(submitInputRequest).not.toHaveBeenCalled();
    const clock = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 800);
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "2" }));
    expect(toggleInputRequestChoice).toHaveBeenCalledWith(
      assistant,
      request,
      "deny",
    );

    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter" }));
    expect(submitInputRequest).toHaveBeenCalledWith(assistant, request);
    clock.mockRestore();
  });

  it("ignores number keys while the user is typing elsewhere", () => {
    const toggleInputRequestChoice = vi.fn();
    mountDock(
      [{ message: assistant, request: pendingRequest("req-a", "Approve: ls") }],
      { toggleInputRequestChoice },
    );

    const field = document.createElement("input");
    document.body.appendChild(field);
    field.dispatchEvent(
      new KeyboardEvent("keydown", { key: "2", bubbles: true }),
    );
    expect(toggleInputRequestChoice).not.toHaveBeenCalled();
    field.remove();
  });

  // Declining a command should take a deliberate choice, never a stray key.
  it("does not deny on Escape", () => {
    const toggleInputRequestChoice = vi.fn();
    const submitInputRequest = vi.fn();
    mountDock(
      [{ message: assistant, request: pendingRequest("req-a", "Approve: ls") }],
      { toggleInputRequestChoice, submitInputRequest },
    );

    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    expect(toggleInputRequestChoice).not.toHaveBeenCalled();
    expect(submitInputRequest).not.toHaveBeenCalled();
  });
});
