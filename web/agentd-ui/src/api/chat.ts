import { apiClient } from "./client";
import type {
  AgentThread,
  AgentTraceEntry,
  ChatMessage,
  ChatSessionMeta,
  AgentActivityEntry,
  AgentActivityRecord,
  ChatLLMRequestContext,
  ChatLLMRequestSummary,
} from "@/types/chat";

export {
  extractEventPayload,
  cancelChatRun,
  listActiveChatRuns,
  resumeChatRun,
  startChatRun,
  streamChatRunEvents,
  streamAgentRun,
  streamAgentVisionRun,
} from "./chatStream";
export type {
  ChatRunStartResponse,
  ChatRunSummary,
  ChatStreamEvent,
  ChatStreamEventType,
  StreamAgentRunOptions,
} from "./chatStream";

export async function listChatSessions(): Promise<ChatSessionMeta[]> {
  const { data } = await apiClient.get<ChatSessionMeta[]>("/chat/sessions");
  return data;
}

export async function createChatSession(
  name?: string,
): Promise<ChatSessionMeta> {
  const payload = name ? { name } : {};
  const { data } = await apiClient.post<ChatSessionMeta>(
    "/chat/sessions",
    payload,
  );
  return data;
}

export async function renameChatSession(
  id: string,
  name: string,
): Promise<ChatSessionMeta> {
  const { data } = await apiClient.patch<ChatSessionMeta>(
    `/chat/sessions/${encodeURIComponent(id)}`,
    { name },
  );
  return data;
}

export async function updateChatSessionProject(
  id: string,
  projectId: string,
): Promise<ChatSessionMeta> {
  const { data } = await apiClient.patch<ChatSessionMeta>(
    `/chat/sessions/${encodeURIComponent(id)}`,
    { projectId },
  );
  return data;
}

export async function updateChatSessionMemorySettings(
  id: string,
  settings: {
    memoryEnabled?: boolean;
    evolvingMemoryEnabled?: boolean;
    beliefMemoryEnabled?: boolean;
    zeroMemEnabled?: boolean;
  },
): Promise<ChatSessionMeta> {
  const { data } = await apiClient.patch<ChatSessionMeta>(
    `/chat/sessions/${encodeURIComponent(id)}`,
    settings,
  );
  return data;
}

export async function updateChatSessionCommandPolicyAllowAll(
  id: string,
  allow: boolean,
): Promise<ChatSessionMeta> {
  const { data } = await apiClient.patch<ChatSessionMeta>(
    `/chat/sessions/${encodeURIComponent(id)}`,
    { commandPolicyAllowAll: allow },
  );
  return data;
}

export async function updateChatSessionActiveTarget(
  id: string,
  target: { activeAgent: string; activeTeam: string },
): Promise<ChatSessionMeta> {
  const { data } = await apiClient.patch<ChatSessionMeta>(
    `/chat/sessions/${encodeURIComponent(id)}`,
    target,
  );
  return data;
}

export async function updateChatSessionPinned(
  id: string,
  pinned: boolean,
): Promise<ChatSessionMeta> {
  const { data } = await apiClient.patch<ChatSessionMeta>(
    `/chat/sessions/${encodeURIComponent(id)}`,
    { pinned },
  );
  return data;
}

export async function clearChatContext(id: string, archive: boolean) {
  const action = archive ? "clear-pulse" : "clear-context";
  await apiClient.post(`/chat/sessions/${encodeURIComponent(id)}/${action}`);
}

export async function deleteChatSession(id: string): Promise<void> {
  await apiClient.delete(`/chat/sessions/${encodeURIComponent(id)}`);
}

export interface ChatCompactResult {
  triggered: boolean;
  mode: string;
  compactionSupported: boolean;
  nothingToCompact?: boolean;
  messageCount: number;
  previousSummarizedCount: number;
  summarizedCount: number;
  estimatedTokens?: number;
  tokenBudget?: number;
  contextWindowTokens?: number;
  reserveBufferTokens?: number;
  summaryPreview?: string;
}

export type CompactChatSessionOptions = {
  agent?: string;
  team?: string;
};

export async function compactChatSession(
  sessionId: string,
  options: CompactChatSessionOptions = {},
): Promise<ChatCompactResult> {
  const params: Record<string, string> = {};
  const agent = (options.agent || "").trim();
  const team = (options.team || "").trim();
  if (agent) params.agent = agent;
  if (team) params.team = team;
  const { data } = await apiClient.post<ChatCompactResult>(
    `/chat/sessions/${encodeURIComponent(sessionId)}/compact`,
    {},
    { params: Object.keys(params).length ? params : undefined },
  );
  return data;
}

