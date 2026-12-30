import {
  chatEventSequence,
  type ChatFinalEvent,
  type ChatMediaEvent,
  type ChatStreamEvent,
  type ChatSummaryEvent,
  type ChatToolEvent,
} from "@/api/chatEvents";
import type { SummaryEvent } from "@/types/chat";
import {
  contextMetricsFromEvent,
  contextMetricsFromSummaryEvent,
  memoryContextFromEvent,
  mergeMemoryContext,
  snippet,
  toolDisplayTitle,
  toolInvocationName,
  updateLatestUserBeforeMessage,
  withEstimatedAssistantTokens,
} from "@/stores/chatHelpers";
import { handleAgentTraceEvent } from "@/stores/chatAgentTrace";
import {
  appendSkillStateStep,
  skillStateStepFromEvent,
} from "@/stores/chatSkillState";
import {
  handleInputRequestCancelledEvent,
  handleInputRequestEvent,
} from "@/stores/chatInputRequests";
import type { ChatStoreState } from "@/stores/chatStoreState";
import { runFailureFromEvent, runStatusFromEvent } from "@/lib/chat/runStatus";
import { createId } from "@/utils/uuid";
import {
  emitAssistantDelta,
  emitAssistantFinal,
  emitAssistantRollback,
  emitAssistantStop,
} from "@/lib/tts/supertonic/speechBus";
import {
  appendResponseText,
  reconcileResponseText,
  responsePartsForMessage,
  rollbackResponseText,
  upsertResponseTool,
} from "@/lib/chat/responseParts";

type QueryInvalidator = {
  invalidateQueries(options: { queryKey: string[] }): unknown;
};

// Events that show the run moved forward: visible output, a tool starting or
// finishing, a new question. Heartbeats and status changes are not progress.
const progressEvents: ReadonlySet<string> = new Set([
  "run_started",
  "delta",
  "thought_summary",
  "tool_start",
  "tool_result",
  "image",
  "video",
  "input_request",
  "agent_start",
  "agent_delta",
  "agent_final",
  "agent_tool_start",
  "agent_tool_result",
  "agent_thought_summary",
]);

