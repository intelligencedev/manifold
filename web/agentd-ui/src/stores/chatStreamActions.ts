import { numericSequence, reconnectRun } from "@/api/chatReconnect";
import { responseTiming } from "@/composables/responseTiming";
import {
  cancelChatRun,
  generateChatSessionTitle,
  listActiveChatRuns,
  resumeChatRun,
  startChatRun,
  streamAgentVisionRun,
  type ChatStreamEvent,
} from "@/api/chat";
import type { ChatAttachment, ChatMessage } from "@/types/chat";
import {
  computeLocalTitle,
  isDefaultSessionName,
  localContextMetricsForMessages,
  updateLatestUserBeforeMessage,
} from "@/stores/chatHelpers";
import type { ChatSessionActions } from "@/stores/chatSessionActions";
import { handleStreamEvent } from "@/stores/chatStreamEvents";
import type { ChatStoreState } from "@/stores/chatStoreState";
import type { StreamLease } from "@/stores/chatStreamState";
import { stripLeadingChatMention } from "@/utils/chatMentions";
import { createId } from "@/utils/uuid";
import {
  emitAssistantStart,
  emitAssistantStop,
} from "@/lib/tts/supertonic/speechBus";
import { notifyDesktopRunCompleted } from "@/lib/desktopNotifications";

type QueryInvalidator = {
  invalidateQueries(options: { queryKey: string[] }): unknown;
};

type SendPromptOptions = {
  echoUser?: boolean;
  agent?: string;
  routingAgent?: string;
  routingTargetName?: string;
  teamName?: string;
  projectId?: string;
  skillId?: string;
  image?: boolean;
  imageSize?: string;
  chromeOnly?: boolean;
  memoryEnabled?: boolean;
  evolvingMemoryEnabled?: boolean;
  beliefMemoryEnabled?: boolean;
  agentName?: string;
  agentModel?: string;
};

