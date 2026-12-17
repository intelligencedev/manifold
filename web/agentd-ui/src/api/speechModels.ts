import { apiClient } from "@/api/clientCore";

/** On-device transcription models the app downloads and verifies. */
export type SpeechModelState = "missing" | "downloading" | "ready" | "error";

export type SpeechModel = {
  id: string;
  name: string;
  state: SpeechModelState;
  received: number;
  total: number;
  error?: string;
};

export type SpeechModels = {
  /** Profile folder that holds every managed model. */
  directory: string;
  models: SpeechModel[];
};

const states: SpeechModelState[] = ["missing", "downloading", "ready", "error"];

function count(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) && value > 0
    ? value
    : 0;
}

export function normalizeSpeechModels(data: unknown): SpeechModels {
  const raw = (data ?? {}) as Record<string, unknown>;
  const models = Array.isArray(raw.models) ? raw.models : [];
  return {
    directory: typeof raw.directory === "string" ? raw.directory : "",
    models: models.flatMap((item) => {
      const m = (item ?? {}) as Record<string, unknown>;
      if (typeof m.id !== "string" || !m.id) return [];
      const state = states.includes(m.state as SpeechModelState)
        ? (m.state as SpeechModelState)
        : "missing";
      return [
        {
          id: m.id,
          name: typeof m.name === "string" && m.name ? m.name : m.id,
          state,
          received: count(m.received),
          total: count(m.total),
          ...(typeof m.error === "string" && m.error ? { error: m.error } : {}),
        },
      ];
    }),
  };
}

const path = "/stt/models";

export async function fetchSpeechModels(): Promise<SpeechModels> {
  const { data } = await apiClient.get(path);
  return normalizeSpeechModels(data);
}

export async function downloadSpeechModel(id: string): Promise<SpeechModels> {
  const { data } = await apiClient.post(path, null, { params: { model: id } });
  return normalizeSpeechModels(data);
}

export async function cancelSpeechModel(id: string): Promise<SpeechModels> {
  const { data } = await apiClient.delete(path, {
    params: { model: id, action: "cancel" },
  });
  return normalizeSpeechModels(data);
}

export async function removeSpeechModel(id: string): Promise<SpeechModels> {
  const { data } = await apiClient.delete(path, {
    params: { model: id, action: "remove" },
  });
  return normalizeSpeechModels(data);
}

/** The server's user-facing message, or a generic fallback. */
export function speechModelError(error: unknown): string {
  const message = (error as { response?: { data?: { error?: unknown } } })
    ?.response?.data?.error;
  return typeof message === "string" && message
    ? message
    : "The speech model request failed. Retry, or check the app log.";
}
