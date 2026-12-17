import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { computed, defineComponent, h, ref } from "vue";
import { mount } from "@vue/test-utils";
import {
  useBodyScrollLock,
  usePulseSessionRefresh,
  useTimedDismiss,
} from "@/composables/chat/useChatPageLifecycle";
import { useChatActivity } from "@/composables/chat/chatActivity";
import { useChatResponseTimers } from "@/composables/chat/useChatResponseTimers";
import type { AgentThread, ChatMessage } from "@/types/chat";
import type { Participant } from "@/composables/chat/chatTargeting";

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

function host(setup: () => void) {
  return mount(
    defineComponent({
      setup() {
        setup();
        return () => h("div");
      },
    }),
  );
}

describe("chat page lifecycle", () => {
  it("refreshes Pulse while mounted and stops on unmount", async () => {
    const refresh = vi.fn(async () => {});
    const wrapper = host(() => usePulseSessionRefresh(refresh, 1000));
    await vi.advanceTimersByTimeAsync(2500);
    expect(refresh).toHaveBeenCalledTimes(2);
    wrapper.unmount();
    await vi.advanceTimersByTimeAsync(5000);
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("does not overlap a slow Pulse refresh", async () => {
    let finish!: () => void;
    const refresh = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    const wrapper = host(() => usePulseSessionRefresh(refresh, 1000));
    await vi.advanceTimersByTimeAsync(3500);
    expect(refresh).toHaveBeenCalledTimes(1);
    finish();
    await vi.advanceTimersByTimeAsync(1000);
    expect(refresh).toHaveBeenCalledTimes(2);
    wrapper.unmount();
  });

  it("locks body scrolling and restores the previous value", () => {
    document.body.style.overflow = "auto";
    const wrapper = host(() => useBodyScrollLock(true));
    expect(document.body.style.overflow).toBe("hidden");
    wrapper.unmount();
    expect(document.body.style.overflow).toBe("auto");
    document.body.style.overflow = "";
  });

  it("dismisses after a delay, restarts on a newer value and stops on unmount", async () => {
    const source = ref<string | null>(null);
    const clear = vi.fn(() => {
      source.value = null;
    });
    const wrapper = host(() => useTimedDismiss(source, clear, 8000));
    source.value = "first";
    await vi.advanceTimersByTimeAsync(5000);
    source.value = "second";
    await vi.advanceTimersByTimeAsync(5000);
    expect(clear).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(3000);
    expect(clear).toHaveBeenCalledOnce();
    source.value = "third";
    wrapper.unmount();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(clear).toHaveBeenCalledOnce();
  });

  it("response timers stop with their scope", () => {
    const wrapper = host(() => {
      const timers = useChatResponseTimers(true);
      timers.ensureResponseTimer({
        id: "a1",
        role: "assistant",
        content: "",
        createdAt: new Date().toISOString(),
        streaming: true,
      });
    });
    expect(vi.getTimerCount()).toBeGreaterThan(0);
    wrapper.unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe("useChatActivity ownership", () => {
  function activity() {
    const activeSessionId = ref("s1");
    const threads = ref<AgentThread[]>([
      {
        callId: "call-1",
        assistantMessageId: "a1",
        agent: "researcher",
        depth: 1,
        status: "running",
        content: "",
        entries: [],
        thoughtSummaries: [],
        startedAt: new Date().toISOString(),
      },
    ]);
    const messages = ref<ChatMessage[]>([
      {
        id: "a1",
        role: "assistant",
        content: "",
        createdAt: new Date().toISOString(),
        streaming: true,
      },
    ]);
    const participant: Participant = {
      id: "researcher",
      name: "researcher",
      model: "",
      kind: "specialist",
      routeName: "researcher",
      mentionName: "researcher",
    };
    let api!: ReturnType<typeof useChatActivity>;
    const wrapper = host(() => {
      api = useChatActivity({
        isBrowser: true,
        activeSessionId,
        activeMessages: computed(() => messages.value),
        agentThreads: computed(() => threads.value),
        isStreaming: computed(() => true),
        activeThoughtSummaries: computed(() => []),
        selectedTeam: ref(""),
        selectedSpecialist: ref(""),
        selectedTeamConfig: computed(() => null),
        teamsByName: computed(() => new Map()),
        participantList: computed(() => [participant]),
        sessionContextMetrics: computed(() => undefined),
        resolveAgentContext: () => ({ agentName: "", agentModel: "" }),
        teamOrchestratorDisplayName: () => "orchestrator",
        responseElapsedMs: () => 0,
        scrollThreadBodyToBottom: () => {},
        scrollActivityPaneToBottom: () => {},
        activityAutoScrollEnabled: ref(true),
        activityLastScrollTop: ref(0),
      });
    });
    return { api, wrapper, activeSessionId, participant };
  }

  it("closes the previous chat's activity drawer on chat switch", async () => {
    const { api, wrapper, activeSessionId, participant } = activity();
    api.openParticipantActivity(participant);
    expect(api.selectedParticipantActivity.value?.id).toBe("researcher");
    activeSessionId.value = "s2";
    await vi.advanceTimersByTimeAsync(0);
    expect(api.selectedParticipantActivityName.value).toBeNull();
    wrapper.unmount();
  });

  it("stops the live timeline clock when its scope ends", async () => {
    const { wrapper } = activity();
    await vi.advanceTimersByTimeAsync(0);
    expect(vi.getTimerCount()).toBeGreaterThan(0);
    wrapper.unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});
