import {
  computed,
  onBeforeUnmount,
  onMounted,
  watch,
  ref,
  type ComputedRef,
} from "vue";
import rnnoiseWorkletPath from "@sapphi-red/web-noise-suppressor/rnnoiseWorklet.js?url";
import rnnoiseWasmPath from "@sapphi-red/web-noise-suppressor/rnnoise.wasm?url";
import rnnoiseWasmSimdPath from "@sapphi-red/web-noise-suppressor/rnnoise_simd.wasm?url";
import {
  listAgents,
  listTeams,
  type Agent,
  type AgentTeam,
} from "@/api/client";
import { TranscriptionQueue } from "@/lib/realtime/transcriptionQueue";
import { transcribeRealtimeAudio } from "@/api/realtime";
import {
  AdaptiveVoiceActivityDetector,
  encodePCM16WAV,
  mergeAudioFrames,
  resampleLinear,
} from "@/lib/realtime/audio";
import {
  buildRealtimeAudioConstraints,
  detectRealtimeCaptureCapabilities,
  loadRealtimeAudioSettings,
  readAppliedCaptureSettings,
  saveRealtimeAudioSettings,
  shouldUseRnnoise,
  type AppliedRealtimeCaptureSettings,
  type NoiseSuppressionMode,
} from "@/lib/realtime/settings";
import {
  openAuthorizedMicrophoneStream,
  watchMicrophoneVisibility,
} from "@/lib/nativeMicrophone";
import {
  closeRealtimeSession,
  fetchRealtimeSettings,
  interruptRealtimeSession,
  saveRealtimeSettings,
  sendRealtimeInput,
  startRealtimeSession,
  streamRealtimeEvents,
  type RealtimeAdapterDescriptor,
  type RealtimeConfig,
  type RealtimeDuplexMode,
  type RealtimeInputChunk,
  type RealtimeInputMode,
  type RealtimeProfile,
  type RealtimeSessionInfo,
  type RealtimeSessionOverrides,
  type RealtimeStreamEvent,
} from "@/api/realtimeNative";
import {
  CameraFrameSampler,
  encodeAudioChunk,
  NativeAudioPlayer,
  type NativeAudioEncoding,
} from "@/lib/realtime/nativeAudio";
import { useProjectsStore } from "@/stores/projects";
import { useChatStore } from "@/stores/chat";
import { useTtsStore } from "@/stores/tts";
import type { ChatInputRequest, ChatMessage } from "@/types/chat";

export type RealtimePhase =
  | "idle"
  | "connecting"
  | "loading-model"
  | "calibrating"
  | "listening"
  | "muted"
  | "user-speaking"
  | "transcribing"
  | "thinking"
  | "assistant-speaking"
  | "error";

type PendingInputRequest = {
  messageId: string;
  request: ChatInputRequest;
};

export type RealtimeToolActivity = {
  id: string;
  name: string;
  status: "running" | "done" | "error";
};

export type RealtimeDenoiserStatus = "off" | "loading" | "active" | "fallback";

export type RealtimeAudioMetrics = {
  framesProcessed: number;
  rejectedNoiseEvents: number;
  deadlineMisses: number;
  noiseFloor: number;
  snrDb: number;
  speechProbability: number;
  processingMs: number;
  inputChannels: number;
  beamforming: boolean;
};

const TARGET_SAMPLE_RATE = 16_000;
const PRE_ROLL_FRAMES = 25;
const MAX_UTTERANCE_FRAMES = 750;
const TRAILING_SILENCE_FRAMES_TO_DROP = 18;
const INITIAL_CALIBRATION_FRAMES = 15;
const MANUAL_CALIBRATION_FRAMES = 75;
const WORKLET_DEADLINE_MS = 3;

