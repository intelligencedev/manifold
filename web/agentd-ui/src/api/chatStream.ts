import { readEventStream } from "./chatFrames";
export { extractEventPayload } from "./chatFrames";
import type { Agent } from "./client";
import { apiClient } from "./clientCore";
import { fetchDesktopStream } from "@/api/desktopStream";
import type { ChatFinalEvent, ChatStreamEvent } from "./chatEvents";
export type * from "./chatEvents";

export interface StreamAgentRunOptions {
  prompt: string;
  sessionId?: string;
  userMessageId?: string;
  assistantMessageId?: string;
  fetchImpl?: typeof fetch;
  signal?: AbortSignal;
  onEvent: (event: ChatStreamEvent) => void;
  agent?: string;
  teamName?: string;
  projectId?: string;
  /** Runs the named skill. A skill declaring state mode switches the run to the
   * SKILL.state loop, where an execution state replaces the transcript. */
  skillId?: string;
  chromeOnly?: boolean;
  memoryEnabled?: boolean;
  evolvingMemoryEnabled?: boolean;
  beliefMemoryEnabled?: boolean;
  image?: boolean;
  imageSize?: string;
}

export interface ChatRunStartResponse {
  run_id: string;
  session_id: string;
  user_message_id: string;
  assistant_message_id: string;
  status: string;
}

export interface ChatRunSummary {
  run_id: string;
  session_id: string;
  user_message_id?: string;
  assistant_message_id?: string;
  status: string;
  error?: string;
  created_at?: string;
  updated_at?: string;
  last_sequence?: number;
  last_retry_sequence?: number;
}

export interface ChatRunResumeResponse {
  run_id: string;
  status: string;
  retried?: boolean;
  last_sequence?: number;
  last_retry_sequence?: number;
}

const runEndpoint = "/agent/run";
const chatRunsEndpoint = "/api/chat/runs";
const visionEndpoint = "/agent/vision";

function chatTargetURL(
  endpoint: string,
  agent?: string,
  teamName?: string,
): string {
  const params = new URLSearchParams();
  const trimmedAgent = agent?.trim();
  if (trimmedAgent && trimmedAgent.toLowerCase() !== "orchestrator") {
    params.set("agent", trimmedAgent);
  }
  const trimmedTeam = teamName?.trim();
  if (trimmedTeam) {
    params.set("team", trimmedTeam);
  }
  const query = params.toString();
  return query ? `${endpoint}?${query}` : endpoint;
}

function emitFetchError(
  error: unknown,
  onEvent: (event: ChatStreamEvent) => void,
) {
  if (error instanceof DOMException && error.name === "AbortError") {
    return;
  }
  onEvent({
    type: "error",
    data: error instanceof Error ? error.message : String(error),
  });
}

export async function streamAgentRun(
  options: StreamAgentRunOptions,
): Promise<void> {
  const run = await startChatRun(options);
  options.onEvent({
    type: "run_started",
    run_id: run.run_id,
    session_id: run.session_id,
  });
  await streamChatRunEvents({
    runId: run.run_id,
    fetchImpl: options.fetchImpl,
    signal: options.signal,
    onEvent: options.onEvent,
  });
}

export async function startChatRun(
  options: StreamAgentRunOptions,
): Promise<ChatRunStartResponse> {
  const { response } = await postAgentRun(options, chatRunsEndpoint, {
    Accept: "application/json",
    "Content-Type": "application/json",
  });
  if (!response.ok) {
    throw new Error(`chat run start failed (${response.status})`);
  }
  return (await response.json()) as ChatRunStartResponse;
}

async function postAgentRun(
  options: StreamAgentRunOptions,
  endpoint = runEndpoint,
  headers: Record<string, string> = {
    Accept: "text/event-stream",
    "Content-Type": "application/json",
  },
) {
  const {
    prompt,
    sessionId,
    userMessageId,
    assistantMessageId,
    fetchImpl,
    signal,
    onEvent,
    agent,
    teamName,
    projectId,
    memoryEnabled,
    evolvingMemoryEnabled,
    beliefMemoryEnabled,
  } = options;
  const payload: Record<string, any> = { prompt, session_id: sessionId };
  if (userMessageId && userMessageId.trim())
    payload.user_message_id = userMessageId.trim();
  if (assistantMessageId && assistantMessageId.trim())
    payload.assistant_message_id = assistantMessageId.trim();
  if (projectId && projectId.trim()) payload.project_id = projectId.trim();
  if (options.chromeOnly) payload.chrome_only = true;
  if (options.skillId && options.skillId.trim())
    payload.skill_id = options.skillId.trim();
  if (typeof memoryEnabled === "boolean")
    payload.memory_enabled = memoryEnabled;
  else if (typeof evolvingMemoryEnabled === "boolean")
    payload.evolving_memory_enabled = evolvingMemoryEnabled;
  if (
    typeof memoryEnabled !== "boolean" &&
    typeof beliefMemoryEnabled === "boolean"
  )
    payload.belief_memory_enabled = beliefMemoryEnabled;
  if (options.image) payload.image = true;
  if (options.imageSize && options.imageSize.trim())
    payload.image_size = options.imageSize.trim();

  return postStreamRequest({
    fetchImpl,
    signal,
    onEvent,
    url: chatTargetURL(endpoint, agent, teamName),
    init: {
      method: "POST",
      headers,
      body: JSON.stringify(payload),
    },
  });
}