export function handleStreamEvent(
  state: ChatStoreState,
  queryClient: QueryInvalidator,
  event: ChatStreamEvent,
  sessionId: string,
  assistantId: string,
  streamId: string,
) {
  if (!state.isStreamCurrent(sessionId, streamId)) return;
  const sequence = chatEventSequence(event);
  if (sequence > 0) {
    const current = state.messagesBySession.value[sessionId]?.find(
      (message) => message.id === assistantId,
    );
    if (!current || sequence <= (current.lastRunSequence ?? 0)) return;
    state.updateMessage(sessionId, assistantId, (message) => ({
      ...message,
      lastRunSequence: Math.max(message.lastRunSequence || 0, sequence),
    }));
  }
  if (progressEvents.has(event.type)) {
    const now = Date.now();
    state.updateMessage(sessionId, assistantId, (message) => ({
      ...message,
      lastProgressAt: now,
    }));
  }
  switch (event.type) {
    case "run_status": {
      const status = runStatusFromEvent(event);
      if (status) {
        state.updateMessage(sessionId, assistantId, (message) => ({
          ...message,
          runStatus: status,
          // A pause or reclaim is not progress, but the wait before it must
          // not count as a stall once the run starts again.
          lastProgressAt:
            status.phase === "waiting_provider" || status.phase === "resumed"
              ? Math.max(message.lastProgressAt || 0, Date.now())
              : message.lastProgressAt,
        }));
      }
      break;
    }
    case "run_started": {
      {
        const runId = event.run_id.trim();
        const current = state.streamingStateFor(sessionId);
        if (current) {
          state.setStreamingState(sessionId, {
            ...current,
            runId,
          });
        }
        state.updateMessage(sessionId, assistantId, (message) => ({
          ...message,
          runId,
        }));
      }
      break;
    }
    case "thought_summary": {
      const summary = event.data;
      if (summary?.trim()) {
        state.appendThoughtSummary(sessionId, summary);
        state.updateMessage(sessionId, assistantId, (m) => ({
          ...m,
          activityThoughtSummary: summary,
        }));
      }
      break;
    }
    case "memory_context": {
      const text = event.data?.trim() || "";
      if (text) {
        const incoming = memoryContextFromEvent(event, text);
        state.updateMessage(sessionId, assistantId, (m) => ({
          ...m,
          memoryContext: mergeMemoryContext(m.memoryContext, incoming),
        }));
      }
      break;
    }
    case "context_metrics": {
      const metrics = contextMetricsFromEvent(event);
      if (metrics) {
        state.updateMessage(sessionId, assistantId, (m) => ({
          ...m,
          contextMetrics: withEstimatedAssistantTokens(metrics, m.content),
        }));
        const nextMessages = updateLatestUserBeforeMessage(
          state.messagesBySession.value[sessionId] || [],
          assistantId,
          (m) => ({ ...m, contextMetrics: metrics }),
        );
        if (nextMessages) state.setMessages(sessionId, nextMessages);
      }
      break;
    }
    case "skill_state": {
      const step = skillStateStepFromEvent(event);
      if (step) {
        state.updateMessage(sessionId, assistantId, (m) => ({
          ...m,
          skillState: appendSkillStateStep(m.skillState, step),
        }));
      }
      break;
    }
    case "delta": {
      const delta = event.data;
      if (delta) {
        state.updateMessage(sessionId, assistantId, (m) => ({
          ...m,
          content: m.content + delta,
          responseParts: appendResponseText(responsePartsForMessage(m), delta),
          contextMetrics: withEstimatedAssistantTokens(
            m.contextMetrics,
            m.content + delta,
          ),
        }));
        emitAssistantDelta(sessionId, assistantId, delta);
      }
      break;
    }
    case "delta_rollback": {
      const count = event.count;
      if (count > 0) {
        state.updateMessage(sessionId, assistantId, (m) => {
          const nextContent = m.content.slice(
            0,
            Math.max(0, m.content.length - count),
          );
          return {
            ...m,
            content: nextContent,
            responseParts: rollbackResponseText(
              responsePartsForMessage(m),
              count,
            ),
            contextMetrics: withEstimatedAssistantTokens(
              m.contextMetrics,
              nextContent,
            ),
          };
        });
        emitAssistantRollback(sessionId, assistantId, count);
      }
      break;
    }
    case "final": {
      const text = event.data;
      const durationMs = eventDurationMs(event);
      state.updateMessage(sessionId, assistantId, (m) => ({
        ...m,
        content: text || m.content,
        responseParts: reconcileResponseText(
          responsePartsForMessage(m),
          text || m.content,
        ),
        durationMs: durationMs ?? m.durationMs,
        contextMetrics: withEstimatedAssistantTokens(
          m.contextMetrics,
          text || m.content,
        ),
        streaming: false,
        runStatus: undefined,
      }));
      if (text) state.touchSession(sessionId, snippet(text));
      emitAssistantFinal(sessionId, assistantId, text);
      try {
        queryClient.invalidateQueries({ queryKey: ["agent-runs"] });
      } catch {}
      break;
    }
    case "tool_start": {
      upsertToolMessage(state, event, sessionId, streamId, "start");
      state.updateMessage(sessionId, assistantId, (m) => ({
        ...m,
        activityToolTitle: toolDisplayTitle(event),
        responseParts: upsertResponseTool(responsePartsForMessage(m), {
          id: responseToolID(event),
          type: "tool",
          title: toolDisplayTitle(event),
          status: "running",
          args: event.args,
        }),
      }));
      break;
    }
    case "tool_result": {
      upsertToolMessage(state, event, sessionId, streamId, "result");
      state.updateMessage(sessionId, assistantId, (m) => ({
        ...m,
        activityToolTitle: toolDisplayTitle(event),
        responseParts: upsertResponseTool(responsePartsForMessage(m), {
          id: responseToolID(event),
          type: "tool",
          title: toolDisplayTitle(event),
          status: "done",
          args: event.args,
          result: event.data,
        }),
      }));
      break;
    }
    case "image": {
      handleImageEvent(state, event, sessionId, assistantId);
      break;
    }
    case "video": {
      handleVideoEvent(state, event, sessionId, assistantId);
      break;
    }
    case "tts_chunk":
      break;
    case "tts_audio": {
      const now = new Date().toISOString();
      if (event.url !== undefined) {
        state.appendMessage(
          sessionId,
          {
            id: createId(),
            role: "tool",
            title: event.title || "Audio response",
            content: "The agent produced an audio reply.",
            createdAt: now,
            audioUrl: event.url,
            audioFilePath: event.file_path,
          },
          false,
        );
      }
      break;
    }
    case "summary": {
      handleSummaryEvent(state, event, sessionId, assistantId);
      break;
    }
    case "input_request": {
      handleInputRequestEvent(state, event, sessionId, assistantId);
      break;
    }
    case "input_request_cancelled": {
      handleInputRequestCancelledEvent(state, event, sessionId, assistantId);
      break;
    }
    case "error": {
      const message = event.data ?? "Agent error";
      const failure = runFailureFromEvent(event);
      const now = new Date().toISOString();
      state.updateMessage(sessionId, assistantId, (existing) => ({
        ...existing,
        streaming: false,
        error: message,
        runStatus: undefined,
        runFailure: failure,
        responseParts: existing.responseParts?.map((part) =>
          part.type === "tool" && part.status === "running"
            ? { ...part, status: "done" as const, result: part.result || message }
            : part,
        ),
      }));
      const threads = state.agentThreadsBySession.value[sessionId] || [];
      if (
        threads.some(
          (thread) =>
            thread.assistantMessageId === assistantId &&
            thread.status === "running",
        )
      ) {
        state.setAgentThreads(
          sessionId,
          threads.map((thread) =>
            thread.assistantMessageId === assistantId &&
            thread.status === "running"
              ? {
                  ...thread,
                  status: "error" as const,
                  error: thread.error || message,
                  finishedAt: thread.finishedAt || now,
                }
              : thread,
          ),
        );
      }
      emitAssistantStop(sessionId);
      break;
    }
    case "agent_start":
    case "agent_delta":
    case "agent_final":
    case "agent_tool_start":
    case "agent_tool_result":
    case "agent_error":
    case "agent_thought_summary": {
      handleAgentTraceEvent(state, event, sessionId, assistantId);
      break;
    }
    default:
      break;
  }
}

