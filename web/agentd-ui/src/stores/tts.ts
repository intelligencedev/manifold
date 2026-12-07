import { computed, ref } from "vue";
import { defineStore } from "pinia";
import {
  defaultSupertonicTtsSettings,
  loadSupertonicTtsSettings,
  normalizeSettings,
  saveSupertonicTtsSettings,
  type SupertonicTtsSettings,
} from "@/lib/tts/supertonic/settings";
import { fetchTtsSettings, prepareBorn } from "@/api/tts";
import type { EngineStatus } from "@/lib/tts/supertonic/constants";
import { serverEngine as supertonicEngine } from "@/lib/tts/supertonic/serverEngine";
import { SupertonicStreamer } from "@/lib/tts/supertonic/streamer";

export const useTtsStore = defineStore("supertonic-tts", () => {
  const settings = ref<SupertonicTtsSettings>(loadSupertonicTtsSettings());
  const engineStatus = ref<EngineStatus>(supertonicEngine.getStatus());
  const engineError = ref("");
  const realtimeSessions = ref<Record<string, boolean>>({});
  const speakingSessions = ref<Record<string, boolean>>({});

  const streamer = new SupertonicStreamer({
    getSettings: () => settings.value,
    isEnabledForSession: (sessionId: string) => isEnabledForSession(sessionId),
    isRealtimeSession: (sessionId: string) =>
      Boolean(realtimeSessions.value[sessionId]),
    onPlaybackStateChange: (sessionId: string, speaking: boolean) => {
      speakingSessions.value = {
        ...speakingSessions.value,
        [sessionId]: speaking,
      };
    },
  });

  if (typeof window !== "undefined") {
    supertonicEngine.onStatus((status) => {
      engineStatus.value = status;
      engineError.value = supertonicEngine.getError();
    });
  }

  /**
   * Pulls the server's tts.defaultEnabled. Speech settings are server-owned, so
   * this is the one value the client cannot decide for itself. A failure leaves
   * the last known value in place: voice output should not flip on or off
   * because a single request did not land.
   */
  async function loadServerSettings() {
    try {
      const { defaultEnabled, streamChunking } = await fetchTtsSettings();
      patchSettings({ defaultEnabled, streamChunking });
    } catch (error) {
      console.warn("Failed to load TTS settings:", error);
    }
  }

  function persist() {
    saveSupertonicTtsSettings(settings.value);
  }

  function patchSettings(partial: Partial<SupertonicTtsSettings>) {
    settings.value = normalizeSettings({ ...settings.value, ...partial });
    persist();
  }

  function isEnabledForSession(sessionId: string | null | undefined): boolean {
    if (!sessionId) return false;
    const map = settings.value.sessionEnabled;
    if (Object.prototype.hasOwnProperty.call(map, sessionId)) {
      return Boolean(map[sessionId]);
    }
    return settings.value.defaultEnabled;
  }

  const preparationLabel = ref("");
  let preparing: Promise<void> | undefined;
  let prepared = false;
  function prepareSpeech() {
    if (preparing) return preparing;
    preparing = (async () => {
      try {
        let info = await prepareBorn(true);
        while (info.state === "downloading") {
          preparationLabel.value = `Downloading speech model · ${Math.floor(100 * info.received / info.total)}%`;
          await new Promise(resolve => setTimeout(resolve, 500));
          info = await prepareBorn(false);
        }
        prepared = info.state === "ready";
        preparationLabel.value = prepared ? "" : info.error || "Speech model preparation interrupted";
      } catch (error) {
        prepared = false;
        preparationLabel.value = error instanceof Error ? error.message : "Speech model preparation failed";
      } finally {
        preparing = undefined;
      }
    })();
    return preparing;
  }

  async function setSessionEnabled(sessionId: string, enabled: boolean) {
    const next = {
      ...settings.value.sessionEnabled,
      [sessionId]: enabled,
    };
    patchSettings({ sessionEnabled: next });
    if (!enabled) streamer.stop(sessionId);
    else await prepareSpeech();
  }

  async function unlockAudio() {
    await streamer.unlockAudio();
  }

  function setRealtimeSession(sessionId: string, enabled: boolean) {
    realtimeSessions.value = {
      ...realtimeSessions.value,
      [sessionId]: enabled,
    };
    if (!enabled) streamer.stop(sessionId);
  }

  function isSpeakingForSession(sessionId: string | null | undefined): boolean {
    return Boolean(sessionId && speakingSessions.value[sessionId]);
  }

  function beginAssistantSpeech(sessionId: string, messageId: string) {
    if (!isEnabledForSession(sessionId)) return;
    if (!prepared && !preparationLabel.value) void prepareSpeech();
    streamer.begin(sessionId, messageId);
  }

  function pushAssistantDelta(
    sessionId: string,
    messageId: string,
    delta: string,
  ) {
    if (!isEnabledForSession(sessionId)) return;
    streamer.pushDelta(sessionId, messageId, delta);
  }

  function finalizeAssistantSpeech(
    sessionId: string,
    messageId: string,
    fullText?: string,
  ) {
    if (!isEnabledForSession(sessionId)) return;
    streamer.finalize(sessionId, messageId, fullText);
  }

  function rollbackAssistantSpeech(
    sessionId: string,
    messageId: string,
    chars: number,
  ) {
    if (!isEnabledForSession(sessionId)) return;
    streamer.rollback(sessionId, messageId, chars);
  }

  function stopSession(sessionId?: string) {
    streamer.stop(sessionId);
  }

  /**
   * Realtime barge-in: drop queued sentences and stop synthesis, but let the
   * currently scheduled sentence audio finish playing.
   */
  function finishCurrentSentence(sessionId: string): Promise<void> {
    return streamer.gracefulStop(sessionId);
  }

  // The host renders on demand, so there is no download or warm-up to report:
  // the engine is ready until a request fails.
  const statusLabel = computed(() =>
    engineStatus.value === "error"
      ? engineError.value || "TTS backend error"
      : "Ready",
  );

  return {
    settings,
    engineStatus,
    engineError,
    realtimeSessions,
    speakingSessions,
    preparationLabel,
    statusLabel,
    isEnabledForSession,
    setSessionEnabled,
    loadServerSettings,
    unlockAudio,
    setRealtimeSession,
    isSpeakingForSession,
    patchSettings,
    beginAssistantSpeech,
    pushAssistantDelta,
    finalizeAssistantSpeech,
    rollbackAssistantSpeech,
    stopSession,
    finishCurrentSentence,
    resetSettings: () => {
      settings.value = defaultSupertonicTtsSettings();
      persist();
      stopSession();
    },
  };
});
