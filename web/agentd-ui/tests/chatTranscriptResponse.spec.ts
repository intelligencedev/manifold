import { mount } from "@vue/test-utils";
import { describe, expect, it, vi } from "vitest";
import ChatTranscript from "@/components/chat/ChatTranscript.vue";

describe("ChatTranscript response activity", () => {
  it("shows the context summary warning beside the streaming status", async () => {
    const clearSummaryEvent = vi.fn();
    const wrapper = mount(ChatTranscript, {
      props: {
        model: {
          displayUsername: "User",
          hasOlderMessages: false,
          olderMessagesLoading: false,
          olderMessagesError: "",
          chatMessages: [
            {
              id: "assistant-streaming",
              role: "assistant",
              content: "Working…",
              createdAt: "2026-08-05T00:00:00.000Z",
              streaming: true,
            },
          ],
          activeSummaryEvent: {
            summarizedCount: 6,
            messageCount: 10,
            inputTokens: 12_000,
            tokenBudget: 10_000,
          },
          clearSummaryEvent,
          loadOlderMessages: vi.fn(),
          setMessagesPaneRef: vi.fn(),
          handleMessagesScroll: vi.fn(),
          handleMarkdownClick: vi.fn(),
          hasDelegatedActivityForMessage: () => false,
          shouldShowDirectActivity: () => false,
          hasMemoryContext: () => false,
          shouldShowResponseTimer: () => false,
          agentNameFor: () => "Orchestrator",
          renderMarkdownOrHtml: (content: string) => `<p>${content}</p>`,
          canResumeDurableRun: () => false,
          copiedMessageId: null,
          copyMessage: vi.fn(),
          regenerateAssistant: vi.fn(),
          deleteChatMessage: vi.fn(),
          isStreaming: true,
          showScrollToBottom: false,
          handleScrollToLatest: vi.fn(),
        } as never,
      },
    });

    const streamingStatus = wrapper.find(".text-live");
    const warning = wrapper.find(".context-summary-warning");
    expect(streamingStatus.text()).toContain("Streaming");
    expect(warning.text()).toContain("Context summarized");
    expect(warning.classes()).toContain("text-warning");
    expect(
      streamingStatus.element.compareDocumentPosition(warning.element) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);

    await warning.find("button").trigger("click");
    expect(clearSummaryEvent).toHaveBeenCalledOnce();
  });

  it("renders tool calls below sticky activity and parses split text as one response", () => {
    const message = {
      id: "assistant-1",
      role: "assistant" as const,
      content: "Before tool.After tool.",
      createdAt: "2026-07-20T00:00:00.000Z",
      activityThoughtSummary: "Inspecting the relevant implementation.",
      responseParts: [
        { id: "text-0", type: "text" as const, content: "Before tool." },
        {
          id: "tool-1",
          type: "tool" as const,
          title: "Search repository",
          status: "done" as const,
          args: '{"query":"chat"}',
          result: "3 matches",
        },
        { id: "text-2", type: "text" as const, content: "After tool." },
      ],
    };
    const wrapper = mount(ChatTranscript, {
      props: {
        model: {
          displayUsername: "User",
          hasOlderMessages: false,
          olderMessagesLoading: false,
          olderMessagesError: "",
          chatMessages: [message],
          loadOlderMessages: vi.fn(),
          setMessagesPaneRef: vi.fn(),
          handleMessagesScroll: vi.fn(),
          handleMarkdownClick: vi.fn(),
          hasDelegatedActivityForMessage: () => false,
          shouldShowDirectActivity: () => true,
          shouldShowDirectThought: () => true,
          isActivityCollapsed: () => false,
          expandActivity: vi.fn(),
          collapseActivity: vi.fn(),
          agentNameFor: () => "Orchestrator",
          hasMemoryContext: () => false,
          shouldShowResponseTimer: () => false,
          renderMarkdownOrHtml: (content: string) => `<p>${content}</p>`,
          canResumeDurableRun: () => false,
          copiedMessageId: null,
          copyMessage: vi.fn(),
          regenerateAssistant: vi.fn(),
          deleteChatMessage: vi.fn(),
          isStreaming: false,
          showScrollToBottom: false,
          handleScrollToLatest: vi.fn(),
        } as never,
      },
    });

    const parts = wrapper.findAll(".response-text-part");
    expect(parts).toHaveLength(1);
    expect(parts[0].text()).toBe("Before tool.After tool.");

    const toolCall = wrapper.find(".tool-call");
    expect(toolCall.exists()).toBe(true);
    expect(toolCall.find("summary").attributes("aria-label")).toBe(
      "Tool call: Search repository",
    );
    expect(toolCall.text()).toContain("Tool call");
    expect(toolCall.text()).toContain('{"query":"chat"}');
    expect(toolCall.text()).toContain("Tool response");
    expect(toolCall.text()).toContain("3 matches");
    expect(wrapper.text().match(/Search repository/g)).toHaveLength(1);
    const activity = wrapper.find(".direct-activity-wrapper--sticky");
    const toolCalls = wrapper.find(".tool-call-groups");
    expect(activity.exists()).toBe(true);
    const contentColumnClasses = wrapper.find(".chat-content-column").classes();
    expect(contentColumnClasses).toContain("min-h-full");
    expect(contentColumnClasses).not.toContain("h-full");
    expect(toolCalls.exists()).toBe(true);
    expect(
      activity.element.compareDocumentPosition(toolCalls.element) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  it("groups all tool calls behind an expandable summary", async () => {
    const message = {
      id: "assistant-tools",
      role: "assistant" as const,
      content: "Done.",
      createdAt: "2026-07-20T00:00:00.000Z",
      responseParts: [
        {
          id: "tool-1",
          type: "tool" as const,
          title: "Search repository",
          status: "done" as const,
          args: '{"query":"chat"}',
          result: "3 matches",
        },
        {
          id: "text-1",
          type: "text" as const,
          content: "Checking the matching file.",
        },
        {
          id: "tool-2",
          type: "tool" as const,
          title: "Read file",
          status: "done" as const,
          args: '{"path":"ChatTranscript.vue"}',
          result: "file contents",
        },
        { id: "text-2", type: "text" as const, content: "Done." },
      ],
    };
    const wrapper = mount(ChatTranscript, {
      props: {
        model: {
          displayUsername: "User",
          hasOlderMessages: false,
          olderMessagesLoading: false,
          olderMessagesError: "",
          chatMessages: [message],
          loadOlderMessages: vi.fn(),
          setMessagesPaneRef: vi.fn(),
          handleMessagesScroll: vi.fn(),
          handleMarkdownClick: vi.fn(),
          hasDelegatedActivityForMessage: () => false,
          shouldShowDirectActivity: () => true,
          shouldShowDirectThought: () => false,
          isActivityCollapsed: () => false,
          expandActivity: vi.fn(),
          collapseActivity: vi.fn(),
          agentNameFor: () => "Orchestrator",
          hasMemoryContext: () => false,
          shouldShowResponseTimer: () => false,
          renderMarkdownOrHtml: (content: string) => `<p>${content}</p>`,
          canResumeDurableRun: () => false,
          copiedMessageId: null,
          copyMessage: vi.fn(),
          regenerateAssistant: vi.fn(),
          deleteChatMessage: vi.fn(),
          isStreaming: false,
          showScrollToBottom: false,
          handleScrollToLatest: vi.fn(),
        } as never,
      },
    });

    const group = wrapper.find(".tool-call-group");
    expect(group.exists()).toBe(true);
    expect(group.find("summary").text()).toContain("2 tools used");
    expect(group.findAll(".tool-call")).toHaveLength(2);
    expect(group.text()).toContain("Search repository");
    expect(group.text()).toContain("Read file");

    await group.find("summary").trigger("click");
    expect((group.element as HTMLDetailsElement).open).toBe(true);

    const toolCall = group.findAll(".tool-call")[0];
    await toolCall.find("summary").trigger("click");
    expect((toolCall.element as HTMLDetailsElement).open).toBe(true);
    expect(toolCall.text()).toContain('{"query":"chat"}');
    expect(toolCall.text()).toContain("3 matches");
  });

  it("keeps approval requests out of the transcript so the dock owns them", () => {
    const message = {
      id: "assistant-approval",
      role: "assistant" as const,
      content: "Before approval.After approval.",
      createdAt: "2026-07-20T00:00:00.000Z",
      inputRequests: [
        {
          id: "approval-1",
          question: "Allow the command?",
          choices: [{ id: "approve", label: "Approve" }],
          allowFreeText: false,
          multiple: false,
          status: "pending" as const,
          createdAt: "2026-07-20T00:00:01.000Z",
        },
      ],
      responseParts: [
        { id: "text-0", type: "text" as const, content: "Before approval." },
        {
          id: "input-request-approval-1",
          type: "input_request" as const,
          requestId: "approval-1",
        },
        { id: "text-2", type: "text" as const, content: "After approval." },
      ],
    };
    const wrapper = mount(ChatTranscript, {
      props: {
        model: {
          displayUsername: "User",
          hasOlderMessages: false,
          olderMessagesLoading: false,
          olderMessagesError: "",
          chatMessages: [message],
          loadOlderMessages: vi.fn(),
          setMessagesPaneRef: vi.fn(),
          handleMessagesScroll: vi.fn(),
          handleMarkdownClick: vi.fn(),
          hasDelegatedActivityForMessage: () => false,
          shouldShowDirectActivity: () => false,
          hasMemoryContext: () => false,
          shouldShowResponseTimer: () => false,
          agentNameFor: () => "Orchestrator",
          renderMarkdownOrHtml: (content: string) => `<p>${content}</p>`,
          submitInputRequest: vi.fn(),
          inputRequestChoiceSelected: () => false,
          toggleInputRequestChoice: vi.fn(),
          isInputRequestSubmitting: () => false,
          inputRequestLocalError: () => "",
          inputRequestFieldName: () => "approval-1",
          inputRequestDraft: () => "",
          setInputRequestDraft: vi.fn(),
          isInputRequestRespondable: () => true,
          canSubmitInputRequest: () => false,
          canResumeDurableRun: () => false,
          copiedMessageId: null,
          copyMessage: vi.fn(),
          regenerateAssistant: vi.fn(),
          deleteChatMessage: vi.fn(),
          isStreaming: true,
          showScrollToBottom: false,
          handleScrollToLatest: vi.fn(),
        } as never,
      },
    });

    const parts = wrapper.findAll(".response-text-part");
    expect(parts).toHaveLength(1);
    expect(parts[0].text()).toBe("Before approval.After approval.");
    expect(wrapper.text()).not.toContain("Allow the command?");
  });
});