export function useRealtimeConversation() {
  const chat = useChatStore();
  const projects = useProjectsStore();
  const tts = useTtsStore();
  const detector = new AdaptiveVoiceActivityDetector();

  const callActive = ref(false);
  const connecting = ref(false);
  const muted = ref(false);
  const userSpeaking = ref(false);
  const transcriptionsInFlight = ref(0);
  const audioLevel = ref(0);
  const liveTranscript = ref("");
  const error = ref("");
  const audioSettings = ref(loadRealtimeAudioSettings());
  const audioInputs = ref<MediaDeviceInfo[]>([]);
  const captureCapabilities = ref(detectRealtimeCaptureCapabilities());
  const appliedCaptureSettings = ref<AppliedRealtimeCaptureSettings | null>(
    null,
  );
  const denoiserStatus = ref<RealtimeDenoiserStatus>("off");
  const denoiserMessage = ref("");
  const calibrating = ref(false);
  const calibrationProgress = ref(0);
  const audioMetrics = ref<RealtimeAudioMetrics>(emptyAudioMetrics());
  const agents = ref<Agent[]>([]);
  const teams = ref<AgentTeam[]>([]);
  const respondersLoading = ref(false);
  const responderUpdating = ref(false);
  const responderError = ref("");

  // Native full-duplex multimodal state.
  const realtimeRevision = ref(0);
  const realtimeAdapters = ref<RealtimeAdapterDescriptor[]>([]);
  const realtimeConfig = ref<RealtimeConfig>({
    mode: "cascaded",
    activeProfileId: "",
    profiles: [],
  });
  const selectedEngine = ref("cascaded");
  const nativeLoadingModel = ref(false);
  const nativeAssistantSpeaking = ref(false);
  const nativeSavingProfile = ref(false);
  const nativeSaveMessage = ref("");
  const cameraEnabled = ref(false);
  const cameraError = ref("");
  const nativeSessionInputMode = ref<"audio" | "audio_video">("audio");
  const nativeLiveTurns = ref<ChatMessage[]>([]);
  const nativeToolCalls = ref<RealtimeToolActivity[]>([]);
  const sessionParams = ref<RealtimeSessionOverrides>({
    duplexMode: "full_duplex",
    inputMode: "audio",
    useTts: true,
    generateAudio: true,
    fcDuplex: true,
    systemPrompt: "",
    chunkMs: 1000,
    initTimeoutSeconds: 120,
    persistTranscript: true,
    nonSpokenBudgetsWhileListening: [8],
    nonSpokenBudgetsWhileSpeaking: [8],
    toolPolicy: "none",
    toolSearch: false,
    toolAllowList: [],
  });

  let nativeSession: RealtimeSessionInfo | null = null;
  let nativeStreamAbort: AbortController | null = null;
  let nativePlayer: NativeAudioPlayer | null = null;
  let nativeChunkFrames: Float32Array[] = [];
  let nativeChunkSamples = 0;
  let nativeChunkIndex = 0;
  let nativePendingQueue: RealtimeInputChunk[] = [];
  let nativeSending = false;
  let nativeAssistantTurnId: string | null = null;
  let nativeUserTurnId: string | null = null;
  const cameraSampler = new CameraFrameSampler();

  let mediaStream: MediaStream | null = null;
  let audioContext: AudioContext | null = null;
  let sourceNode: MediaStreamAudioSourceNode | null = null;
  let captureNode: AudioWorkletNode | null = null;
  let rnnoiseNode: RealtimeRnnoiseNode | null = null;
  let silentGain: GainNode | null = null;
  let inputSampleRate = 48_000;
  let preRoll: Float32Array[] = [];
  let utteranceFrames: Float32Array[] = [];
  let collectingUtterance = false;
  const transcriptionQueue = new TranscriptionQueue((cause) => {
    error.value = messageForError(
      cause,
      "Could not send the transcribed turn.",
    );
  });
  let ttsWasEnabled = false;
  let realtimeSessionId: string | null = null;
  let callGeneration = 0;
  let calibrationTotalFrames = 0;
  let previousRejectedNoise = false;
  let consecutiveDeadlineMisses = 0;

  const activeSessionId = computed(() => chat.activeSessionId);
  watch(
    [activeSessionId, () => projects.currentProjectId],
    () => {
      if (realtimeSessionId) void endCall();
    },
    { flush: "sync" },
  );
  const activeSession = computed(() => chat.activeSession);
  const sessions = computed(() => chat.sessions);
  const messages = computed(() => chat.activeMessages);
  const recentMessages = computed(() => {
    const base = messages.value.filter(
      (message) => message.role === "user" || message.role === "assistant",
    );
    const merged = isNativeMode.value && nativeLiveTurns.value.length > 0
      ? [...base, ...nativeLiveTurns.value]
      : base;
    return merged.slice(-6);
  });
  const latestAssistant = computed(() =>
    findLatestMessage(messages.value, "assistant"),
  );
  const assistantSpeaking = computed(() =>
    isNativeMode.value
      ? nativeAssistantSpeaking.value
      : tts.isSpeakingForSession(activeSessionId.value),
  );
  const nativeProfiles = computed(() => realtimeConfig.value.profiles || []);
  const nativeProfile = computed<RealtimeProfile | null>(() => {
    if (!selectedEngine.value.startsWith("profile:")) return null;
    const id = selectedEngine.value.slice("profile:".length);
    return nativeProfiles.value.find((p) => p.id === id) || null;
  });
  const nativeAdapter = computed<RealtimeAdapterDescriptor | null>(() => {
    const prof = nativeProfile.value;
    if (!prof) return null;
    return realtimeAdapters.value.find((a) => a.id === prof.adapter) || null;
  });
  const isNativeMode = computed(() => Boolean(nativeProfile.value));
  const supported =
    typeof window !== "undefined" &&
    Boolean(navigator.mediaDevices?.getUserMedia) &&
    Boolean(audioContextConstructor());
  const selectedInputLabel = computed(() => {
    const selected = audioInputs.value.find(
      (device) => device.deviceId === audioSettings.value.inputDeviceId,
    );
    return selected?.label || "System microphone";
  });
  const availableAgents = computed(() =>
    agents.value
      .filter(
        (agent) =>
          !agent.paused &&
          agent.name.trim() &&
          agent.name !== "orchestrator",
      )
      .slice()
      .sort((left, right) => left.name.localeCompare(right.name)),
  );
  const availableTeams = computed(() =>
    teams.value
      .filter((team) => team.name.trim())
      .slice()
      .sort((left, right) => left.name.localeCompare(right.name)),
  );
  const selectedResponder = computed(() => {
    const team = activeSession.value?.activeTeam?.trim();
    if (team) return `team:${team}`;
    const agent =
      activeSession.value?.activeAgent?.trim() || "orchestrator";
    return `agent:${agent}`;
  });
  const selectedResponderLabel = computed(() => {
    const team = activeSession.value?.activeTeam?.trim();
    if (team) return `${team} (team)`;
    const agent =
      activeSession.value?.activeAgent?.trim() || "orchestrator";
    return agent === "orchestrator" ? "Main orchestrator" : agent;
  });
  const captureCapabilityWarning = computed(() => {
    if (denoiserMessage.value) return denoiserMessage.value;
    if (!callActive.value || !appliedCaptureSettings.value) return "";
    const applied = appliedCaptureSettings.value;
    if (
      audioSettings.value.suppressionMode === "automatic" &&
      captureCapabilities.value.voiceIsolation &&
      applied.voiceIsolation !== true
    ) {
      return "The browser did not apply voice isolation; RNNoise fallback is active.";
    }
    if (
      audioSettings.value.suppressionMode === "standard" &&
      applied.noiseSuppression !== true
    ) {
      return "The browser did not apply its requested noise suppression.";
    }
    return "";
  });

  const phase: ComputedRef<RealtimePhase> = computed(() => {
    if (error.value) return "error";
    if (nativeLoadingModel.value) return "loading-model";
    if (connecting.value) return "connecting";
    if (!callActive.value) return "idle";
    if (muted.value) return "muted";
    if (calibrating.value) return "calibrating";
    if (userSpeaking.value) return "user-speaking";
    if (transcriptionsInFlight.value > 0) return "transcribing";
    if (assistantSpeaking.value) return "assistant-speaking";
    if (chat.isStreaming) return "thinking";
    return "listening";
  });

  const statusLabel = computed(() => {
    switch (phase.value) {
      case "loading-model":
        return "Loading realtime model";
      case "connecting":
        return isNativeMode.value
          ? "Connecting to realtime server"
          : "Preparing local voice models";
      case "listening":
        return "Listening";
      case "calibrating":
        return "Learning room noise";
      case "muted":
        return "Microphone muted";
      case "user-speaking":
        return "Listening to you";
      case "transcribing":
        return "Understanding";
      case "thinking":
        return latestAssistant.value?.content
          ? "Preparing speech"
          : "Manifold is thinking";
      case "assistant-speaking":
        return isNativeMode.value
          ? `${nativeProfile.value?.name || "Model"} is speaking`
          : "Manifold is speaking";
      case "error":
        return "Realtime unavailable";
      default:
        return "Ready to start";
    }
  });

  const statusDetail = computed(() => {
    if (error.value) return error.value;
    if (!supported) {
      return "This browser does not expose the microphone APIs required for realtime mode.";
    }
    if (phase.value === "loading-model") {
      return `Initializing ${nativeProfile.value?.name || "the full-duplex model"}. First load can take up to ${sessionParams.value.initTimeoutSeconds || 120}s.`;
    }
    if (!callActive.value) {
      if (isNativeMode.value && nativeProfile.value) {
        return `Full-duplex multimodal session via ${nativeProfile.value.name} (${nativeAdapter.value?.displayName || nativeProfile.value.adapter}).`;
      }
      return "A private, local voice session using Moonshine STT and Supertonic TTS.";
    }
    if (phase.value === "listening") {
      if (isNativeMode.value) {
        return "Microphone is live in full duplex. Speak naturally or interrupt at any time; headphones are recommended to minimize echo.";
      }
      return "Speak naturally. Empty noise won't cut Manifold off; real speech takes the next turn after the current sentence.";
    }
    if (phase.value === "calibrating") {
      return "Stay quiet briefly while Manifold measures the ambient sound.";
    }
    if (phase.value === "user-speaking") {
      return "Your turn will be sent automatically when you pause.";
    }
    if (phase.value === "assistant-speaking") {
      if (isNativeMode.value) {
        return "Full-duplex audio is active. Speak anytime to barge in, or click Interrupt to stop playback.";
      }
      return "Listening while Manifold speaks. Confirmed speech finishes the current sentence, then pivots.";
    }
    return "WebGPU is preferred automatically, with CPU fallback when required.";
  });

  function syncSessionParamsFromProfile(profile: RealtimeProfile | null) {
    if (!profile) return;
    sessionParams.value = {
      duplexMode: profile.duplexMode || "full_duplex",
      inputMode: profile.inputMode || "audio",
      useTts: profile.useTts,
      generateAudio: profile.generateAudio,
      fcDuplex: profile.fcDuplex,
      systemPrompt: profile.systemPrompt || "",
      model: profile.model || "",
      voice: profile.voice || "",
      chunkMs: profile.chunkMs || nativeAdapter.value?.defaultChunkMs || 1000,
      initTimeoutSeconds:
        profile.initTimeoutSeconds ||
        nativeAdapter.value?.defaultInitTimeoutSeconds ||
        120,
      persistTranscript: profile.persistTranscript !== false,
      nonSpokenBudgetsWhileListening: profile.nonSpokenBudgetsWhileListening
        ?.length
        ? [...profile.nonSpokenBudgetsWhileListening]
        : [8],
      nonSpokenBudgetsWhileSpeaking: profile.nonSpokenBudgetsWhileSpeaking
        ?.length
        ? [...profile.nonSpokenBudgetsWhileSpeaking]
        : [8],
      toolPolicy:
        profile.toolPolicy ||
        (profile.toolAllowList && profile.toolAllowList.length > 0
          ? "allow-list"
          : "none"),
      toolSearch: Boolean(profile.toolSearch),
      toolAllowList: Array.isArray(profile.toolAllowList)
        ? [...profile.toolAllowList]
        : [],
    };
    nativeSaveMessage.value = "";
  }

  async function refreshRealtimeSettings() {
    try {
      const res = await fetchRealtimeSettings();
      realtimeRevision.value = res.revision;
      realtimeAdapters.value = res.adapters || [];
      realtimeConfig.value = {
        mode: res.config?.mode === "native" ? "native" : "cascaded",
        activeProfileId: res.config?.activeProfileId || "",
        profiles: res.config?.profiles || [],
      };
      if (
        !callActive.value &&
        !connecting.value &&
        realtimeConfig.value.mode === "native" &&
        realtimeConfig.value.activeProfileId &&
        realtimeConfig.value.profiles.some(
          (p) => p.id === realtimeConfig.value.activeProfileId,
        )
      ) {
        selectedEngine.value = `profile:${realtimeConfig.value.activeProfileId}`;
      }
      syncSessionParamsFromProfile(nativeProfile.value);
    } catch {
      // Realtime settings endpoint may be absent in browser-only test environments.
    }
  }

  function selectEngine(engine: string) {
    if (callActive.value || connecting.value) return;
    error.value = "";
    selectedEngine.value = engine || "cascaded";
    syncSessionParamsFromProfile(nativeProfile.value);
  }

  function resetSessionParams() {
    syncSessionParamsFromProfile(nativeProfile.value);
  }

  async function saveSessionParamsToProfile() {
    const prof = nativeProfile.value;
    if (!prof || nativeSavingProfile.value) return;
    nativeSavingProfile.value = true;
    nativeSaveMessage.value = "";
    try {
      const nextProfiles = realtimeConfig.value.profiles.map((item) => {
        if (item.id !== prof.id) return item;
        return {
          ...item,
          duplexMode: (sessionParams.value.duplexMode ||
            item.duplexMode ||
            "full_duplex") as RealtimeDuplexMode,
          inputMode: (sessionParams.value.inputMode ||
            item.inputMode ||
            "audio") as RealtimeInputMode,
          useTts:
            sessionParams.value.useTts !== undefined
              ? sessionParams.value.useTts
              : item.useTts,
          generateAudio:
            sessionParams.value.generateAudio !== undefined
              ? sessionParams.value.generateAudio
              : item.generateAudio,
          fcDuplex:
            sessionParams.value.fcDuplex !== undefined
              ? sessionParams.value.fcDuplex
              : item.fcDuplex,
          systemPrompt: sessionParams.value.systemPrompt ?? item.systemPrompt,
          model: sessionParams.value.model ?? item.model,
          voice: sessionParams.value.voice ?? item.voice,
          chunkMs: sessionParams.value.chunkMs || item.chunkMs,
          initTimeoutSeconds:
            sessionParams.value.initTimeoutSeconds || item.initTimeoutSeconds,
          persistTranscript:
            sessionParams.value.persistTranscript !== false,
          nonSpokenBudgetsWhileListening:
            sessionParams.value.nonSpokenBudgetsWhileListening,
          nonSpokenBudgetsWhileSpeaking:
            sessionParams.value.nonSpokenBudgetsWhileSpeaking,
          toolPolicy: sessionParams.value.toolPolicy || item.toolPolicy || "none",
          toolSearch:
            sessionParams.value.toolPolicy !== "none" &&
            Boolean(sessionParams.value.toolSearch),
          toolAllowList:
            sessionParams.value.toolPolicy === "allow-list"
              ? sessionParams.value.toolAllowList || item.toolAllowList || []
              : [],
        };
      });
      const res = await saveRealtimeSettings(realtimeRevision.value, {
        ...realtimeConfig.value,
        profiles: nextProfiles,
      });
      realtimeRevision.value = res.revision;
      realtimeConfig.value = res.config;
      syncSessionParamsFromProfile(nativeProfile.value);
      nativeSaveMessage.value = "Saved to profile";
    } catch (saveErr) {
      nativeSaveMessage.value = messageForError(
        saveErr,
        "Could not save profile.",
      );
    } finally {
      nativeSavingProfile.value = false;
    }
  }

  async function toggleCamera() {
    cameraError.value = "";
    if (cameraEnabled.value) {
      cameraSampler.stop();
      cameraEnabled.value = false;
      return;
    }
    try {
      await cameraSampler.start();
      cameraEnabled.value = true;
    } catch (camErr) {
      cameraError.value = messageForError(
        camErr,
        "Could not access the camera.",
      );
      cameraEnabled.value = false;
    }
  }

  onMounted(async () => {
    navigator.mediaDevices?.addEventListener?.(
      "devicechange",
      refreshAudioInputs,
    );
    void refreshResponders();
    void refreshRealtimeSettings();
    await refreshAudioInputs();
    try {
      await chat.init();
    } catch (loadError) {
      error.value = messageForError(loadError, "Could not load conversations.");
    }
  });

  const visibility = watchMicrophoneVisibility(() => {
    if (connecting.value || callActive.value)
      void endCall({ cancelResponse: false });
  });
  onBeforeUnmount(() => {
    visibility.dispose();
    navigator.mediaDevices?.removeEventListener?.(
      "devicechange",
      refreshAudioInputs,
    );
    void endCall({ cancelResponse: false });
  });

  async function startCall() {
    if (
      !supported ||
      !visibility.visible() ||
      callActive.value ||
      connecting.value
    )
      return;
    const generation = ++callGeneration;
    error.value = "";
    liveTranscript.value = "";
    audioMetrics.value = emptyAudioMetrics();
    connecting.value = true;
    try {
      // Create/resume the playback context while this is still a direct user
      // gesture so the first spoken response is never blocked by autoplay.
      await tts.unlockAudio();
      if (generation !== callGeneration) return;
      if (!activeSessionId.value) {
        await chat.createSession("Realtime call");
      }
      if (generation !== callGeneration) return;
      const sessionId = activeSessionId.value;
      if (!sessionId) throw new Error("No conversation is available.");

      if (isNativeMode.value && nativeProfile.value) {
        await startNativeCall(generation, sessionId, nativeProfile.value);
        return;
      }

      ttsWasEnabled = tts.isEnabledForSession(sessionId);
      realtimeSessionId = sessionId;
      tts.setRealtimeSession(sessionId, true);
      // Model warmup runs beside microphone setup. Listening should not wait
      // for TTS initialization, and the streamer will await readiness itself.
      void tts.setSessionEnabled(sessionId, true);
      await openMicrophone(generation);
      if (generation !== callGeneration) return;
      callActive.value = true;
      beginCalibration(INITIAL_CALIBRATION_FRAMES);
    } catch (startError) {
      if (generation !== callGeneration) return;
      nativeLoadingModel.value = false;
      cameraSampler.stop();
      cameraEnabled.value = false;
      nativeSessionInputMode.value = "audio";
      await cleanupAudio();
      if (generation !== callGeneration) return;
      const sessionId = realtimeSessionId;
      realtimeSessionId = null;
      if (sessionId) {
        tts.setRealtimeSession(sessionId, false);
        if (!ttsWasEnabled) await tts.setSessionEnabled(sessionId, false);
      }
      if (generation === callGeneration) {
        error.value = messageForError(
          startError,
          "Could not start the realtime conversation.",
        );
      }
    } finally {
      if (generation === callGeneration) connecting.value = false;
    }
  }

  async function startNativeCall(
    generation: number,
    chatSessionId: string,
    profile: RealtimeProfile,
  ) {
    realtimeSessionId = chatSessionId;
    nativeLiveTurns.value = [];
    nativeToolCalls.value = [];
    nativeAssistantTurnId = null;
    nativeUserTurnId = null;
    nativeChunkFrames = [];
    nativeChunkSamples = 0;
    nativeChunkIndex = 0;
    nativePendingQueue = [];
    nativeSending = false;
    nativeLoadingModel.value = true;

    await openMicrophone(generation);
    if (generation !== callGeneration) return;
    if (audioContext) {
      nativePlayer = new NativeAudioPlayer({
        onStateChange: (speaking, level) => {
          nativeAssistantSpeaking.value = speaking;
          if (speaking) {
            audioLevel.value = Math.max(audioLevel.value * 0.5, level);
          }
        },
      });
      await nativePlayer.init(audioContext);
    }
    if (generation !== callGeneration) return;

    cameraError.value = "";
    let effectiveInputMode: "audio" | "audio_video" =
      sessionParams.value.inputMode === "audio_video" ? "audio_video" : "audio";
    if (effectiveInputMode === "audio_video") {
      try {
        await cameraSampler.start();
        cameraEnabled.value = true;
      } catch (camErr) {
        cameraError.value = messageForError(
          camErr,
          "Could not access camera; continuing with audio only.",
        );
        cameraEnabled.value = false;
        effectiveInputMode = "audio";
      }
    } else {
      cameraSampler.stop();
      cameraEnabled.value = false;
    }
    if (generation !== callGeneration) {
      cameraSampler.stop();
      cameraEnabled.value = false;
      return;
    }
    nativeSessionInputMode.value = effectiveInputMode;

    const overrides: RealtimeSessionOverrides = {
      duplexMode: sessionParams.value.duplexMode,
      inputMode: effectiveInputMode,
      useTts: sessionParams.value.useTts,
      generateAudio: sessionParams.value.generateAudio,
      fcDuplex: sessionParams.value.fcDuplex,
      systemPrompt: sessionParams.value.systemPrompt,
      model: sessionParams.value.model || undefined,
      voice: sessionParams.value.voice || undefined,
      chunkMs: sessionParams.value.chunkMs,
      initTimeoutSeconds: sessionParams.value.initTimeoutSeconds,
      persistTranscript: sessionParams.value.persistTranscript,
      nonSpokenBudgetsWhileListening: nativeAdapter.value?.capabilities
        .supportsBudgets
        ? sessionParams.value.nonSpokenBudgetsWhileListening
        : undefined,
      nonSpokenBudgetsWhileSpeaking: nativeAdapter.value?.capabilities
        .supportsBudgets
        ? sessionParams.value.nonSpokenBudgetsWhileSpeaking
        : undefined,
      toolPolicy: sessionParams.value.toolPolicy,
      toolSearch:
        sessionParams.value.toolPolicy !== "none" &&
        Boolean(sessionParams.value.toolSearch),
      toolAllowList:
        sessionParams.value.toolPolicy === "allow-list"
          ? sessionParams.value.toolAllowList
          : [],
    };

    const info = await startRealtimeSession({
      chatSessionId,
      profileId: profile.id,
      overrides,
    });
    if (generation !== callGeneration) {
      void closeRealtimeSession(info.sessionId).catch(() => undefined);
      return;
    }
    nativeSession = info;
    callActive.value = true;
    connecting.value = false;

    const abort = new AbortController();
    nativeStreamAbort = abort;
    void runNativeEventLoop(info, generation, abort.signal);
  }

  async function runNativeEventLoop(
    info: RealtimeSessionInfo,
    generation: number,
    signal: AbortSignal,
  ) {
    try {
      await streamRealtimeEvents(
        info.sessionId,
        (ev) => handleNativeEvent(ev, info, generation),
        signal,
      );
    } catch (streamErr) {
      if (
        generation === callGeneration &&
        callActive.value &&
        !signal.aborted
      ) {
        error.value = messageForError(
          streamErr,
          "Realtime event stream disconnected.",
        );
      }
    } finally {
      if (generation === callGeneration && callActive.value) {
        await endCall({ cancelResponse: false });
      }
    }
  }

  function handleNativeEvent(
    ev: RealtimeStreamEvent,
    info: RealtimeSessionInfo,
    generation: number,
  ) {
    if (generation !== callGeneration) return;
    switch (ev.type) {
      case "session.state":
        if (ev.state === "loading_model" || ev.state === "connecting") {
          nativeLoadingModel.value = true;
        } else if (ev.state === "ready") {
          nativeLoadingModel.value = false;
        }
        break;
      case "audio.delta":
        nativeLoadingModel.value = false;
        if (ev.audio && nativePlayer) {
          const enc: NativeAudioEncoding =
            ev.encoding || info.outputAudioFormat.encoding || "f32le";
          const rate =
            ev.sampleRate || info.outputAudioFormat.sampleRate || 24_000;
          nativePlayer.push(ev.audio, enc, rate);
        }
        break;
      case "text.delta":
        nativeLoadingModel.value = false;
        if (ev.text) {
          if (ev.role === "user") {
            liveTranscript.value = ev.text;
            appendNativeTurn("user", ev.text);
          } else if (!ev.kind || ev.kind === "spoken") {
            appendNativeTurn("assistant", ev.text);
          }
        }
        break;
      case "turn.state":
        if (ev.state === "interrupted") {
          nativePlayer?.flush();
          finalizeNativeTurn("assistant", true);
        } else if (ev.state === "listening") {
          finalizeNativeTurn("assistant", false);
          finalizeNativeTurn("user", false);
        }
        break;
      case "tool.call":
        if (ev.toolName) {
          recordNativeToolCall(
            ev.callId || `tc-${Date.now()}`,
            ev.toolName,
            "running",
          );
        }
        break;
      case "tool.result":
        if (ev.toolName || ev.callId) {
          recordNativeToolCall(
            ev.callId || `tc-${Date.now()}`,
            ev.toolName || "tool",
            ev.isError ? "error" : "done",
          );
        }
        break;
      case "error":
        if (ev.reason) error.value = ev.reason;
        break;
      case "session.closed":
        nativeLoadingModel.value = false;
        if (ev.reason && ev.reason !== "Session closed" && ev.reason !== "Session ended") {
          error.value = ev.reason;
        }
        break;
    }
  }

  function recordNativeToolCall(
    id: string,
    name: string,
    status: RealtimeToolActivity["status"],
  ) {
    const idx = nativeToolCalls.value.findIndex((item) => item.id === id);
    if (idx >= 0) {
      nativeToolCalls.value.splice(idx, 1, {
        ...nativeToolCalls.value[idx],
        name: name || nativeToolCalls.value[idx].name,
        status,
      });
      return;
    }
    nativeToolCalls.value = [
      ...nativeToolCalls.value.slice(-9),
      { id, name, status },
    ];
  }

  function appendNativeTurn(role: "user" | "assistant", delta: string) {
    const activeId =
      role === "assistant" ? nativeAssistantTurnId : nativeUserTurnId;
    if (activeId) {
      const idx = nativeLiveTurns.value.findIndex((m) => m.id === activeId);
      if (idx >= 0) {
        const existing = nativeLiveTurns.value[idx];
        nativeLiveTurns.value.splice(idx, 1, {
          ...existing,
          content: existing.content + delta,
        });
        return;
      }
    }
    const id = `rt-live-${role}-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
    if (role === "assistant") {
      nativeAssistantTurnId = id;
    } else {
      nativeUserTurnId = id;
    }
    nativeLiveTurns.value = [
      ...nativeLiveTurns.value,
      {
        id,
        role,
        content: delta,
        createdAt: new Date().toISOString(),
        streaming: true,
      },
    ];
  }

  function finalizeNativeTurn(role: "user" | "assistant", interrupted: boolean) {
    const activeId =
      role === "assistant" ? nativeAssistantTurnId : nativeUserTurnId;
    if (!activeId) return;
    if (role === "assistant") nativeAssistantTurnId = null;
    else nativeUserTurnId = null;
    const idx = nativeLiveTurns.value.findIndex((m) => m.id === activeId);
    if (idx >= 0) {
      nativeLiveTurns.value.splice(idx, 1, {
        ...nativeLiveTurns.value[idx],
        streaming: false,
        interrupted: interrupted || nativeLiveTurns.value[idx].interrupted,
      });
    }
  }

  function enqueueNativeAudioFrame(frame: Float32Array, isMuted: boolean) {
    const info = nativeSession;
    if (!info || nativeLoadingModel.value) return;
    if (isMuted && !info.capabilities.requiresSilenceSync) return;

    const samples = isMuted ? new Float32Array(frame.length) : new Float32Array(frame);
    nativeChunkFrames.push(samples);
    nativeChunkSamples += samples.length;

    const chunkMs = info.inputAudioFormat.chunkMs || 1000;
    const neededSamples = Math.max(
      1,
      Math.round((inputSampleRate * chunkMs) / 1000),
    );
    if (nativeChunkSamples < neededSamples) return;

    const merged = mergeAudioFrames(nativeChunkFrames);
    nativeChunkFrames = [];
    nativeChunkSamples = 0;

    const targetRate = info.inputAudioFormat.sampleRate || 16_000;
    const resampled = resampleLinear(merged, inputSampleRate, targetRate);
    const encoding = info.inputAudioFormat.encoding || "f32le";
    const chunk: RealtimeInputChunk = {
      inputId: `mic-${nativeChunkIndex++}`,
      audio: encodeAudioChunk(resampled, encoding),
      sampleRate: targetRate,
    };
    if (
      cameraEnabled.value &&
      nativeSessionInputMode.value === "audio_video"
    ) {
      const snap = cameraSampler.captureJPEG();
      if (snap) {
        chunk.image = snap.base64;
        chunk.imageMime = snap.mime;
      }
    }

    // Drop-oldest bounded queue matching llama.cpp-omni reference client (max 3).
    while (nativePendingQueue.length >= 3) {
      nativePendingQueue.shift();
    }
    nativePendingQueue.push(chunk);
    void drainNativeInputQueue(info.sessionId, callGeneration);
  }

  async function drainNativeInputQueue(sessionId: string, generation: number) {
    if (nativeSending) return;
    nativeSending = true;
    try {
      while (nativePendingQueue.length > 0) {
        if (generation !== callGeneration || !nativeSession) break;
        const next = nativePendingQueue.shift();
        if (!next) break;
        try {
          await sendRealtimeInput(sessionId, next, nativeStreamAbort?.signal);
        } catch (sendErr) {
          if (generation === callGeneration && callActive.value && !nativeStreamAbort?.signal.aborted) {
            console.warn("Realtime input send failed", sendErr);
          }
          break;
        }
      }
    } finally {
      nativeSending = false;
    }
  }

  async function endCall(
    options: { cancelResponse?: boolean } = { cancelResponse: true },
  ) {
    callGeneration += 1;
    transcriptionQueue.cancel();
    transcriptionsInFlight.value = 0;
    connecting.value = false;
    nativeLoadingModel.value = false;
    nativeAssistantSpeaking.value = false;
    const sessionId = realtimeSessionId;
    realtimeSessionId = null;
    const activeNative = nativeSession;
    nativeSession = null;
    if (nativeStreamAbort) {
      nativeStreamAbort.abort();
      nativeStreamAbort = null;
    }
    nativeChunkFrames = [];
    nativeChunkSamples = 0;
    nativePendingQueue = [];
    nativePlayer?.close();
    nativePlayer = null;
    cameraSampler.stop();
    cameraEnabled.value = false;
    nativeSessionInputMode.value = "audio";
    callActive.value = false;
    muted.value = false;
    userSpeaking.value = false;
    audioLevel.value = 0;
    calibrating.value = false;
    calibrationProgress.value = 0;
    detector.reset();
    preRoll = [];
    utteranceFrames = [];
    collectingUtterance = false;
    const closing = cleanupAudio();

    if (activeNative) {
      await closeRealtimeSession(activeNative.sessionId).catch(() => undefined);
      nativeLiveTurns.value = [];
      nativeToolCalls.value = [];
      nativeAssistantTurnId = null;
      nativeUserTurnId = null;
      if (sessionId && sessionParams.value.persistTranscript !== false) {
        chat.selectSession(sessionId);
      }
    } else if (sessionId) {
      if (
        options.cancelResponse !== false &&
        chat.isSessionStreaming(sessionId)
      ) {
        chat.stopStreaming(sessionId, {
          reason: "Realtime call ended",
          markAsError: false,
        });
      }
      tts.stopSession(sessionId);
      tts.setRealtimeSession(sessionId, false);
      if (!ttsWasEnabled) await tts.setSessionEnabled(sessionId, false);
    }
    await closing;
  }

  function toggleMuted() {
    if (!callActive.value) return;
    muted.value = !muted.value;
    for (const track of mediaStream?.getAudioTracks() || []) {
      track.enabled = !muted.value;
    }
    if (muted.value) {
      detector.reset();
      calibrating.value = false;
      calibrationProgress.value = 0;
      preRoll = [];
      utteranceFrames = [];
      collectingUtterance = false;
      userSpeaking.value = false;
      audioLevel.value = 0;
    } else {
      beginCalibration(INITIAL_CALIBRATION_FRAMES);
    }
  }

  async function createNewConversation() {
    if (callActive.value || connecting.value) await endCall();
    error.value = "";
    await chat.createSession("Realtime call");
  }

  function selectConversation(sessionId: string) {
    if (callActive.value || connecting.value || !sessionId) return;
    error.value = "";
    chat.selectSession(sessionId);
  }

  async function refreshResponders() {
    respondersLoading.value = true;
    responderError.value = "";
    const [agentResult, teamResult] = await Promise.allSettled([
      listAgents(),
      listTeams(),
    ]);
    agents.value =
      agentResult.status === "fulfilled" &&
      Array.isArray(agentResult.value)
        ? agentResult.value
        : [];
    teams.value =
      teamResult.status === "fulfilled" && Array.isArray(teamResult.value)
        ? teamResult.value
        : [];
    if (
      agentResult.status === "rejected" ||
      teamResult.status === "rejected"
    ) {
      responderError.value = "Some responders could not be loaded.";
    }
    respondersLoading.value = false;
  }

  async function setResponder(target: string) {
    const sessionId = activeSessionId.value;
    if (
      !sessionId ||
      !target ||
      callActive.value ||
      connecting.value ||
      responderUpdating.value
    ) {
      return;
    }

    const separator = target.indexOf(":");
    const kind = separator >= 0 ? target.slice(0, separator) : "";
    const name = separator >= 0 ? target.slice(separator + 1).trim() : "";
    if (!name || (kind !== "agent" && kind !== "team")) return;

    responderUpdating.value = true;
    responderError.value = "";
    try {
      await chat.updateSessionActiveTarget(
        sessionId,
        kind === "team" ? "orchestrator" : name,
        kind === "team" ? name : "",
      );
    } catch (updateError) {
      responderError.value = messageForError(
        updateError,
        "Could not change the realtime responder.",
      );
    } finally {
      responderUpdating.value = false;
    }
  }

  function setInputDevice(deviceId: string) {
    if (callActive.value || connecting.value) return;
    audioSettings.value = { ...audioSettings.value, inputDeviceId: deviceId };
    persistAudioSettings();
  }

  function setSuppressionMode(mode: NoiseSuppressionMode) {
    if (callActive.value || connecting.value) return;
    audioSettings.value = { ...audioSettings.value, suppressionMode: mode };
    persistAudioSettings();
  }

  function setAutoGainControl(enabled: boolean) {
    if (callActive.value || connecting.value) return;
    audioSettings.value = { ...audioSettings.value, autoGainControl: enabled };
    persistAudioSettings();
  }

  function calibrateRoomNoise() {
    if (!callActive.value || phase.value !== "listening") return;
    preRoll = [];
    utteranceFrames = [];
    collectingUtterance = false;
    userSpeaking.value = false;
    beginCalibration(MANUAL_CALIBRATION_FRAMES);
  }

  function beginCalibration(frames: number) {
    calibrationTotalFrames = frames;
    calibrating.value = true;
    calibrationProgress.value = 0;
    detector.calibrate(frames);
    captureNode?.port.postMessage({ type: "calibrate", frames });
  }

  function persistAudioSettings() {
    saveRealtimeAudioSettings(audioSettings.value);
  }

  async function refreshAudioInputs() {
    if (!navigator.mediaDevices?.enumerateDevices) return;
    try {
      const devices = await navigator.mediaDevices.enumerateDevices();
      audioInputs.value = devices.filter(
        (device) => device.kind === "audioinput",
      );
      if (
        audioSettings.value.inputDeviceId &&
        !audioInputs.value.some(
          (device) => device.deviceId === audioSettings.value.inputDeviceId,
        )
      ) {
        audioSettings.value = { ...audioSettings.value, inputDeviceId: "" };
        persistAudioSettings();
      }
    } catch {
      audioInputs.value = [];
    }
  }

  function interruptAssistant() {
    if (nativeSession) {
      nativePlayer?.flush();
      void interruptRealtimeSession(nativeSession.sessionId).catch(
        () => undefined,
      );
      return;
    }
    const sessionId = activeSessionId.value;
    if (!sessionId) return;
    tts.stopSession(sessionId);
    // A pending input request is already waiting for the user's answer. Keep
    // that run alive so the transcript can be submitted to the request.
    if (
      chat.isSessionStreaming(sessionId) &&
      !latestPendingInputRequest(messages.value)
    ) {
      chat.stopStreaming(sessionId, {
        reason: "Interrupted in realtime",
        markAsError: false,
      });
    }
  }

  /**
   * Confirmed barge-in: stop generating more assistant output, but let the
   * current spoken sentence finish before the next user turn is dispatched.
   */
  async function interruptAssistantGracefully() {
    const sessionId = activeSessionId.value;
    if (!sessionId) return;
    if (
      chat.isSessionStreaming(sessionId) &&
      !latestPendingInputRequest(messages.value)
    ) {
      chat.stopStreaming(sessionId, {
        reason: "Interrupted in realtime",
        markAsError: false,
        drainSpeech: true,
      });
    }
    await tts.finishCurrentSentence(sessionId);
  }

  async function openMicrophone(generation: number) {
    const stream = await openAuthorizedMicrophoneStream(
      {
        audio: buildRealtimeAudioConstraints(
          audioSettings.value,
          captureCapabilities.value,
        ),
      },
      navigator.mediaDevices,
      () => generation === callGeneration && visibility.visible(),
    );
    if (generation !== callGeneration) {
      stream.getTracks().forEach((track) => track.stop());
      return;
    }
    mediaStream = stream;
    const inputTrack = mediaStream.getAudioTracks()[0];
    if (!inputTrack)
      throw new Error("The selected microphone has no audio track.");
    appliedCaptureSettings.value = readAppliedCaptureSettings(inputTrack);
    await refreshAudioInputs();
    if (generation !== callGeneration) return;
    const AudioContextClass = audioContextConstructor();
    if (!AudioContextClass) throw new Error("Web Audio is unavailable.");
    audioContext = createRealtimeAudioContext(AudioContextClass);
    inputSampleRate = audioContext.sampleRate || 48_000;
    await audioContext.audioWorklet.addModule("/realtime-capture-worklet.js");
    if (generation !== callGeneration) return;
    sourceNode = audioContext.createMediaStreamSource(mediaStream);
    captureNode = new AudioWorkletNode(
      audioContext,
      "manifold-realtime-capture",
      {
        numberOfInputs: 1,
        numberOfOutputs: 1,
        outputChannelCount: [1],
        channelCount: Math.min(
          2,
          Math.max(1, appliedCaptureSettings.value?.channelCount || 1),
        ),
        channelCountMode: "max",
      },
    );
    silentGain = audioContext.createGain();
    silentGain.gain.value = 0;
    captureNode.port.onmessage = handleWorkletMessage;
    await connectCapturePipeline(generation);
    if (generation !== callGeneration) return;
    captureNode.connect(silentGain);
    silentGain.connect(audioContext.destination);
    await audioContext.resume();
  }

  async function connectCapturePipeline(generation: number) {
    if (!audioContext || !sourceNode || !captureNode) return;
    const useRnnoise = shouldUseRnnoise(
      audioSettings.value,
      appliedCaptureSettings.value,
    );
    if (!useRnnoise) {
      denoiserStatus.value = "off";
      denoiserMessage.value = "";
      sourceNode.connect(captureNode);
      return;
    }
    if (audioContext.sampleRate !== 48_000) {
      denoiserStatus.value = "fallback";
      denoiserMessage.value =
        "RNNoise requires 48 kHz capture; direct capture fallback is active.";
      sourceNode.connect(captureNode);
      return;
    }

    denoiserStatus.value = "loading";
    try {
      const { loadRnnoise, RnnoiseWorkletNode } =
        await import("@sapphi-red/web-noise-suppressor");
      if (generation !== callGeneration) return;
      const wasmBinary = await loadRnnoise({
        url: rnnoiseWasmPath,
        simdUrl: rnnoiseWasmSimdPath,
      });
      if (generation !== callGeneration) return;
      await audioContext.audioWorklet.addModule(rnnoiseWorkletPath);
      if (generation !== callGeneration) return;
      rnnoiseNode = new RnnoiseWorkletNode(audioContext, {
        wasmBinary,
        maxChannels: Math.min(
          2,
          Math.max(1, appliedCaptureSettings.value?.channelCount || 1),
        ),
      });
      rnnoiseNode.onprocessorerror = () => {
        if (generation !== callGeneration) return;
        fallbackFromRnnoise(
          "RNNoise stopped unexpectedly; direct capture fallback is active.",
        );
      };
      sourceNode.connect(rnnoiseNode);
      rnnoiseNode.connect(captureNode);
      denoiserStatus.value = "active";
      denoiserMessage.value = "";
    } catch (denoiserError) {
      if (generation !== callGeneration) return;
      console.warn("RNNoise initialization failed", denoiserError);
      const message =
        "RNNoise could not initialize; direct capture fallback is active.";
      if (rnnoiseNode) {
        fallbackFromRnnoise(message);
      } else {
        denoiserStatus.value = "fallback";
        denoiserMessage.value = message;
        sourceNode.connect(captureNode);
      }
    }
  }

  function fallbackFromRnnoise(message: string) {
    if (!sourceNode || !captureNode || !rnnoiseNode) return;
    const failedNode = rnnoiseNode;
    rnnoiseNode = null;
    try {
      sourceNode.disconnect(failedNode);
    } catch (fallbackError) {
      console.warn("RNNoise source disconnection failed", fallbackError);
    }
    try {
      failedNode.disconnect();
      failedNode.destroy();
    } catch (fallbackError) {
      console.warn("RNNoise cleanup failed", fallbackError);
    }
    try {
      sourceNode.connect(captureNode);
    } catch (fallbackError) {
      console.warn("RNNoise fallback connection failed", fallbackError);
    }
    denoiserStatus.value = "fallback";
    denoiserMessage.value = message;
  }

  function handleWorkletMessage(event: MessageEvent<unknown>) {
    if (!callActive.value) return;
    if (!event.data || typeof event.data !== "object") return;
    const data = event.data as RealtimeWorkletAudioMessage;
    if (data.type !== "audio" || !(data.samples instanceof Float32Array)) {
      return;
    }
    if (isNativeMode.value) {
      if (!muted.value) {
        updateAudioMetrics(data, data.rejectedNoise === true);
        if (!nativeAssistantSpeaking.value) {
          let sumSq = 0;
          for (const sample of data.samples) sumSq += sample * sample;
          const rms = Math.sqrt(sumSq / Math.max(1, data.samples.length));
          audioLevel.value = Math.min(1, rms * 10);
        }
      }
      enqueueNativeAudioFrame(data.samples, muted.value);
      return;
    }
    if (muted.value) return;
    processAudioFrame(data.samples, data);
  }

  function processAudioFrame(
    frame: Float32Array,
    metrics: RealtimeWorkletAudioMessage,
  ) {
    const update = detector.process(frame, {
      speechProbability: finiteNumber(metrics.speechProbability),
      noiseFloor: finiteNumber(metrics.noiseFloor),
      snrDb: finiteNumber(metrics.snrDb),
    });
    updateAudioMetrics(metrics, update.rejectedNoise);
    audioLevel.value = Math.min(
      1,
      update.level / Math.max(update.threshold * 2, 0.025),
    );
    if (calibrating.value) {
      const remaining = detector.calibrationRemaining;
      calibrationProgress.value = Math.min(
        1,
        1 - remaining / Math.max(1, calibrationTotalFrames),
      );
      if (remaining === 0) calibrating.value = false;
      return;
    }

    if (!collectingUtterance) {
      preRoll.push(frame);
      if (preRoll.length > PRE_ROLL_FRAMES) preRoll.shift();
    } else {
      utteranceFrames.push(frame);
    }

    if (update.event === "speech-start") {
      error.value = "";
      collectingUtterance = true;
      utteranceFrames = [...preRoll];
      preRoll = [];
      userSpeaking.value = true;
      liveTranscript.value = "";
      // Do not barge in yet. Mic listening / VAD false starts must not cut
      // assistant playback — only a non-empty transcript may take the turn.
      return;
    }

    if (
      collectingUtterance &&
      (update.event === "speech-end" ||
        utteranceFrames.length >= MAX_UTTERANCE_FRAMES)
    ) {
      const completedFrames = utteranceFrames;
      utteranceFrames = [];
      collectingUtterance = false;
      userSpeaking.value = false;
      detector.resetSpeechState();
      queueTranscription(completedFrames);
    }
  }

  function updateAudioMetrics(
    metrics: RealtimeWorkletAudioMessage,
    rejectedNoise: boolean,
  ) {
    const current = audioMetrics.value;
    const processingMs = finiteNumber(metrics.processingMs) || 0;
    const deadlineMiss = processingMs > WORKLET_DEADLINE_MS;
    consecutiveDeadlineMisses = deadlineMiss
      ? consecutiveDeadlineMisses + 1
      : 0;
    const rejectedEvent = rejectedNoise && !previousRejectedNoise;
    previousRejectedNoise = rejectedNoise;
    audioMetrics.value = {
      framesProcessed: current.framesProcessed + 1,
      rejectedNoiseEvents:
        current.rejectedNoiseEvents + (rejectedEvent ? 1 : 0),
      deadlineMisses: current.deadlineMisses + (deadlineMiss ? 1 : 0),
      noiseFloor: finiteNumber(metrics.noiseFloor) || current.noiseFloor,
      snrDb: finiteNumber(metrics.snrDb) || 0,
      speechProbability: finiteNumber(metrics.speechProbability) || 0,
      processingMs,
      inputChannels: finiteNumber(metrics.channels) || 1,
      beamforming: metrics.beamformed === true,
    };
    if (consecutiveDeadlineMisses >= 5 && rnnoiseNode) {
      consecutiveDeadlineMisses = 0;
      fallbackFromRnnoise(
        "Realtime audio repeatedly missed its processing deadline; RNNoise was bypassed.",
      );
    }
  }

  function queueTranscription(frames: Float32Array[]) {
    const trimmed =
      frames.length > TRAILING_SILENCE_FRAMES_TO_DROP
        ? frames.slice(0, -TRAILING_SILENCE_FRAMES_TO_DROP)
        : frames;
    const generation = callGeneration;
    const queued = transcriptionQueue.offer((signal) =>
      transcribeAndDispatch(trimmed, generation, signal),
    );
    if (!queued) {
      error.value =
        "Transcription is busy. Please repeat that turn once it catches up.";
    }
  }

  async function transcribeAndDispatch(
    frames: Float32Array[],
    generation: number,
    signal: AbortSignal,
  ) {
    if (generation !== callGeneration) return;
    if (!frames.length) return;
    transcriptionsInFlight.value += 1;
    try {
      const merged = mergeAudioFrames(frames);
      if (merged.length / inputSampleRate < 0.25) return;
      const audio = resampleLinear(merged, inputSampleRate, TARGET_SAMPLE_RATE);
      const text = await transcribeRealtimeAudio(
        encodePCM16WAV(audio, TARGET_SAMPLE_RATE),
        signal,
      );
      // Empty / rejected STT must not interrupt an in-progress reply.
      if (generation !== callGeneration || !text || !callActive.value) return;
      liveTranscript.value = text;
      await pivotToUserTurn(text, generation);
    } finally {
      if (generation === callGeneration) transcriptionsInFlight.value -= 1;
    }
  }

  async function pivotToUserTurn(text: string, generation: number) {
    const sessionId = activeSessionId.value;
    if (!sessionId || !callActive.value) return;

    const pending = latestPendingInputRequest(messages.value);
    const assistantBusy =
      tts.isSpeakingForSession(sessionId) ||
      (chat.isSessionStreaming(sessionId) && !pending);

    // Real speech only: finish the current sentence, then hand the turn over.
    if (assistantBusy) {
      await interruptAssistantGracefully();
    }

    if (
      !callActive.value ||
      generation !== callGeneration ||
      activeSessionId.value !== sessionId
    )
      return;
    await dispatchTranscript(text);
  }

  async function dispatchTranscript(text: string) {
    const sessionId = activeSessionId.value;
    if (!sessionId || !callActive.value) return;
    const pending = latestPendingInputRequest(messages.value);
    if (pending) {
      await chat.submitInputRequest(
        sessionId,
        pending.messageId,
        pending.request.id,
        text,
      );
      return;
    }

    const session = activeSession.value;
    await chat.sendPrompt(text, [], undefined, {
      projectId: session?.projectId,
      memoryEnabled: session?.memoryEnabled,
      agent: session?.activeTeam ? undefined : session?.activeAgent,
      teamName: session?.activeTeam,
    });
  }

  async function cleanupAudio() {
    if (captureNode) captureNode.port.onmessage = null;
    try {
      sourceNode?.disconnect();
      rnnoiseNode?.disconnect();
      captureNode?.disconnect();
      silentGain?.disconnect();
    } catch {
      // Nodes may already be disconnected during browser teardown.
    }
    try {
      rnnoiseNode?.destroy();
    } catch {
      // The worklet port may already be closed during browser teardown.
    }
    for (const track of mediaStream?.getTracks() || []) track.stop();
    const closing = audioContext;

    mediaStream = null;
    audioContext = null;
    sourceNode = null;
    rnnoiseNode = null;
    captureNode = null;
    silentGain = null;
    appliedCaptureSettings.value = null;
    denoiserStatus.value = "off";
    denoiserMessage.value = "";
    consecutiveDeadlineMisses = 0;
    previousRejectedNoise = false;
    if (closing && closing.state !== "closed") {
      await closing.close().catch(() => undefined);
    }
  }

  return {
    supported,
    callActive,
    connecting,
    muted,
    audioLevel,
    liveTranscript,
    error,
    audioSettings,
    audioInputs,
    captureCapabilities,
    appliedCaptureSettings,
    selectedInputLabel,
    captureCapabilityWarning,
    denoiserStatus,
    denoiserMessage,
    calibrating,
    calibrationProgress,
    audioMetrics,
    availableAgents,
    availableTeams,
    respondersLoading,
    responderUpdating,
    responderError,
    selectedResponder,
    selectedResponderLabel,
    selectedEngine,
    isNativeMode,
    nativeProfiles,
    nativeProfile,
    nativeAdapter,
    sessionParams,
    nativeSavingProfile,
    nativeSaveMessage,
    cameraEnabled,
    cameraError,
    nativeSessionInputMode,
    nativeToolCalls,
    phase,
    statusLabel,
    statusDetail,
    sessions,
    activeSession,
    activeSessionId,
    recentMessages,
    startCall,
    endCall,
    toggleMuted,
    toggleCamera,
    interruptAssistant,
    createNewConversation,
    selectConversation,
    selectEngine,
    resetSessionParams,
    saveSessionParamsToProfile,
    refreshRealtimeSettings,
    setResponder,
    setInputDevice,
    setSuppressionMode,
    setAutoGainControl,
    calibrateRoomNoise,
    refreshAudioInputs,
  };
}

type RealtimeWorkletAudioMessage = {
  type?: unknown;
  samples?: unknown;
  sequence?: unknown;
  channels?: unknown;
  beamformed?: unknown;
  speechProbability?: unknown;
  noiseFloor?: unknown;
  snrDb?: unknown;
  rejectedNoise?: unknown;
  processingMs?: unknown;
};

type RealtimeRnnoiseNode = AudioWorkletNode & { destroy(): void };

function emptyAudioMetrics(): RealtimeAudioMetrics {
  return {
    framesProcessed: 0,
    rejectedNoiseEvents: 0,
    deadlineMisses: 0,
    noiseFloor: 0,
    snrDb: 0,
    speechProbability: 0,
    processingMs: 0,
    inputChannels: 1,
    beamforming: false,
  };
}

function finiteNumber(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value)
    ? value
    : undefined;
}

function audioContextConstructor(): typeof AudioContext | undefined {
  if (typeof window === "undefined") return undefined;
  return (
    window.AudioContext ||
    (
      window as typeof window & {
        webkitAudioContext?: typeof AudioContext;
      }
    ).webkitAudioContext
  );
}

function createRealtimeAudioContext(
  Context: typeof AudioContext,
): AudioContext {
  try {
    return new Context({ latencyHint: "interactive", sampleRate: 48_000 });
  } catch {
    return new Context({ latencyHint: "interactive" });
  }
}

function findLatestMessage(
  messages: ChatMessage[],
  role: ChatMessage["role"],
): ChatMessage | undefined {
  return [...messages].reverse().find((message) => message.role === role);
}

function latestPendingInputRequest(
  messages: ChatMessage[],
): PendingInputRequest | null {
  for (
    let messageIndex = messages.length - 1;
    messageIndex >= 0;
    messageIndex -= 1
  ) {
    const message = messages[messageIndex];
    const request = [...(message.inputRequests || [])]
      .reverse()
      .find(
        (candidate) =>
          candidate.status === "pending" || candidate.status === "error",
      );
    if (request) return { messageId: message.id, request };
  }
  return null;
}

function messageForError(error: unknown, fallback: string): string {
  if (error instanceof DOMException && error.name === "NotAllowedError") {
    return "Microphone access was denied. Allow microphone access and try again.";
  }
  return error instanceof Error && error.message ? error.message : fallback;
}

export type RealtimeConversation = ReturnType<typeof useRealtimeConversation>;
