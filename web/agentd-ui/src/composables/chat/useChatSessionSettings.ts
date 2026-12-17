import { computed, ref, watch, type ComputedRef, type Ref } from "vue";
import type { ChatSessionMeta } from "@/types/chat";
import { useTtsStore } from "@/stores/tts";

type SessionSettingsStore = {
  updateSessionMemorySettings(
    sessionId: string,
    settings: { memoryEnabled?: boolean; zeroMemEnabled?: boolean },
  ): Promise<unknown>;
  updateSessionCommandPolicyAllowAll(
    sessionId: string,
    allowAll: boolean,
  ): Promise<unknown>;
};

/**
 * Per-conversation toggles in the chat header and composer: memory,
 * Zero-Mem, spoken replies and the "allow all commands" override.
 */
export function useChatSessionSettings({
  chat,
  activeSessionId,
  activeSession,
  isStreaming,
}: {
  chat: SessionSettingsStore;
  activeSessionId: Ref<string>;
  activeSession: ComputedRef<ChatSessionMeta | null | undefined>;
  isStreaming: ComputedRef<boolean>;
}) {
  const savingBySession = ref<Record<string, boolean>>({});
  const commandPolicyDisablePending = ref(false);
  const commandPolicyDisableError = ref("");
  const ttsStore = useTtsStore();

  const activeMemorySettingsSaving = computed(() => {
    const sessionId = activeSessionId.value;
    return Boolean(sessionId && savingBySession.value[sessionId]);
  });
  const commandPolicyAllowAllActive = computed(() =>
    Boolean(activeSession.value?.commandPolicyAllowAll),
  );
  const memoryEnabled = computed(
    () =>
      activeSession.value?.memoryEnabled ??
      Boolean(
        activeSession.value?.evolvingMemoryEnabled &&
        activeSession.value?.beliefMemoryEnabled,
      ),
  );
  const zeroMemEnabled = computed(() =>
    Boolean(activeSession.value?.zeroMemEnabled),
  );
  const ttsEnabled = computed(() =>
    ttsStore.isEnabledForSession(activeSessionId.value),
  );
  const ttsNotice = computed(() =>
    ttsStore.engineStatus === "error" ? ttsStore.statusLabel : "",
  );

  // An error about the previous conversation's override does not apply here.
  watch(activeSessionId, () => {
    commandPolicyDisableError.value = "";
  });

  function checkedFrom(event: Event) {
    return Boolean((event.target as HTMLInputElement | null)?.checked);
  }

  async function saveMemorySettings(
    settings: { memoryEnabled?: boolean; zeroMemEnabled?: boolean },
    failure: string,
  ) {
    const sessionId = activeSessionId.value;
    if (!sessionId || isStreaming.value) return;
    savingBySession.value = { ...savingBySession.value, [sessionId]: true };
    try {
      await chat.updateSessionMemorySettings(sessionId, settings);
    } catch (error) {
      console.warn(failure, error);
    } finally {
      const { [sessionId]: _removed, ...rest } = savingBySession.value;
      savingBySession.value = rest;
    }
  }

  function setSessionMemorySetting(event: Event) {
    return saveMemorySettings(
      { memoryEnabled: checkedFrom(event) },
      "Failed to persist chat memory settings:",
    );
  }

  function setSessionZeroMemSetting(event: Event) {
    return saveMemorySettings(
      { zeroMemEnabled: checkedFrom(event) },
      "Failed to persist chat Zero-Mem settings:",
    );
  }

  async function setSessionTtsSetting(event: Event) {
    const sessionId = activeSessionId.value;
    if (!sessionId) return;
    try {
      await ttsStore.setSessionEnabled(sessionId, checkedFrom(event));
    } catch (error) {
      console.warn("Failed to enable chat TTS:", error);
    }
  }

  async function disableSessionCommandPolicyAllowAll() {
    const sessionId = activeSessionId.value;
    if (!sessionId || commandPolicyDisablePending.value) return;
    commandPolicyDisablePending.value = true;
    commandPolicyDisableError.value = "";
    try {
      await chat.updateSessionCommandPolicyAllowAll(sessionId, false);
    } catch (error) {
      console.warn("Failed to disable session command policy override:", error);
      commandPolicyDisableError.value = "Could not disable command override.";
    } finally {
      commandPolicyDisablePending.value = false;
    }
  }

  return {
    activeMemorySettingsSaving,
    commandPolicyAllowAllActive,
    commandPolicyDisablePending,
    commandPolicyDisableError,
    memoryEnabled,
    zeroMemEnabled,
    ttsEnabled,
    ttsNotice,
    ttsStatusTitle: "Speak assistant replies in this conversation",
    setSessionMemorySetting,
    setSessionZeroMemSetting,
    setSessionTtsSetting,
    disableSessionCommandPolicyAllowAll,
  };
}
