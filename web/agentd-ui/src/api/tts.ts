import { apiClient } from "@/api/clientCore";

/**
 * The TTS settings a browser client needs but cannot infer. Everything else
 * about speech — engine, endpoint, credential, voice, language, steps, speed —
 * is server-side config, edited in Settings > Integrations > Text to speech.
 */
export type TtsStreamChunking = "sentence" | "message";

export type TtsSettings = {
  /** Server default for whether new conversations speak. */
  defaultEnabled: boolean;
  /** How the client splits assistant text into speech requests. */
  streamChunking: TtsStreamChunking;
};

export async function fetchTtsSettings(): Promise<TtsSettings> {
  const { data } = await apiClient.get<TtsSettings>("/tts/settings");
  return {
    defaultEnabled: Boolean(data?.defaultEnabled),
    streamChunking: data?.streamChunking === "message" ? "message" : "sentence",
  };
}

export type VoiceAssetAction = "status" | "install" | "cancel" | "remove";
export type VoiceAssetState = {
  state: "idle" | "downloading" | "ready" | "error";
  error?: string;
  received: number;
  total: number;
  stored: number;
};

export async function voiceAssets(action: VoiceAssetAction) {
  const path = "/tts/born/prepare";
  if (action === "status")
    return (await apiClient.get<VoiceAssetState>(path)).data;
  if (action === "install")
    return (await apiClient.post<VoiceAssetState>(path)).data;
  return (await apiClient.delete<VoiceAssetState>(path, { params: { action } }))
    .data;
}

export type TtsBornInfo = {
  modelDir: string;
  /** "configured" (tts.modelDir), "discovered", or "" when none was found. */
  source: string;
  voices: string[];
  ready: boolean;
  problem?: string;
};

export async function fetchTtsBornInfo(): Promise<TtsBornInfo> {
  const { data } = await apiClient.get<TtsBornInfo>("/tts/born");
  return {
    modelDir: data?.modelDir ?? "",
    source: data?.source ?? "",
    voices: Array.isArray(data?.voices) ? data.voices : [],
    ready: Boolean(data?.ready),
    problem: data?.problem ?? "",
  };
}
