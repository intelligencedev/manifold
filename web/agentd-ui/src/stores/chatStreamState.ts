import type { ChatStoreRefs, StreamState } from "@/stores/chatStoreState";
import { createId } from "@/utils/uuid";

/**
 * One stream's claim on a conversation. Only the newest lease of a session is
 * current; a callback from an older stream sees current() === false and must
 * not touch the session. guard() wraps a callback with that check, and
 * release() hands the session back only if this lease still owns it.
 */
export type StreamLease = {
  readonly sessionId: string;
  readonly assistantId: string;
  readonly streamId: string;
  readonly signal: AbortSignal;
  current(): boolean;
  guard<A extends unknown[]>(
    callback: (...args: A) => void,
  ): (...args: A) => void;
  release(): void;
};

export function createStreamStateActions(refs: ChatStoreRefs) {
  function streamingStateFor(sessionId: string) {
    return refs.streamingStateBySession.value[sessionId];
  }
  function setStreamingState(sessionId: string, state: StreamState) {
    refs.streamingStateBySession.value = {
      ...refs.streamingStateBySession.value,
      [sessionId]: state,
    };
  }
  function clearStreamingState(sessionId: string) {
    if (!(sessionId in refs.streamingStateBySession.value)) return;
    const { [sessionId]: _removed, ...rest } =
      refs.streamingStateBySession.value;
    refs.streamingStateBySession.value = rest;
  }
  function clearToolIndex(sessionId: string, streamId: string) {
    const entry = refs.toolMessageIndex.get(sessionId);
    if (entry?.streamId === streamId) refs.toolMessageIndex.delete(sessionId);
  }
  function isStreamCurrent(sessionId: string, streamId: string) {
    const state = streamingStateFor(sessionId);
    return Boolean(state && state.streamId === streamId);
  }
  /** Claims the session for a new stream. The caller must release() it. */
  function openStream(
    sessionId: string,
    options: { assistantId: string; runId?: string },
  ): StreamLease {
    const streamId = createId();
    const abortController = new AbortController();
    setStreamingState(sessionId, {
      assistantId: options.assistantId,
      abortController,
      streamId,
      runId: options.runId,
    });
    toolIndexFor(refs, sessionId, streamId);
    const current = () =>
      !abortController.signal.aborted && isStreamCurrent(sessionId, streamId);
    return {
      sessionId,
      assistantId: options.assistantId,
      streamId,
      signal: abortController.signal,
      current,
      guard:
        (callback) =>
        (...args) => {
          if (current()) callback(...args);
        },
      release: () => {
        if (!isStreamCurrent(sessionId, streamId)) return;
        clearStreamingState(sessionId);
        clearToolIndex(sessionId, streamId);
      },
    };
  }
  return {
    openStream,
    isSessionStreaming: (sessionId: string) =>
      streamingStateFor(sessionId) !== undefined,
    streamingStateFor,
    setStreamingState,
    clearStreamingState,
    toolIndexFor: (sessionId: string, streamId: string) =>
      toolIndexFor(refs, sessionId, streamId),
    clearToolIndex,
    isStreamCurrent,
  };
}

function toolIndexFor(
  refs: ChatStoreRefs,
  sessionId: string,
  streamId: string,
) {
  let entry = refs.toolMessageIndex.get(sessionId);
  if (!entry || entry.streamId !== streamId) {
    entry = { streamId, index: new Map<string, string>() };
    refs.toolMessageIndex.set(sessionId, entry);
  }
  return entry.index;
}
