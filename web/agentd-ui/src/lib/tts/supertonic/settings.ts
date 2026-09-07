import type { TtsStreamChunking } from "@/api/tts";

export const TTS_SETTINGS_STORAGE_KEY = "manifold.ui.supertonic-tts";

/**
 * Client-held TTS state. Every synthesis parameter — engine, endpoint,
 * credential, voice, language, steps, speed — now lives in the server's `tts`
 * config block and is edited in Settings > Integrations > Text to speech, so
 * nothing here describes *how* speech is rendered.
 *
 * What remains is which conversations speak: `defaultEnabled` mirrors the
 * server's `tts.defaultEnabled` (fetched, not edited here), and
 * `sessionEnabled` records the per-conversation toggle, which is a runtime
 * choice rather than configuration.
 */
export type SupertonicTtsSettings = {
  /** Server default for new chat sessions, from GET /tts/settings. */
  defaultEnabled: boolean;
  /**
   * How to split assistant text into speech requests, from the same endpoint.
   * "sentence" speaks each sentence as it arrives; "message" waits for the
   * whole reply so backends that re-derive the voice per request do not drift
   * between sentences.
   */
  streamChunking: TtsStreamChunking;
  /** sessionId -> enabled */
  sessionEnabled: Record<string, boolean>;
};

const DEFAULT_SETTINGS: SupertonicTtsSettings = {
  defaultEnabled: false,
  streamChunking: "sentence",
  sessionEnabled: {},
};

function isClient(): boolean {
  return typeof window !== "undefined" && typeof localStorage !== "undefined";
}

export function defaultSupertonicTtsSettings(): SupertonicTtsSettings {
  return { ...DEFAULT_SETTINGS, sessionEnabled: {} };
}

export function normalizeStreamChunking(value: unknown): TtsStreamChunking {
  return value === "message" ? "message" : "sentence";
}

export function loadSupertonicTtsSettings(): SupertonicTtsSettings {
  if (!isClient()) return defaultSupertonicTtsSettings();
  try {
    const raw = localStorage.getItem(TTS_SETTINGS_STORAGE_KEY);
    if (!raw) return defaultSupertonicTtsSettings();
    const parsed = JSON.parse(raw) as Partial<SupertonicTtsSettings>;
    return normalizeSettings(parsed);
  } catch {
    return defaultSupertonicTtsSettings();
  }
}

export function saveSupertonicTtsSettings(
  settings: SupertonicTtsSettings,
): void {
  if (!isClient()) return;
  localStorage.setItem(
    TTS_SETTINGS_STORAGE_KEY,
    JSON.stringify(normalizeSettings(settings)),
  );
}

/**
 * Reads whatever is in storage into the current shape. Payloads written before
 * the settings moved server-side carry voice/language/steps/speed and imported
 * Voice Builder styles; those keys are dropped rather than migrated, because
 * the server now owns each of them.
 */
export function normalizeSettings(
  input: Partial<SupertonicTtsSettings> | null | undefined,
): SupertonicTtsSettings {
  const base = defaultSupertonicTtsSettings();
  if (!input || typeof input !== "object") return base;

  const sessionEnabled: Record<string, boolean> = {};
  if (input.sessionEnabled && typeof input.sessionEnabled === "object") {
    for (const [sessionId, enabled] of Object.entries(input.sessionEnabled)) {
      if (typeof enabled === "boolean") sessionEnabled[sessionId] = enabled;
    }
  }

  return {
    defaultEnabled: Boolean(input.defaultEnabled),
    streamChunking: normalizeStreamChunking(input.streamChunking),
    sessionEnabled,
  };
}