export async function streamChatRunEvents(options: {
  runId: string;
  after?: number;
  fetchImpl?: typeof fetch;
  signal?: AbortSignal;
  onEvent: (event: ChatStreamEvent) => void;
}): Promise<void> {
  const { runId, after = 0, fetchImpl, signal, onEvent } = options;
  const params = new URLSearchParams();
  if (after > 0) params.set("after", String(after));
  const query = params.toString();
  const url = `${chatRunsEndpoint}/${encodeURIComponent(runId)}/events${query ? `?${query}` : ""}`;
  const response = await fetchDesktopStream(
    url,
    {
      method: "GET",
      headers: { Accept: "text/event-stream" },
      credentials: "include",
      cache: "no-store",
      signal,
    },
    fetchImpl,
  );
  await streamAgentResponse(
    response,
    new TextDecoder(),
    onEvent,
    "chat run events",
  );
}

export async function cancelChatRun(
  runId: string,
  signal?: AbortSignal,
): Promise<void> {
  await apiClient.post(
    "/chat/runs/" + encodeURIComponent(runId) + "/cancel",
    undefined,
    { signal },
  );
}
export async function resumeChatRun(
  runId: string,
  signal?: AbortSignal,
): Promise<ChatRunResumeResponse> {
  return (
    await apiClient.post<ChatRunResumeResponse>(
      "/chat/runs/" + encodeURIComponent(runId) + "/resume",
      undefined,
      { signal },
    )
  ).data;
}
export async function listActiveChatRuns(
  sessionId: string,
  signal?: AbortSignal,
): Promise<ChatRunSummary[]> {
  const { data } = await apiClient.get<{ runs?: ChatRunSummary[] }>(
    "/chat/sessions/" + encodeURIComponent(sessionId) + "/runs",
    {
      params: { active: true },
      signal,
      headers: { "Cache-Control": "no-store" },
    },
  );
  return data.runs ?? [];
}

export async function streamAgentVisionRun(
  options: Omit<StreamAgentRunOptions, "prompt"> & {
    prompt: string;
    files: File[];
  },
): Promise<void> {
  const { response, decoder } = await postAgentVisionRun(options);
  await streamAgentResponse(
    response,
    decoder,
    options.onEvent,
    "agent vision run",
  );
}

/** Asks an agent as it stands in the editor. The backend keeps nothing. */
export async function streamAgentTrial(options: {
  agent: Agent;
  question: string;
  projectId?: string;
  signal?: AbortSignal;
  onEvent: (event: ChatStreamEvent) => void;
}): Promise<void> {
  const { agent, question, projectId, signal, onEvent } = options;
  const { response, decoder } = await postStreamRequest({
    url: "/api/agent-trials",
    signal,
    keepalive: false,
    onEvent: () => undefined,
    init: {
      method: "POST",
      headers: {
        Accept: "text/event-stream",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ agent, question, projectId }),
    },
  });
  if (response.status === 400)
    throw new Error((await response.text()).trim() || "It could not start.");
  await streamAgentResponse(response, decoder, onEvent, "agent trial");
}

async function encodeBlobBase64(blob: Blob): Promise<string> {
  let bytes: Uint8Array;
  if (typeof blob.arrayBuffer === "function") {
    bytes = new Uint8Array(await blob.arrayBuffer());
  } else {
    bytes = await new Promise<Uint8Array>((resolve, reject) => {
      const reader = new FileReader();
      reader.onerror = () =>
        reject(reader.error ?? new Error("image read failed"));
      reader.onload = () =>
        resolve(new Uint8Array(reader.result as ArrayBuffer));
      reader.readAsArrayBuffer(blob);
    });
  }

  const chunkSize = 0x8000;
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += chunkSize) {
    binary += String.fromCharCode(
      ...bytes.subarray(offset, offset + chunkSize),
    );
  }
  return btoa(binary);
}

