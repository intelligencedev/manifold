import { apiClient } from "@/api/clientCore";

/**
 * The TTS settings a browser client needs but cannot infer. Everything else
 * about speech — endpoint, credential, model, voice, language, extra params —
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