function responseToolID(event: ChatToolEvent) {
  if (event.tool_id?.trim()) {
    return `tool-${event.tool_id.trim()}`;
  }
  const sequence = chatEventSequence(event);
  return `tool-${toolInvocationName(event)}-${sequence || "current"}`;
}

function upsertToolMessage(
  state: ChatStoreState,
  event: ChatToolEvent,
  sessionId: string,
  streamId: string,
  phase: "start" | "result",
) {
  const title = toolInvocationName(event);
  const activityTitle = toolDisplayTitle(event);
  const toolId = event.tool_id?.trim() || undefined;
  const key = toolId || `${title}:${chatEventSequence(event) || Date.now()}`;
  const toolIndex = state.toolIndexFor(sessionId, streamId);
  const existingId = toolIndex.get(key);
  const existing = existingId
    ? (state.messagesBySession.value[sessionId] || []).find(
        (message) => message.id === existingId,
      )
    : undefined;
  const now = new Date().toISOString();
  const args = event.args;
  const data = event.data;
  if (!existingId || !existing) {
    const id = createId();
    toolIndex.set(key, id);
    state.appendMessage(
      sessionId,
      {
        id,
        role: "tool",
        title,
        content:
          phase === "result"
            ? data || "Tool completed."
            : "Tool invocation started.",
        toolArgs: args,
        createdAt: now,
        streaming: phase === "start",
        activityToolTitle: activityTitle,
      },
      false,
    );
    return;
  }

  state.updateMessage(sessionId, existingId, (message) => ({
    ...message,
    title,
    activityToolTitle: activityTitle,
    content:
      phase === "result"
        ? data || message.content || "Tool completed."
        : message.content || "Tool invocation started.",
    toolArgs: args ?? message.toolArgs,
    streaming: phase === "start",
  }));
}