async function postAgentVisionRun(
  options: Omit<StreamAgentRunOptions, "prompt"> & {
    prompt: string;
    files: File[];
  },
) {
  const {
    prompt,
    sessionId,
    assistantMessageId,
    files,
    fetchImpl,
    signal,
    onEvent,
    agent,
    teamName,
    projectId,
  } = options;
  // The packaged desktop app serves the UI through a WebKit custom scheme.
  // WebKit does not expose streamed request bodies (including FormData) to that
  // scheme handler, which made image uploads fail before reaching /agent/vision.
  // A JSON text body survives the bridge; the server still accepts multipart
  // for older/browser clients.
  const payload = {
    prompt,
    session_id: sessionId,
    assistant_message_id: assistantMessageId?.trim() || undefined,
    project_id: projectId?.trim() || undefined,
    chrome_only: options.chromeOnly || undefined,
    images: await Promise.all(
      files.map(async (file) => ({
        name: file.name,
        mime_type: file.type,
        data: await encodeBlobBase64(file),
      })),
    ),
  };

  return postStreamRequest({
    fetchImpl,
    signal,
    onEvent,
    keepalive: false,
    url: chatTargetURL(visionEndpoint, agent, teamName),
    init: {
      method: "POST",
      headers: {
        Accept: "text/event-stream",
        "Content-Type": "application/json",
      },
      body: JSON.stringify(payload),
    },
  });
}

async function postStreamRequest(options: {
  fetchImpl?: typeof fetch;
  signal?: AbortSignal;
  onEvent: (event: ChatStreamEvent) => void;
  keepalive?: boolean;
  url: string;
  init: RequestInit;
}) {
  const { fetchImpl, signal, onEvent, keepalive = true, url, init } = options;
  try {
    const request = new Headers(init.headers)
      .get("Accept")
      ?.includes("text/event-stream")
      ? (path: string, requestInit: RequestInit) =>
          fetchDesktopStream(path, requestInit, fetchImpl)
      : (fetchImpl ?? fetch);
    const response = await request(url, {
      ...init,
      credentials: "include",
      cache: "no-store",
      keepalive,
      signal,
    });
    return { response, decoder: new TextDecoder() };
  } catch (error) {
    emitFetchError(error, onEvent);
    throw error;
  }
}

async function readErrorDetail(response: Response): Promise<string> {
  const raw = (await response.text().catch(() => "")).trim();
  if (!raw) return "";
  let detail = raw;
  try {
    const parsed: unknown = JSON.parse(raw);
    if (
      parsed &&
      typeof parsed === "object" &&
      "error" in parsed &&
      typeof (parsed as { error?: unknown }).error === "string"
    ) {
      detail = (parsed as { error: string }).error.trim();
    }
  } catch {
    // Plain-text error body from http.Error.
  }
  return detail.length > 500 ? `${detail.slice(0, 497)}...` : detail;
}

async function streamAgentResponse(
  response: Response,
  decoder: TextDecoder,
  onEvent: (event: ChatStreamEvent) => void,
  label: string,
) {
  if (!response.ok) {
    const detail = await readErrorDetail(response);
    const message = detail
      ? `${label} failed (${response.status}): ${detail}`
      : `${label} failed (${response.status})`;
    onEvent({ type: "error", data: message });
    throw new Error(message);
  }
  const contentType = response.headers.get("content-type") || "";
  if (!contentType.includes("text/event-stream")) {
    await emitJSONFinal(response, onEvent);
    return;
  }
  if (!response.body) {
    onEvent({ type: "error", data: "stream body missing" });
    throw new Error("stream body missing");
  }
  await readEventStream(response.body.getReader(), decoder, onEvent);
}

async function emitJSONFinal(
  response: Response,
  onEvent: (event: ChatStreamEvent) => void,
) {
  const body: unknown = await response.json().catch(() => ({}));
  const result =
    body &&
    typeof body === "object" &&
    "result" in body &&
    typeof body.result === "string"
      ? body.result
      : "";
  const durationMs =
    body && typeof body === "object"
      ? (numericDuration((body as Record<string, unknown>).durationMs) ??
        numericDuration((body as Record<string, unknown>).duration_ms))
      : undefined;
  const event: ChatFinalEvent = { type: "final", data: result };
  if (durationMs !== undefined) event.durationMs = durationMs;
  onEvent(event);
}

function numericDuration(value: unknown) {
  const duration = typeof value === "number" ? value : Number(value);
  return Number.isFinite(duration) && duration >= 0 ? duration : undefined;
}
