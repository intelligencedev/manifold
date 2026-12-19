import { mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ChatTranscript from "@/components/chat/ChatTranscript.vue";
import { RUN_STALL_AFTER_MS } from "@/lib/chat/runStatus";
import type { ChatMessage } from "@/types/chat";

const start = Date.parse("2026-12-18T10:00:00.000Z");

function mountTranscript(message: ChatMessage, extra: object = {}) {
  return mount(ChatTranscript, {
    global: { stubs: { RouterLink: { template: "<a><slot /></a>" } } },
    props: {
      model: {
        hasOlderMessages: false,
        olderMessagesLoading: false,
        olderMessagesError: "",
        chatMessages: [message],
        activeSummaryEvent: null,
        clearSummaryEvent: vi.fn(),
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
        resumeDurableRun: vi.fn(),
        stopRun: vi.fn(),
        copiedMessageId: null,
        copyMessage: vi.fn(),
        regenerateAssistant: vi.fn(),
        deleteChatMessage: vi.fn(),
        isStreaming: Boolean(message.streaming),
        showScrollToBottom: false,
        handleScrollToLatest: vi.fn(),
        ...extra,
      } as never,
    },
  });
}

describe("ChatTranscript run state", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(start);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("names the recovery attempt and flags a stall with a Stop control", async () => {
    const stopRun = vi.fn();
    const wrapper = mountTranscript(
      {
        id: "a",
        role: "assistant",
        content: "",
        createdAt: "2026-12-18T10:00:00.000Z",
        streaming: true,
        lastProgressAt: start,
        runStatus: {
          phase: "recovering_output_limit",
          at: start,
          try: 2,
          maxTries: 3,
        },
      },
      { stopRun },
    );
    expect(wrapper.find('[data-testid="run-state"]').text()).toBe(
      "Recovering from output limit (attempt 2 of 3)",
    );
    expect(wrapper.find('[data-testid="run-stalled"]').exists()).toBe(false);

    await vi.advanceTimersByTimeAsync(RUN_STALL_AFTER_MS + 1000);
    const stalled = wrapper.find('[data-testid="run-stalled"]');
    expect(stalled.text()).toContain("No progress for 1 min");
    await stalled.find("button").trigger("click");
    expect(stopRun).toHaveBeenCalledOnce();
    wrapper.unmount();
  });

  it("shows a sleep pause without a stall warning", async () => {
    const wrapper = mountTranscript({
      id: "a",
      role: "assistant",
      content: "",
      createdAt: "2026-12-18T10:00:00.000Z",
      streaming: true,
      lastProgressAt: start,
      runStatus: { phase: "paused_sleep", at: start },
    });
    await vi.advanceTimersByTimeAsync(10 * RUN_STALL_AFTER_MS);
    expect(wrapper.find('[data-testid="run-state"]').text()).toBe(
      "Paused due to system sleep",
    );
    expect(wrapper.find('[data-testid="run-stalled"]').exists()).toBe(false);
    wrapper.unmount();
  });

  it("explains an exhausted recovery and offers Resume and model settings", async () => {
    const resumeDurableRun = vi.fn();
    const wrapper = mountTranscript(
      {
        id: "a",
        role: "assistant",
        content: "",
        createdAt: "2026-12-18T10:00:00.000Z",
        runId: "run-1",
        error:
          "(error) The model reached the provider's output limit 3 times at this step. Completed work is saved.",
        runFailure: {
          code: "recovery_exhausted",
          reason: "output_limit",
          kind: "reasoning",
          tries: 3,
        },
      },
      { canResumeDurableRun: () => true, resumeDurableRun },
    );
    const panel = wrapper.find('[data-testid="run-recovery"]');
    expect(panel.text()).toContain("Recovery exhausted");
    expect(panel.text()).toContain("Completed work is saved.");
    expect(panel.text()).not.toContain("(error)");
    expect(panel.text()).toContain("Change model or reasoning effort");
    await panel.find("button").trigger("click");
    expect(resumeDurableRun).toHaveBeenCalledOnce();
    wrapper.unmount();
  });
});