function eventDurationMs(event: ChatFinalEvent) {
  const duration = event.durationMs ?? event.duration_ms;
  return duration !== undefined && duration >= 0 ? duration : undefined;
}

function handleImageEvent(
  state: ChatStoreState,
  event: ChatMediaEvent,
  sessionId: string,
  assistantId: string,
) {
  appendGeneratedMediaEvent(state, event, sessionId, assistantId, {
    kind: "image",
    fallbackName: "generated image",
    noteLabel: "Image",
  });
}

function handleVideoEvent(
  state: ChatStoreState,
  event: ChatMediaEvent,
  sessionId: string,
  assistantId: string,
) {
  appendGeneratedMediaEvent(state, event, sessionId, assistantId, {
    kind: "video",
    fallbackName: "generated video",
    noteLabel: "Video",
    includeVideoFields: true,
  });
}

function appendGeneratedMediaEvent(
  state: ChatStoreState,
  event: ChatMediaEvent,
  sessionId: string,
  assistantId: string,
  options: {
    kind: "image" | "video";
    fallbackName: string;
    noteLabel: string;
    includeVideoFields?: boolean;
  },
) {
  const name = event.name?.trim() || options.fallbackName;
  const mime = event.mime;
  const relPath = event.rel_path;
  const filePath = event.file_path;
  const url = event.url;
  const dataUrl = event.data_url;
  const previewUrl = dataUrl || url || relPath || filePath;
  const savedPath = relPath || filePath || url;
  state.updateMessage(sessionId, assistantId, (m) => {
    const attachments = [...(m.attachments || [])];
    attachments.push({
      id: createId(),
      kind: options.kind,
      name: name || savedPath || options.kind,
      mime,
      previewUrl: previewUrl || undefined,
      path: savedPath,
    });
    let content = m.content;
    if (savedPath && !content.includes(savedPath)) {
      const note = `${options.noteLabel} saved: ${savedPath}`;
      content = content ? `${content}\n\n${note}` : note;
    }
    if (!options.includeVideoFields) {
      return { ...m, attachments, content };
    }
    return {
      ...m,
      attachments,
      content,
      videoUrl: previewUrl || m.videoUrl,
      videoFilePath: savedPath || m.videoFilePath,
    };
  });
}

function handleSummaryEvent(
  state: ChatStoreState,
  event: ChatSummaryEvent,
  sessionId: string,
  assistantId: string,
) {
  const summaryEvt: SummaryEvent = {
    inputTokens: event.input_tokens ?? 0,
    tokenBudget: event.token_budget ?? 0,
    contextWindow: event.context_window,
    reserveTokens: event.reserve_tokens,
    messageCount: event.message_count ?? 0,
    summarizedCount: event.summarized_count ?? 0,
    timestamp: new Date().toISOString(),
  };
  state.summaryEventBySession.value = {
    ...state.summaryEventBySession.value,
    [sessionId]: summaryEvt,
  };
  const summaryMetrics = contextMetricsFromSummaryEvent(summaryEvt);
  if (summaryMetrics) {
    state.updateMessage(sessionId, assistantId, (m) => ({
      ...m,
      contextMetrics: summaryMetrics,
    }));
    const nextMessages = updateLatestUserBeforeMessage(
      state.messagesBySession.value[sessionId] || [],
      assistantId,
      (m) => ({ ...m, contextMetrics: summaryMetrics }),
    );
    if (nextMessages) state.setMessages(sessionId, nextMessages);
  }
}
