import { apiClient } from "@/api/clientCore";
import { fetchDesktopStream } from "@/api/desktopStream";
import { readFrames } from "@/api/eventFrames";
import type { NativeAudioEncoding } from "@/lib/realtime/nativeAudio";

export type RealtimeMode = "cascaded" | "native";
export type RealtimeDuplexMode = "full_duplex" | "half_duplex";
export type RealtimeInputMode = "audio" | "audio_video";
export type RealtimeToolPolicy = "none" | "any" | "allow-list";

export interface RealtimeCapabilities {
  fullDuplex: boolean;
  halfDuplex: boolean;
  audioIn: boolean;
  audioOut: boolean;
  videoIn: boolean;
  textIn: boolean;
  toolCalling: boolean;
  explicitInterrupt: boolean;
  requiresSilenceSync: boolean;
  supportsBudgets: boolean;
  requiresCredential: boolean;
  supportsModelField: boolean;
  supportsVoiceField: boolean;
  inputEncodings: NativeAudioEncoding[];
  outputEncodings: NativeAudioEncoding[];
}

export interface RealtimeAdapterDescriptor {
  id: string;
  displayName: string;
  description: string;
  defaultEndpoint: string;
  defaultModel?: string;
  defaultVoice?: string;
  defaultSystemPrompt: string;
  defaultInputSampleRate: number;
  defaultOutputSampleRate: number;
  defaultChunkMs: number;
  defaultInitTimeoutSeconds: number;
  defaultInputEncoding: NativeAudioEncoding;
  defaultOutputEncoding: NativeAudioEncoding;
  capabilities: RealtimeCapabilities;
}

export interface RealtimeProfile {
  id: string;
  name: string;
  adapter: string;
  endpoint: string;
  model?: string;
  voice?: string;
  apiKeySecret?: string;
  duplexMode?: RealtimeDuplexMode;
  inputMode?: RealtimeInputMode;
  useTts: boolean;
  generateAudio: boolean;
  fcDuplex: boolean;
  systemPrompt?: string;
  inputSampleRate?: number;
  outputSampleRate?: number;
  chunkMs?: number;
  initTimeoutSeconds?: number;
  persistTranscript?: boolean;
  nonSpokenBudgetsWhileListening?: number[];
  nonSpokenBudgetsWhileSpeaking?: number[];
  toolPolicy?: RealtimeToolPolicy;
  toolSearch?: boolean;
  toolAllowList?: string[];
  extraParams?: Record<string, unknown>;
}

export interface RealtimeConfig {
  mode: RealtimeMode;
  activeProfileId?: string;
  profiles: RealtimeProfile[];
}

export interface RealtimeSettingsResponse {
  revision: number;
  config: RealtimeConfig;
  adapters: RealtimeAdapterDescriptor[];
}

export interface RealtimeProbeResult {
  ok: boolean;
  engine?: string;
  latencyMs: number;
  detail?: string;
  error?: string;
}

export interface RealtimeAudioFormat {
  encoding: NativeAudioEncoding;
  sampleRate: number;
  channels: number;
  chunkMs?: number;
}

export interface RealtimeSessionInfo {
  sessionId: string;
  chatSessionId?: string;
  profileId?: string;
  adapter: string;
  capabilities: RealtimeCapabilities;
  inputAudioFormat: RealtimeAudioFormat;
  outputAudioFormat: RealtimeAudioFormat;
}

export interface RealtimeSessionOverrides {
  duplexMode?: RealtimeDuplexMode;
  inputMode?: RealtimeInputMode;
  useTts?: boolean;
  generateAudio?: boolean;
  fcDuplex?: boolean;
  systemPrompt?: string;
  model?: string;
  voice?: string;
  chunkMs?: number;
  initTimeoutSeconds?: number;
  persistTranscript?: boolean;
  nonSpokenBudgetsWhileListening?: number[];
  nonSpokenBudgetsWhileSpeaking?: number[];
  toolPolicy?: RealtimeToolPolicy;
  toolSearch?: boolean;
  toolAllowList?: string[];
}

export interface RealtimeInputChunk {
  inputId?: string;
  audio?: string;
  image?: string;
  imageMime?: string;
  text?: string;
  sampleRate?: number;
}

export interface RealtimeStreamEvent {
  type:
    | "session.state"
    | "audio.delta"
    | "text.delta"
    | "turn.state"
    | "tool.call"
    | "tool.result"
    | "session.closed"
    | "error";
  seq?: number;
  state?: string;
  turnId?: string;
  role?: string;
  kind?: string;
  text?: string;
  audio?: string;
  encoding?: NativeAudioEncoding;
  sampleRate?: number;
  callId?: string;
  toolName?: string;
  toolArgs?: string;
  toolOutput?: string;
  isError?: boolean;
  reason?: string;
}

export async function fetchRealtimeSettings(): Promise<RealtimeSettingsResponse> {
  const { data } = await apiClient.get<RealtimeSettingsResponse>(
    "/settings/realtime",
  );
  return data;
}

export async function saveRealtimeSettings(
  revision: number,
  config: RealtimeConfig,
): Promise<RealtimeSettingsResponse> {
  const { data } = await apiClient.put<RealtimeSettingsResponse>(
    "/settings/realtime",
    { revision, config },
  );
  return data;
}

export async function testRealtimeProfile(payload: {
  profileId?: string;
  profile?: RealtimeProfile;
}): Promise<RealtimeProbeResult> {
  const { data } = await apiClient.post<RealtimeProbeResult>(
    "/realtime/test",
    payload,
    { timeout: 15_000 },
  );
  return data;
}

export async function startRealtimeSession(req: {
  chatSessionId?: string;
  profileId: string;
  overrides?: RealtimeSessionOverrides;
}): Promise<RealtimeSessionInfo> {
  const { data } = await apiClient.post<RealtimeSessionInfo>(
    "/realtime/sessions",
    req,
    { timeout: 20_000 },
  );
  return data;
}

export async function sendRealtimeInput(
  sessionId: string,
  chunk: RealtimeInputChunk,
  signal?: AbortSignal,
): Promise<void> {
  await apiClient.post(
    `/realtime/sessions/${encodeURIComponent(sessionId)}/input`,
    chunk,
    { timeout: 10_000, signal },
  );
}

export async function interruptRealtimeSession(
  sessionId: string,
): Promise<void> {
  await apiClient.post(
    `/realtime/sessions/${encodeURIComponent(sessionId)}/interrupt`,
    {},
    { timeout: 5_000 },
  );
}

export async function closeRealtimeSession(sessionId: string): Promise<void> {
  await apiClient.delete(
    `/realtime/sessions/${encodeURIComponent(sessionId)}`,
    { timeout: 8_000 },
  );
}

export async function streamRealtimeEvents(
  sessionId: string,
  onEvent: (event: RealtimeStreamEvent) => void | Promise<void>,
  signal?: AbortSignal,
): Promise<void> {
  const response = await fetchDesktopStream(
    `/api/realtime/sessions/${encodeURIComponent(sessionId)}/events`,
    {
      method: "GET",
      headers: { Accept: "text/event-stream" },
      signal,
    },
  );
  if (!response.ok) {
    const text = await response.text().catch(() => "");
    throw new Error(text.trim() || `Realtime stream failed (${response.status})`);
  }
  if (!response.body) {
    throw new Error("Realtime event stream has no body.");
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  await readFrames(reader, decoder, (value) => {
    if (value && typeof value === "object" && "type" in value) {
      return onEvent(value as RealtimeStreamEvent);
    }
  });
}