export function createChatStreamActions(
  state: ChatStoreState,
  queryClient: QueryInvalidator,
  sessionActions: ChatSessionActions,
) {
  async function sendPrompt(
    text: string,
    attachments: ChatAttachment[] = [],
    filesByAttachment?: Map<string, File>,
    options: SendPromptOptions = {},
  ) {
    const content = (text || "").trim();
    const sessionId = state.ensureSession();
    if (!content && !attachments.length) return;
    const wasStreaming = state.isSessionStreaming(sessionId);
    if (wasStreaming) {
      interruptStreaming(sessionId, {
        reason: "Interrupted by user",
        archiveThoughtSummaries: true,
        clearThoughtSummaries: true,
      });
    }
    const now = new Date().toISOString();
    const agentName = (options.agentName || "").trim();
    const agentModel = (options.agentModel || "").trim();

    if (!wasStreaming) state.resetThoughtSummaries(sessionId);
    if (content) void maybeAutoTitle(sessionId, content);

    const userMessageId = createId();
    if (options.echoUser !== false) {
      const attachmentsCopy = attachments.map((a) => ({ ...a }));
      state.appendMessage(sessionId, {
        id: userMessageId,
        role: "user",
        content,
        createdAt: now,
        attachments: attachmentsCopy,
      });
    }

    const assistantId = createId();
    const localMetrics = localContextMetricsForMessages(
      state.messagesBySession.value[sessionId] || [],
    );
    state.appendMessage(sessionId, {
      id: assistantId,
      role: "assistant",
      content: "",
      createdAt: now,
      streaming: true,
      agentName: agentName || undefined,
      agentModel: agentModel || undefined,
      model: agentModel || undefined,
      contextMetrics: localMetrics,
    });
    const withUserMetrics = updateLatestUserBeforeMessage(
      state.messagesBySession.value[sessionId] || [],
      assistantId,
      (m) => ({ ...m, contextMetrics: localMetrics }),
    );
    if (withUserMetrics) state.setMessages(sessionId, withUserMetrics);

    const lease = state.openStream(sessionId, { assistantId });
    // Visible-response timing is measured a couple of frames after the text
    // arrives, possibly after the stream ended, so a released lease still
    // counts; only a newer stream in this conversation does not.
    const visible = responseTiming(assistantId, () => {
      const active = state.streamingStateFor(sessionId);
      return (
        state.activeSessionId.value === sessionId &&
        (!active || active.streamId === lease.streamId)
      );
    });
    emitAssistantStart(sessionId, assistantId);
    let completedNormally = false;

    try {
      let promptToSend = stripLeadingChatMention(
        content,
        options.routingTargetName ||
          options.routingAgent ||
          options.agent ||
          options.teamName,
      );
      const textAtts = attachments.filter((a) => a.kind === "text");
      const imgAtts = attachments.filter((a) => a.kind === "image");
      for (const att of textAtts) {
        const f = filesByAttachment?.get(att.id);
        if (!f) continue;
        const textContent = await f.text();
        const header = `\n\n--- Attached Document: ${att.name} (${att.mime || "text"}) ---\n`;
        const footer = `\n--- End Document ---\n`;
        promptToSend += header + textContent + footer;
      }
      const imageFiles: File[] = [];
      for (const att of imgAtts) {
        const f = filesByAttachment?.get(att.id);
        if (f) imageFiles.push(f);
      }

      const onEvent = lease.guard((event: ChatStreamEvent) => {
        handleStreamEvent(
          state,
          queryClient,
          event,
          sessionId,
          assistantId,
          lease.streamId,
        );
        if (
          (event.type === "delta" || event.type === "final") &&
          event.data.trim()
        ) {
          const run = state.streamingStateFor(sessionId)?.runId;
          if (run)
            visible(run, event.type === "delta" ? "streamed" : "nonstream");
        }
      });
      if (imageFiles.length) {
        await streamAgentVisionRun({
          prompt: promptToSend,
          sessionId,
          userMessageId,
          assistantMessageId: assistantId,
          files: imageFiles,
          signal: lease.signal,
          onEvent,
          agent: options.agent,
          teamName: options.teamName,
          projectId: options.projectId,
          skillId: options.skillId,
          chromeOnly: options.chromeOnly,
          memoryEnabled: options.memoryEnabled,
          evolvingMemoryEnabled: options.evolvingMemoryEnabled,
          beliefMemoryEnabled: options.beliefMemoryEnabled,
        });
      } else {
        const run = await startChatRun({
          prompt: promptToSend,
          sessionId,
          userMessageId,
          assistantMessageId: assistantId,
          signal: lease.signal,
          onEvent,
          agent: options.agent,
          teamName: options.teamName,
          projectId: options.projectId,
          skillId: options.skillId,
          chromeOnly: options.chromeOnly,
          memoryEnabled: options.memoryEnabled,
          evolvingMemoryEnabled: options.evolvingMemoryEnabled,
          beliefMemoryEnabled: options.beliefMemoryEnabled,
          image: options.image,
          imageSize: options.imageSize,
        });
        if (!lease.current()) {
          void cancelChatRun(run.run_id).catch(() => {
            console.warn("chat run cancel after stop failed");
          });
          return;
        }
        onEvent({
          type: "run_started",
          run_id: run.run_id,
          session_id: run.session_id,
        });
        await followRun(state, lease, { runId: run.run_id, onEvent });
      }
      const assistant = assistantMessage(state, sessionId, assistantId);
      completedNormally = Boolean(
        assistant && !assistant.streaming && !assistant.error,
      );
    } catch (error) {
      if (!lease.current()) return;
      console.warn("chat stream error");
      const assistantUpdater = (m: ChatMessage) => {
        if (!m.streaming) return m;
        return {
          ...m,
          streaming: false,
          error:
            error instanceof DOMException && error.name === "AbortError"
              ? "Generation stopped"
              : error instanceof Error
                ? error.message
                : "Unexpected error",
        };
      };
      state.updateMessage(sessionId, assistantId, assistantUpdater);
    } finally {
      const shouldRefreshMessages = completedNormally && lease.current();
      lease.release();
      if (shouldRefreshMessages) {
        const completedAssistant = assistantMessage(
          state,
          sessionId,
          assistantId,
        );
        const sessionName =
          state.sessions.value.find((session) => session.id === sessionId)
            ?.name || "Chat";
        void notifyDesktopRunCompleted({
          sessionID: sessionId,
          sessionName,
          body: completedAssistant?.content,
        });
        await reloadMessagesAfterCompletedRun(sessionId, [
          userMessageId,
          assistantId,
        ]);
      }
    }
  }

  async function maybeAutoTitle(sessionId: string, prompt: string) {
    const currentSession = state.sessions.value.find((s) => s.id === sessionId);
    if (!currentSession || !isDefaultSessionName(currentSession.name)) return;
    if (state.hasUserPrompt(sessionId)) return;
    const trimmed = prompt.trim();
    if (!trimmed) return;
    try {
      const localTitle = computeLocalTitle(trimmed);
      if (localTitle) {
        state.upsertSessionMeta({
          id: sessionId,
          name: localTitle,
          createdAt: currentSession.createdAt,
          updatedAt: new Date().toISOString(),
        });
      }
      const updated = await generateChatSessionTitle(sessionId, trimmed);
      state.upsertSessionMeta(updated);
    } catch {
      console.warn("auto-title failed");
      return;
    }
  }

  function interruptStreaming(
    sessionId: string,
    options: {
      reason?: string;
      archiveThoughtSummaries?: boolean;
      clearThoughtSummaries?: boolean;
      markAsError?: boolean;
      drainSpeech?: boolean;
      stopped?: boolean;
    } = {},
  ) {
    const streamState = state.streamingStateFor(sessionId);
    if (!streamState) return false;
    const reason = options.reason || "Interrupted";
    const now = new Date().toISOString();

    if (options.archiveThoughtSummaries) {
      const summaries = state.thoughtSummariesBySession.value[sessionId] || [];
      if (summaries.length) {
        state.appendMessage(
          sessionId,
          {
            id: createId(),
            role: "tool",
            title: "Thought summaries (interrupted)",
            content: summaries.join("\n"),
            createdAt: now,
          },
          false,
        );
      }
    }

    state.updateMessage(sessionId, streamState.assistantId, (m) => {
      const interrupted = options.markAsError === false;
      const nextParts = m.responseParts?.map((part) =>
        part.type === "tool" && part.status === "running"
          ? { ...part, status: "done" as const, result: part.result || reason }
          : part,
      );
      return {
        ...m,
        streaming: false,
        interrupted,
        stopped: options.stopped || undefined,
        runStatus: undefined,
        error: interrupted ? undefined : reason,
        responseParts: nextParts,
        inputRequests: (m.inputRequests || []).map((request) =>
          request.status === "pending" || request.status === "error"
            ? { ...request, status: "cancelled", error: reason }
            : request,
        ),
      };
    });

    const existing = state.messagesBySession.value[sessionId] || [];
    if (existing.some((m) => m.role === "tool" && m.streaming)) {
      const next = existing.map((m) =>
        m.role === "tool" && m.streaming
          ? { ...m, streaming: false, error: reason }
          : m,
      );
      state.setMessages(sessionId, next);
    }

    const existingThreads = state.agentThreadsBySession.value[sessionId] || [];
    if (existingThreads.some((thread) => thread.status === "running")) {
      const stoppedStatus = options.stopped ? "stopped" : "error";
      const nextThreads = existingThreads.map((thread) =>
        thread.status === "running"
          ? {
              ...thread,
              status: stoppedStatus as "stopped" | "error",
              error: options.stopped ? undefined : reason,
              finishedAt: thread.finishedAt || now,
            }
          : thread,
      );
      state.setAgentThreads(sessionId, nextThreads);
    }

    if (options.clearThoughtSummaries) {
      state.clearThoughtSummaries(sessionId);
    }

    streamState.abortController.abort("interrupt");
    state.clearStreamingState(sessionId);
    state.clearToolIndex(sessionId, streamState.streamId);
    emitAssistantStop(sessionId, options.drainSpeech);
    return true;
  }

  function stopStreaming(
    sessionId?: string,
    options: {
      reason?: string;
      markAsError?: boolean;
      drainSpeech?: boolean;
    } = {},
  ) {
    const targetSessionId = sessionId || state.activeSessionId.value;
    if (!targetSessionId) return;
    const streamState = state.streamingStateFor(targetSessionId);
    const activeAssistant = streamState?.assistantId
      ? assistantMessage(state, targetSessionId, streamState.assistantId)
      : undefined;
    const runId = streamState?.runId || activeAssistant?.runId;
    if (runId) {
      void cancelChatRun(runId).catch(() => {
        console.warn("chat run cancel failed");
      });
    } else if (streamState) {
      // Stop clicked before run_started populated runId: cancel any active
      // server-side run on this session so spawned subagents cannot outlive Stop.
      void listActiveChatRuns(targetSessionId)
        .then((runs) =>
          Promise.all(
            runs.map((run) =>
              cancelChatRun(run.run_id).catch(() => {
                console.warn("chat run cancel failed");
              }),
            ),
          ),
        )
        .catch(() => {
          console.warn("active chat run lookup failed during stop");
        });
    }
    interruptStreaming(targetSessionId, {
      reason: options.reason || "Generation stopped",
      // Without a reason this is the Stop button.
      stopped: !options.reason && options.markAsError !== false,
      markAsError: options.markAsError,
      drainSpeech: options.drainSpeech,
    });
  }

  async function resumeDurableRun(
    sessionId: string,
    assistantId: string,
    runId: string,
  ) {
    const trimmedRunId = runId.trim();
    if (!sessionId || !assistantId || !trimmedRunId) return;
    if (state.isSessionStreaming(sessionId)) return;
    const message = (state.messagesBySession.value[sessionId] || []).find(
      (candidate) => candidate.id === assistantId,
    );
    if (!message || message.role !== "assistant") return;

    let afterSequence = numericSequence(message.lastRunSequence);
    state.updateMessage(sessionId, assistantId, (current) => ({
      ...current,
      runId: trimmedRunId,
      streaming: true,
      error: undefined,
      runFailure: undefined,
      runStatus: undefined,
      lastProgressAt: Date.now(),
    }));
    const lease = state.openStream(sessionId, {
      assistantId,
      runId: trimmedRunId,
    });
    emitAssistantStart(sessionId, assistantId);

    try {
      const resumed = await resumeChatRun(trimmedRunId, lease.signal);
      if (!lease.current()) return;
      if (resumed.retried) {
        afterSequence = Math.max(
          afterSequence,
          numericSequence(resumed.last_retry_sequence),
        );
      }
      await followRun(state, lease, {
        runId: trimmedRunId,
        initialAfterSequence: afterSequence,
        onEvent: (event) =>
          handleStreamEvent(
            state,
            queryClient,
            event,
            sessionId,
            assistantId,
            lease.streamId,
          ),
      });
    } catch (error) {
      if (!lease.current()) return;
      if (!(error instanceof DOMException && error.name === "AbortError")) {
        state.updateMessage(sessionId, assistantId, (current) => ({
          ...current,
          streaming: false,
          error:
            error instanceof Error ? error.message : "Failed to resume run",
        }));
      }
    } finally {
      lease.release();
    }
  }

  async function reloadMessagesAfterCompletedRun(
    sessionId: string,
    requiredMessageIds: string[],
  ) {
    const loadMessagesFromServer = sessionActions.loadMessagesFromServer;
    if (typeof loadMessagesFromServer !== "function") return;
    const localMessages = [...(state.messagesBySession.value[sessionId] || [])];
    const localMessageCount = state.sessions.value.find(
      (session) => session.id === sessionId,
    )?.messageCount;
    try {
      await loadMessagesFromServer(sessionId, { force: true });
      const refreshed = state.messagesBySession.value[sessionId] || [];
      const refreshedIds = new Set(refreshed.map((message) => message.id));
      const missingCompletedMessage = requiredMessageIds
        .filter(Boolean)
        .some((messageId) => !refreshedIds.has(messageId));
      if (missingCompletedMessage) {
        state.setMessages(sessionId, localMessages);
        state.syncSessionMessageCount(
          sessionId,
          localMessageCount ?? localMessages.length,
        );
        console.warn("chat message refresh returned stale completed turn");
      }
    } catch {
      console.warn("chat message refresh after run failed");
    }
  }

  async function regenerateAssistant(
    options: SendPromptOptions & { messageId?: string } = {},
  ) {
    const sessionId = state.ensureSession();
    if (state.isSessionStreaming(sessionId)) return;
    const messages = state.messagesBySession.value[sessionId] || [];
    const targetIndex = options.messageId
      ? messages.findIndex((m) => m.id === options.messageId)
      : messages.findLastIndex((m) => m.role === "assistant");
    if (targetIndex === -1) return;
    const target = messages[targetIndex];
    if (!target || target.role !== "assistant" || !target.id) return;
    let lastUser: ChatMessage | undefined;
    for (let i = targetIndex - 1; i >= 0; i -= 1) {
      if (messages[i].role === "user") {
        lastUser = messages[i];
        break;
      }
    }
    if (!lastUser) return;
    await sessionActions.deleteMessagesAfter(sessionId, target.id, true);
    await sendPrompt(lastUser.content, [], undefined, {
      echoUser: false,
      agent: options.agent,
      routingAgent: options.routingAgent,
      routingTargetName: options.routingTargetName,
      teamName: options.teamName,
      projectId: options.projectId,
      skillId: options.skillId,
      chromeOnly: options.chromeOnly,
      memoryEnabled: options.memoryEnabled,
      evolvingMemoryEnabled: options.evolvingMemoryEnabled,
      beliefMemoryEnabled: options.beliefMemoryEnabled,
      agentName: options.agentName,
      agentModel: options.agentModel,
    });
  }

  return { sendPrompt, stopStreaming, regenerateAssistant, resumeDurableRun };
}

// Connects the Pinia-free reconnect loop to one stream lease. The loop only
// reads ownership; every store mutation it triggers goes through the lease, so
// a loop left over from an older stream cannot touch the active assistant.
function followRun(
  state: ChatStoreState,
  lease: StreamLease,
  options: {
    runId: string;
    initialAfterSequence?: number;
    onEvent: (event: ChatStreamEvent) => void;
  },
) {
  const { sessionId, assistantId } = lease;
  return reconnectRun({
    ...options,
    signal: lease.signal,
    current: () =>
      lease.current() &&
      Boolean(assistantMessage(state, sessionId, assistantId)),
    onEvent: lease.guard(options.onEvent),
    onRetry: lease.guard((sequence: number) =>
      state.updateMessage(sessionId, assistantId, (message) => ({
        ...message,
        streaming: true,
        error: undefined,
        lastRunSequence:
          Math.max(message.lastRunSequence || 0, sequence) || undefined,
      })),
    ),
  });
}

function assistantMessage(
  state: ChatStoreState,
  sessionId: string,
  assistantId: string,
) {
  return (state.messagesBySession.value[sessionId] || []).find(
    (message) => message.id === assistantId,
  );
}
