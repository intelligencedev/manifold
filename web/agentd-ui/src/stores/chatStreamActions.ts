import { responseTiming } from "@/lib/responseTiming";
import {
  cancelChatRun,
  generateChatSessionTitle,
  resumeChatRun,
  startChatRun,
  streamChatRunEvents,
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
import { stripLeadingChatMention } from "@/utils/chatMentions";
import { createId } from "@/utils/uuid";
import { emitAssistantStop } from "@/lib/tts/supertonic/speechBus";
import { notifyDesktopRunCompleted } from "@/lib/desktopNotifications";

type QueryInvalidator = {
  invalidateQueries(options: { queryKey: string[] }): unknown;
};

type SendPromptOptions = {
  echoUser?: boolean;
  specialist?: string;
  routingSpecialist?: string;
  routingTargetName?: string;
  teamName?: string;
  projectId?: string;
  skillId?: string;
  image?: boolean;
  imageSize?: string;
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
    const streamId = createId();
    const visible = responseTiming(assistantId, () => {
      const active = state.streamingStateFor(sessionId);
      return (
        state.activeSessionId.value === sessionId &&
        (!active || active.streamId === streamId)
      );
    });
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

    const controller = new AbortController();
    controller.signal.addEventListener(
      "abort",
      () => {
        console.warn("chat stream aborted", {
          sessionId,
          assistantId,
          reason: controller.signal.reason,
        });
      },
      { once: true },
    );
    state.setStreamingState(sessionId, {
      assistantId,
      abortController: controller,
      streamId,
    });
    state.toolIndexFor(sessionId, streamId);
    let completedNormally = false;

    try {
      let promptToSend = stripLeadingChatMention(
        content,
        options.routingTargetName ||
          options.routingSpecialist ||
          options.specialist ||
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

      const onEvent = (event: ChatStreamEvent) => {
        if (!state.isStreamCurrent(sessionId, streamId)) return;
        handleStreamEvent(
          state,
          queryClient,
          event,
          sessionId,
          assistantId,
          streamId,
        );
        if (
          (event.type === "delta" || event.type === "final") &&
          event.data?.trim()
        ) {
          const run = state.streamingStateFor(sessionId)?.runId;
          if (run)
            visible(run, event.type === "delta" ? "streamed" : "nonstream");
        }
      };
      if (imageFiles.length) {
        await streamAgentVisionRun({
          prompt: promptToSend,
          sessionId,
          userMessageId,
          assistantMessageId: assistantId,
          files: imageFiles,
          signal: controller.signal,
          onEvent,
          specialist: options.specialist,
          teamName: options.teamName,
          projectId: options.projectId,
          skillId: options.skillId,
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
          signal: controller.signal,
          onEvent,
          specialist: options.specialist,
          teamName: options.teamName,
          projectId: options.projectId,
          skillId: options.skillId,
          memoryEnabled: options.memoryEnabled,
          evolvingMemoryEnabled: options.evolvingMemoryEnabled,
          beliefMemoryEnabled: options.beliefMemoryEnabled,
          image: options.image,
          imageSize: options.imageSize,
        });
        onEvent({
          type: "run_started",
          run_id: run.run_id,
          session_id: run.session_id,
        });
        await streamDurableRunEventsWithReconnect(state, {
          sessionId,
          assistantId,
          streamId,
          runId: run.run_id,
          signal: controller.signal,
          onEvent,
        });
      }
      const assistant = assistantMessage(state, sessionId, assistantId);
      completedNormally = Boolean(
        assistant && !assistant.streaming && !assistant.error,
      );
    } catch (error: any) {
      if (error instanceof DOMException && error.name === "AbortError") {
        console.warn("chat stream aborted (fetch)", {
          sessionId,
          assistantId,
          reason: controller.signal.reason,
        });
      } else {
        console.warn("chat stream error", error);
      }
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
      const shouldRefreshMessages =
        completedNormally && state.isStreamCurrent(sessionId, streamId);
      if (state.isStreamCurrent(sessionId, streamId)) {
        state.clearStreamingState(sessionId);
        state.clearToolIndex(sessionId, streamId);
      }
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
    } catch (error) {
      console.warn("auto-title failed", error);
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
      return {
        ...m,
        streaming: false,
        interrupted,
        error: interrupted ? undefined : reason,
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

    if (options.clearThoughtSummaries) {
      state.clearThoughtSummaries(sessionId);
    }

    streamState.abortController.abort("interrupt");
    state.clearStreamingState(sessionId);
    state.clearToolIndex(sessionId, streamState.streamId);
    emitAssistantStop(sessionId);
    return true;
  }

  function stopStreaming(
    sessionId?: string,
    options: { reason?: string; markAsError?: boolean } = {},
  ) {
    const targetSessionId = sessionId || state.activeSessionId.value;
    if (!targetSessionId) return;
    const streamState = state.streamingStateFor(targetSessionId);
    if (streamState?.runId) {
      void cancelChatRun(streamState.runId).catch((error) => {
        console.warn("chat run cancel failed", error);
      });
    }
    if (
      !interruptStreaming(targetSessionId, {
        reason: options.reason || "Generation stopped",
        markAsError: options.markAsError,
      })
    )
      return;
    console.warn("chat stopStreaming called", { sessionId: targetSessionId });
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

    const streamId = createId();
    const controller = new AbortController();
    let afterSequence = numericSequence(message.lastRunSequence);
    state.updateMessage(sessionId, assistantId, (current) => ({
      ...current,
      runId: trimmedRunId,
      streaming: true,
      error: undefined,
    }));
    state.setStreamingState(sessionId, {
      assistantId,
      abortController: controller,
      streamId,
      runId: trimmedRunId,
    });
    state.toolIndexFor(sessionId, streamId);

    try {
      const resumed = await resumeChatRun(trimmedRunId);
      if (resumed.retried) {
        afterSequence = Math.max(
          afterSequence,
          numericSequence(resumed.last_retry_sequence),
        );
      }
      await streamDurableRunEventsWithReconnect(state, {
        sessionId,
        assistantId,
        streamId,
        runId: trimmedRunId,
        signal: controller.signal,
        initialAfterSequence: afterSequence,
        onEvent: (event) =>
          handleStreamEvent(
            state,
            queryClient,
            event,
            sessionId,
            assistantId,
            streamId,
          ),
      });
    } catch (error) {
      if (!(error instanceof DOMException && error.name === "AbortError")) {
        state.updateMessage(sessionId, assistantId, (current) => ({
          ...current,
          streaming: false,
          error:
            error instanceof Error ? error.message : "Failed to resume run",
        }));
      }
    } finally {
      if (state.isStreamCurrent(sessionId, streamId)) {
        state.clearStreamingState(sessionId);
        state.clearToolIndex(sessionId, streamId);
      }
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
        console.warn("chat message refresh returned stale completed turn", {
          sessionId,
          requiredMessageIds,
        });
      }
    } catch (error) {
      console.warn("chat message refresh after run failed", error);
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
      specialist: options.specialist,
      routingSpecialist: options.routingSpecialist,
      routingTargetName: options.routingTargetName,
      teamName: options.teamName,
      projectId: options.projectId,
      skillId: options.skillId,
      memoryEnabled: options.memoryEnabled,
      evolvingMemoryEnabled: options.evolvingMemoryEnabled,
      beliefMemoryEnabled: options.beliefMemoryEnabled,
      agentName: options.agentName,
      agentModel: options.agentModel,
    });
  }

  return { sendPrompt, stopStreaming, regenerateAssistant, resumeDurableRun };
}

function numericSequence(value: unknown) {
  const sequence = typeof value === "number" ? value : Number(value);
  return Number.isFinite(sequence) && sequence > 0 ? sequence : 0;
}

const streamReconnectBackoffMs = [500, 1000, 2000, 4000, 8000, 15000, 30000];
// A stream that stayed open this long reached a healthy server, even if the run
// produced no events while it was connected.
const healthyStreamMs = 20000;
// How long to keep reaching for a run that has not finished. The old budget was
// six attempts, which a network drop of more than ~30s exhausted -- and because
// it only reset when new events arrived, a run parked on an approval prompt
// (which emits nothing) could never earn the budget back. Recovery is bounded
// by time offline instead, so an outage the run outlives is survivable.
const streamReconnectWindowMs = 5 * 60 * 1000;

type ReconnectingRunOptions = {
  sessionId: string;
  assistantId: string;
  streamId: string;
  runId: string;
  signal: AbortSignal;
  initialAfterSequence?: number;
  onEvent: (event: ChatStreamEvent) => void;
};

async function streamDurableRunEventsWithReconnect(
  state: ChatStoreState,
  options: ReconnectingRunOptions,
) {
  const { sessionId, assistantId, streamId, runId, signal, onEvent } = options;
  let consecutiveFailures = 0;
  let offlineSince = 0;
  let nextAfterSequence = numericSequence(options.initialAfterSequence);
  let needsAttach = false;
  let lastError: unknown;

  const noteHealthy = () => {
    consecutiveFailures = 0;
    offlineSince = 0;
  };
  const noteFailure = () => {
    if (!offlineSince) offlineSince = Date.now();
    consecutiveFailures += 1;
  };
  const recoveryWindowElapsed = () =>
    offlineSince > 0 && Date.now() - offlineSince >= streamReconnectWindowMs;

  while (state.isStreamCurrent(sessionId, streamId)) {
    throwIfAborted(signal);

    if (needsAttach) {
      const delay = reconnectDelay(consecutiveFailures);
      await sleep(delay, signal);
      try {
        const resumed = await resumeChatRun(runId);
        const retrySequence = resumed.retried
          ? numericSequence(resumed.last_retry_sequence)
          : 0;
        nextAfterSequence = Math.max(
          nextAfterSequence,
          currentRunSequence(state, sessionId, assistantId),
          retrySequence,
        );
        state.updateMessage(sessionId, assistantId, (message) => ({
          ...message,
          streaming: true,
          error: undefined,
          lastRunSequence:
            Math.max(message.lastRunSequence || 0, retrySequence) || undefined,
        }));
        needsAttach = false;
      } catch (error) {
        if (isAbortError(error)) throw error;
        lastError = error;
        if (isFatalStreamError(error)) throw error;
        noteFailure();
        if (recoveryWindowElapsed()) throw error;
        continue;
      }
    }

    const beforeSequence = Math.max(
      nextAfterSequence,
      currentRunSequence(state, sessionId, assistantId),
    );
    const connectedAt = Date.now();
    try {
      await streamChatRunEvents({
        runId,
        after: beforeSequence,
        signal,
        onEvent,
      });
      if (!assistantMessageStreaming(state, sessionId, assistantId)) return;
      lastError = new Error("Stream closed before run completed");
    } catch (error) {
      if (isAbortError(error)) throw error;
      lastError = error;
    }

    if (!state.isStreamCurrent(sessionId, streamId)) return;
    const currentMessage = assistantMessage(state, sessionId, assistantId);
    const afterSequence = currentRunSequence(state, sessionId, assistantId);
    // A run parked on an approval prompt emits no events for as long as the
    // user takes to answer, so new sequences alone cannot prove the connection
    // is healthy -- a connection that stayed open counts too. Without this the
    // retry budget only ever drains while a run waits for input, and the client
    // gives up exactly when the approval card is about to arrive.
    if (
      afterSequence > beforeSequence ||
      Date.now() - connectedAt >= healthyStreamMs
    ) {
      noteHealthy();
    }
    const fatal = isFatalStreamError(lastError);
    if (!currentMessage?.streaming && !(currentMessage?.error && !fatal))
      return;

    if (fatal) throw lastError;
    noteFailure();
    if (recoveryWindowElapsed()) throw lastError;
    nextAfterSequence = Math.max(nextAfterSequence, afterSequence);
    needsAttach = true;
    state.updateMessage(sessionId, assistantId, (message) => ({
      ...message,
      streaming: true,
      error: undefined,
    }));
  }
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

function assistantMessageStreaming(
  state: ChatStoreState,
  sessionId: string,
  assistantId: string,
) {
  return Boolean(assistantMessage(state, sessionId, assistantId)?.streaming);
}

function currentRunSequence(
  state: ChatStoreState,
  sessionId: string,
  assistantId: string,
) {
  return numericSequence(
    assistantMessage(state, sessionId, assistantId)?.lastRunSequence,
  );
}

// Errors worth giving up on immediately. Everything else -- a dropped
// connection, a timeout, a 5xx -- is treated as recoverable and retried until
// the recovery window elapses.
function isFatalStreamError(error: unknown) {
  if (isAbortError(error)) return true;
  const message = error instanceof Error ? error.message : String(error || "");
  const statusMatch = message.match(/\((\d{3})\)/);
  if (!statusMatch) {
    const lower = message.toLowerCase();
    return (
      lower.includes("unauthorized") ||
      lower.includes("forbidden") ||
      lower.includes("not found")
    );
  }
  const status = Number(statusMatch[1]);
  return !(status === 408 || status === 409 || status === 429 || status >= 500);
}

function reconnectDelay(failures: number) {
  const index = Math.max(
    0,
    Math.min(failures - 1, streamReconnectBackoffMs.length - 1),
  );
  return streamReconnectBackoffMs[index];
}

function sleep(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    if (signal.aborted) {
      reject(abortError());
      return;
    }
    const done = () => {
      window.clearTimeout(timeout);
      signal.removeEventListener("abort", onAbort);
      window.removeEventListener("online", onOnline);
    };
    const timeout = window.setTimeout(() => {
      done();
      resolve();
    }, ms);
    // Coming back online is the signal we are waiting for -- take it rather
    // than sitting out the rest of the backoff.
    const onOnline = () => {
      done();
      resolve();
    };
    const onAbort = () => {
      done();
      reject(abortError());
    };
    signal.addEventListener("abort", onAbort, { once: true });
    window.addEventListener("online", onOnline, { once: true });
  });
}

function throwIfAborted(signal: AbortSignal) {
  if (signal.aborted) throw abortError();
}

function isAbortError(error: unknown) {
  return error instanceof DOMException && error.name === "AbortError";
}

function abortError() {
  return new DOMException("Aborted", "AbortError");
}
