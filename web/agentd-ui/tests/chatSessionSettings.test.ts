import { describe, expect, it, vi } from "vitest";
import { computed, effectScope, nextTick, ref } from "vue";
import type { ChatSessionMeta } from "@/types/chat";
import { useChatSessionSettings } from "@/composables/chat/useChatSessionSettings";

const tts = vi.hoisted(() => ({
  isEnabledForSession: vi.fn((id: string) => id === "s1"),
  setSessionEnabled: vi.fn(async () => {}),
  engineStatus: "ready",
  statusLabel: "",
}));
vi.mock("@/stores/tts", () => ({ useTtsStore: () => tts }));

function setup(session: Partial<ChatSessionMeta> = {}, streaming = false) {
  const activeSessionId = ref("s1");
  const chat = {
    updateSessionMemorySettings: vi.fn(async () => {}),
    updateSessionCommandPolicyAllowAll: vi.fn(async () => {}),
  };
  const scope = effectScope();
  const settings = scope.run(() =>
    useChatSessionSettings({
      chat,
      activeSessionId,
      activeSession: computed(
        () =>
          ({
            id: activeSessionId.value,
            name: "Chat",
            createdAt: "",
            updatedAt: "",
            ...session,
          }) as ChatSessionMeta,
      ),
      isStreaming: computed(() => streaming),
    }),
  )!;
  return { settings, chat, activeSessionId, scope };
}

const checkbox = (checked: boolean) =>
  ({ target: { checked } }) as unknown as Event;

describe("useChatSessionSettings", () => {
  it("derives memory from the unified flag or both legacy flags", () => {
    expect(setup({ memoryEnabled: false }).settings.memoryEnabled.value).toBe(
      false,
    );
    expect(
      setup({ evolvingMemoryEnabled: true, beliefMemoryEnabled: true }).settings
        .memoryEnabled.value,
    ).toBe(true);
    expect(
      setup({ evolvingMemoryEnabled: true }).settings.memoryEnabled.value,
    ).toBe(false);
  });

  it("marks the conversation saving until the memory update settles", async () => {
    const { settings, chat } = setup();
    let finish!: () => void;
    chat.updateSessionMemorySettings.mockReturnValue(
      new Promise<void>((resolve) => {
        finish = resolve;
      }),
    );
    const pending = settings.setSessionZeroMemSetting(checkbox(true));
    expect(settings.activeMemorySettingsSaving.value).toBe(true);
    expect(chat.updateSessionMemorySettings).toHaveBeenCalledWith("s1", {
      zeroMemEnabled: true,
    });
    finish();
    await pending;
    expect(settings.activeMemorySettingsSaving.value).toBe(false);
  });

  it("does not change memory while a reply is streaming", async () => {
    const { settings, chat } = setup({}, true);
    await settings.setSessionMemorySetting(checkbox(true));
    expect(chat.updateSessionMemorySettings).not.toHaveBeenCalled();
  });

  it("reports a failed override change and clears it on chat switch", async () => {
    const { settings, chat, activeSessionId } = setup({
      commandPolicyAllowAll: true,
    });
    chat.updateSessionCommandPolicyAllowAll.mockRejectedValue(new Error("x"));
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    await settings.disableSessionCommandPolicyAllowAll();
    expect(warn).toHaveBeenCalledWith(
      "Failed to disable session command policy override:",
      expect.any(Error),
    );
    expect(settings.commandPolicyDisableError.value).toBe(
      "Could not disable command override.",
    );
    expect(settings.commandPolicyDisablePending.value).toBe(false);
    activeSessionId.value = "s2";
    await nextTick();
    expect(settings.commandPolicyDisableError.value).toBe("");
    expect(settings.ttsEnabled.value).toBe(false);
  });

  it("enables spoken replies for the active conversation", async () => {
    const { settings } = setup();
    await settings.setSessionTtsSetting(checkbox(true));
    expect(tts.setSessionEnabled).toHaveBeenCalledWith("s1", true);
    expect(settings.ttsEnabled.value).toBe(true);
  });
});