export type FetchChatMessagesOptions = {
  limit?: number;
  before?: string;
};

export async function fetchChatMessages(
  sessionId: string,
  options?: number | FetchChatMessagesOptions,
): Promise<ChatMessage[]> {
  const params =
    typeof options === "number"
      ? options > 0
        ? { limit: options }
        : undefined
      : {
          ...(options?.limit ? { limit: options.limit } : {}),
          ...(options?.before ? { before: options.before } : {}),
        };
  const { data } = await apiClient.get<ChatMessage[]>(
    `/chat/sessions/${encodeURIComponent(sessionId)}/messages`,
    {
      params,
    },
  );
  return data;
}

export async function fetchChatLLMRequests(
  sessionId: string,
  messageId: string,
  signal?: AbortSignal,
): Promise<ChatLLMRequestSummary[]> {
  const { data } = await apiClient.get<ChatLLMRequestSummary[]>(
    `/chat/sessions/${encodeURIComponent(sessionId)}/llm-requests/${encodeURIComponent(messageId)}`,
    { signal },
  );
  return data;
}

export async function fetchLLMRequestContext(
  requestId: string,
  signal?: AbortSignal,
): Promise<ChatLLMRequestContext> {
  const { data } = await apiClient.get<ChatLLMRequestContext>(
    `/llm-requests/${encodeURIComponent(requestId)}/context`,
    { signal },
  );
  return data;
}

export async function fetchChatActivities(
  sessionId: string,
): Promise<AgentThread[]> {
  const { data } = await apiClient.get<AgentActivityRecord[]>(
    `/chat/sessions/${encodeURIComponent(sessionId)}/activities`,
  );
  return (data || [])
    .filter((record) => Boolean(record?.parentCallId?.trim()))
    .map(mapActivityRecordToThread);
}

export async function deleteChatMessage(
  sessionId: string,
  messageId: string,
): Promise<void> {
  await apiClient.delete(
    `/chat/sessions/${encodeURIComponent(sessionId)}/messages/${encodeURIComponent(messageId)}`,
  );
}

export async function deleteChatMessagesAfter(
  sessionId: string,
  messageId: string,
  inclusive = false,
): Promise<void> {
  await apiClient.delete(
    `/chat/sessions/${encodeURIComponent(sessionId)}/messages`,
    {
      params: {
        after: messageId,
        inclusive: inclusive ? "true" : "false",
      },
    },
  );
}

export async function generateChatSessionTitle(
  sessionId: string,
  prompt: string,
): Promise<ChatSessionMeta> {
  const { data } = await apiClient.post<ChatSessionMeta>(
    `/chat/sessions/${encodeURIComponent(sessionId)}/title`,
    { prompt },
  );
  return data;
}

export async function answerChatInputRequest(
  requestId: string,
  answer: string,
  choiceIds: string[] = [],
  runId?: string,
): Promise<void> {
  if (runId && runId.trim()) {
    await apiClient.post(
      `/chat/runs/${encodeURIComponent(runId.trim())}/input/${encodeURIComponent(requestId)}/answer`,
      {
        answer,
        choice_ids: choiceIds,
      },
    );
    return;
  }
  await apiClient.post(
    `/chat/input-requests/${encodeURIComponent(requestId)}/answer`,
    {
      answer,
      choice_ids: choiceIds,
    },
  );
}

function mapActivityRecordToThread(
  record: AgentActivityRecord,
): AgentThread {
  return {
    callId: record.callId,
    assistantMessageId: record.assistantMessageId,
    parentCallId: record.parentCallId,
    agent: record.agent,
    team: record.team,
    model: record.model,
    prompt: record.prompt,
    depth: record.depth,
    status: record.status === "idle" ? "running" : record.status,
    content: record.content || "",
    entries: (record.entries || []).map(mapActivityEntry),
    thoughtSummaries: record.thoughtSummaries || [],
    startedAt: record.startedAt,
    finishedAt: record.finishedAt,
    error: record.error,
  };
}

function mapActivityEntry(entry: AgentActivityEntry): AgentTraceEntry {
  const kind =
    entry.type === "error"
      ? "error"
      : entry.type === "tool"
        ? "tool"
        : entry.type === "input_request"
          ? "input_request"
          : "message";
  return {
    id: entry.id,
    type: kind,
    title: entry.title,
    content: entry.content,
    args: entry.args,
    data: entry.data,
    createdAt: entry.createdAt,
  };
}
