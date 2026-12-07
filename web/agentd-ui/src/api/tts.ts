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

/**
 * What the Text to speech settings panel needs to configure the in-process
 * `born` engine: where a Supertonic model directory is and which voices it
 * ships. Discovery is server-side because the path is a server-local path.
 */
export async function prepareBorn(start: boolean) {
  type Preparation = { state: "idle" | "downloading" | "ready" | "error"; error?: string; received: number; total: number };
  const path = "/tts/born/prepare";
  const response = start ? await apiClient.post<Preparation>(path) : await apiClient.get<Preparation>(path);
  return response.data;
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
