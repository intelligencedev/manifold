import { ref, shallowRef } from "vue";

import {
  applyStudioOps,
  getStudioProject,
  isStudioVersionConflict,
  streamStudioEvents,
  type StudioServerEvent,
} from "@/api/studio";
import { applyOps, type Op } from "@/lib/studio/model";
import type { StudioDocument } from "@/types/studio";

import type { StudioHistory } from "./studioHistory";

/** How long edits accumulate before a write is sent. */
const FLUSH_DEBOUNCE_MS = 400;

export type SyncState = "idle" | "saving" | "offline" | "conflict" | "error";

export interface StudioSyncOptions {
  history: StudioHistory;
  /** Injected in tests; defaults to the real API and a real timer. */
  api?: {
    apply: typeof applyStudioOps;
    fetch: typeof getStudioProject;
    stream: typeof streamStudioEvents;
  };
  debounceMs?: number;
  /** Distinguishes this client's writes from other clients' on the event bus. */
  origin?: string;
}

/**
 * Owns the document, applies edits optimistically, and keeps the server in
 * step.
 *
 * The shape of this is dictated by one fact: the same operation vocabulary runs
 * here and on the server. An edit is applied locally first — so the UI never
 * waits for a round trip — and the identical operations are sent on. Because
 * both sides run the same reducer, the optimistic result and the authoritative
 * one agree, and the shared conformance fixtures are what guarantee that.
 */
export function createStudioSync(options: StudioSyncOptions) {
  const history = options.history;
  const api = options.api ?? {
    apply: applyStudioOps,
    fetch: getStudioProject,
    stream: streamStudioEvents,
  };
  const debounceMs = options.debounceMs ?? FLUSH_DEBOUNCE_MS;
  const origin =
    options.origin ?? `client-${Math.random().toString(36).slice(2, 10)}`;

  // shallowRef: the document is replaced wholesale on every edit (the reducer
  // is pure), so deep reactivity would walk a large tree for nothing.
  const doc = shallowRef<StudioDocument | null>(null);
  const projectId = ref("");
  const version = ref(0);
  const state = ref<SyncState>("idle");
  const lastError = ref("");

  /** Operations applied locally but not yet acknowledged by the server. */
  let pending: Op[] = [];
  /**
   * The batch currently being written.
   *
   * Held separately from `pending` so it is still visible to `resync` as
   * unacknowledged work. Without it, the whole round trip is a window in which
   * a refetch silently discards an edit the user has already seen applied.
   */
  let inFlightBatch: Op[] = [];
  /** A resync a remote event asked for while a write was in flight. */
  let resyncWhenSettled = false;
  let inFlight = false;
  let inFlightSave: Promise<void> | undefined;
  let inFlightResync: Promise<{ dropped: number }> | undefined;
  let lastResyncResult = { dropped: 0 };
  let resyncGeneration = 0;
  let flushTimer: ReturnType<typeof setTimeout> | undefined;
  let stopStream: (() => void) | undefined;
  let lifecycle = Promise.resolve();
  let lifecycleGeneration = 0;
  let documentGeneration = 0;

  function scheduleFlush() {
    if (flushTimer !== undefined) return;
    flushTimer = setTimeout(() => {
      flushTimer = undefined;
      void flush().catch(() => {
        // The error is retained in `state`/`lastError`, and the unacknowledged
        // operations stay queued. A timer has no caller to reject to.
      });
    }, debounceMs);
  }

  function clearFlushTimer() {
    if (flushTimer === undefined) return;
    clearTimeout(flushTimer);
    flushTimer = undefined;
  }

  /**
   * Applies an edit locally and queues it for the server.
   *
   * Throws if the reducer refuses the edit, in which case nothing changed:
   * `applyOps` is atomic, so a rejected batch leaves the document untouched and
   * the caller can surface the reason.
   */
  function edit(
    ops: Op[],
    meta: { label: string; coalesceKey?: string } = { label: "Edit" },
  ) {
    const current = doc.value;
    if (!current) throw new Error("no song is open");

    const result = applyOps(current, ...ops);
    doc.value = result.doc;
    history.record({ ops, inverse: result.inverse, ...meta });
    pending = [...pending, ...ops];
    state.value = "saving";
    scheduleFlush();
  }

  /**
   * Queues operations that the caller has already applied locally.
   *
   * Undo needs this: it applies an inverse itself so it can record the redo
   * entry from the result, and would otherwise have to apply the same batch
   * twice to get it onto the wire.
   */
  function queue(ops: Op[]) {
    if (ops.length === 0) return;
    pending = [...pending, ...ops];
    state.value = "saving";
    scheduleFlush();
  }

  async function performFlush(): Promise<void> {
    if (pending.length === 0 || !projectId.value) return;

    // The batch stays visible as unacknowledged work for as long as it is in
    // flight.
    //
    // It used to move into a local variable, which left `pending` empty for the
    // whole round trip — so a `resync` triggered during that window refetched
    // the server's document and replayed nothing, silently discarding an edit
    // the user had already seen applied. That is the "I deleted a node and it
    // came back" bug: the delete was in flight, a remote event arrived, and the
    // refetched document still had the node.
    const batch = pending;
    inFlightBatch = batch;
    pending = [];
    inFlight = true;
    state.value = "saving";

    try {
      const result = await api.apply(
        projectId.value,
        version.value,
        batch,
        origin,
      );
      version.value = result.version;
      inFlightBatch = [];
      state.value = "idle";
      lastError.value = "";
    } catch (error) {
      // The batch was never acknowledged, so it goes back at the head of the
      // queue rather than being dropped: these operations are already reflected
      // in the local document, and losing them would leave the client showing
      // an edit the server never received.
      pending = [...batch, ...pending];
      inFlightBatch = [];

      if (isStudioVersionConflict(error)) {
        state.value = "conflict";
        // This flush owns the write slot, so the conflict resync must run
        // directly inside it. Going through public `resync` would wait for this
        // same flush and deadlock.
        await runResync();
      } else {
        state.value = "error";
        lastError.value =
          error instanceof Error ? error.message : String(error);
        throw error;
      }
    } finally {
      inFlight = false;
      inFlightBatch = [];

      // A remote event that arrived mid-flight deferred its resync rather than
      // fetching a document the server was in the middle of changing. Now that
      // the round trip has settled, it is safe to run.
      if (resyncWhenSettled) {
        resyncWhenSettled = false;
        await runResync();
      }
      if (pending.length > 0 && state.value !== "error") scheduleFlush();
    }
  }

  /** Writes the next queued batch, or joins the write already in progress. */
  function flush(): Promise<void> {
    if (inFlightSave) return inFlightSave;
    // A timer or explicit flush can fire while a snapshot fetch is pending.
    // Wait for its replay before sending anything from that document version.
    if (inFlightResync) return inFlightResync.then(() => flush());
    if (pending.length === 0 || !projectId.value) return Promise.resolve();

    const saving = performFlush();
    inFlightSave = saving;
    void saving.then(
      () => {
        if (inFlightSave === saving) inFlightSave = undefined;
      },
      () => {
        if (inFlightSave === saving) inFlightSave = undefined;
      },
    );
    return saving;
  }

  /**
   * Forces every queued edit through the server, including edits queued while
   * an earlier batch was in flight. Rejects on the first failed write without
   * discarding the document or any unacknowledged operations.
   */
  async function drain(): Promise<void> {
    clearFlushTimer();

    try {
      while (inFlightSave || inFlightResync || pending.length > 0) {
        if (inFlightSave) await inFlightSave;
        else if (inFlightResync) await inFlightResync;
        else await flush();
      }
    } finally {
      // A flush/resync completed during the drain may have scheduled the next
      // debounce. Do not leave it behind when close is about to clear state.
      clearFlushTimer();
    }
  }

  /**
   * Rebuilds local state from the server, then replays anything still pending
   * on top.
   *
   * This is the conflict path: another writer moved the document on, so the
   * local document is our edits layered over a base that no longer exists.
   * Refetching gives the true base; replaying puts our unacknowledged work back.
   * A pending operation that the reducer now refuses is dropped rather than
   * retried forever — the state it assumed is gone — and the count is surfaced
   * so the UI can say so rather than losing work silently.
   */
  async function performResync(): Promise<{ dropped: number }> {
    const id = projectId.value;
    const generation = documentGeneration;
    if (!id) return { dropped: 0 };

    const detail = await api.fetch(id);
    // A close or project switch happened while the fetch was outstanding.
    // That response belongs to the old document and must not resurrect it or
    // overwrite the newly opened one.
    if (projectId.value !== id || documentGeneration !== generation) {
      return { dropped: 0 };
    }
    let next = detail.document;
    version.value = detail.version;

    const replayed: Op[] = [];
    let dropped = 0;
    // In-flight work first: it was applied locally before anything still
    // queued, so replaying it in the other order would rebuild the document
    // from operations that never saw each other in that sequence.
    for (const op of [...inFlightBatch, ...pending]) {
      try {
        next = applyOps(next, op).doc;
        replayed.push(op);
      } catch {
        dropped += 1;
      }
    }

    doc.value = next;
    pending = replayed;

    // History entries were recorded against a document that no longer exists,
    // so replaying them would apply operations to state they were never
    // computed from.
    history.clear();

    state.value = pending.length > 0 ? "saving" : "idle";
    if (pending.length > 0) scheduleFlush();
    return { dropped };
  }

  function runResync(): Promise<{ dropped: number }> {
    if (inFlightResync) return inFlightResync;

    const syncing = performResync();
    inFlightResync = syncing;
    void syncing.then(
      (result) => {
        lastResyncResult = result;
        resyncGeneration += 1;
        if (inFlightResync === syncing) inFlightResync = undefined;
      },
      (error) => {
        state.value = "error";
        lastError.value =
          error instanceof Error ? error.message : String(error);
        if (inFlightResync === syncing) inFlightResync = undefined;
      },
    );
    return syncing;
  }

  /** Serializes an explicit resync behind a write already in progress. */
  async function resync(): Promise<{ dropped: number }> {
    const generation = resyncGeneration;
    if (inFlightSave) await inFlightSave;
    if (resyncGeneration !== generation) return lastResyncResult;
    return runResync();
  }

  /** Handles one event from the server stream. */
  function ingest(event: StudioServerEvent) {
    if (event.origin === origin) {
      // Our own write coming back. It is already applied locally.
      return;
    }

    if (event.type === "snapshot") {
      if (event.version === version.value) return;
      if (inFlight) resyncWhenSettled = true;
      else void resync().catch(() => undefined);
      return;
    }

    if (event.type !== "op_applied" || !event.ops) return;

    // With unacknowledged local edits, applying a remote batch inline would
    // interleave two histories against different bases. Resync handles that
    // case properly, so defer to it rather than guessing.
    if (inFlight) {
      // Fetching now would race the write we are waiting on: the server may or
      // may not have committed it yet, and the answer decides whether our own
      // edit survives. Deferred until `flush` settles, where the outcome is
      // known.
      resyncWhenSettled = true;
      return;
    }

    if (pending.length > 0) {
      void resync().catch(() => undefined);
      return;
    }

    const current = doc.value;
    if (!current) return;

    try {
      doc.value = applyOps(current, ...event.ops).doc;
      version.value = event.version;
    } catch {
      // The remote batch did not apply to what we hold, which means we are
      // further out of step than the event implies.
      void resync().catch(() => undefined);
    }
  }

  /** Opens a song and starts listening for other clients' edits. */
  async function open(id: string): Promise<void> {
    const generation = ++lifecycleGeneration;
    const opening = lifecycle.then(async () => {
      // A newer open/close superseded this request before it got the lock.
      if (generation !== lifecycleGeneration) return;

      await closeCurrent();
      if (generation !== lifecycleGeneration) return;

      const detail = await api.fetch(id);
      if (generation !== lifecycleGeneration) return;

      documentGeneration += 1;
      projectId.value = id;
      doc.value = detail.document;
      version.value = detail.version;
      pending = [];
      history.clear();
      state.value = "idle";
      lastError.value = "";

      stopStream = api.stream(id, ingest, () => {
        // The stream dropped. The document is still usable; it is simply no
        // longer live, and a resync on reconnect brings it back.
        state.value = "offline";
      });
    });
    lifecycle = opening.catch(() => undefined);
    return opening;
  }

  async function closeCurrent(): Promise<void> {
    await drain();

    stopStream?.();
    stopStream = undefined;
    documentGeneration += 1;
    pending = [];
    doc.value = null;
    projectId.value = "";
    version.value = 0;
    inFlightBatch = [];
    resyncWhenSettled = false;
    state.value = "idle";
    lastError.value = "";
  }

  function close(): Promise<void> {
    const generation = ++lifecycleGeneration;
    const closing = lifecycle.then(async () => {
      if (generation !== lifecycleGeneration) return;
      await closeCurrent();
    });
    lifecycle = closing.catch(() => undefined);
    return closing;
  }

  return {
    doc,
    version,
    projectId,
    state,
    lastError,
    origin,
    edit,
    queue,
    flush,
    save: drain,
    drain,
    resync,
    ingest,
    open,
    close,
    hasUnsaved: () =>
      pending.length > 0 || inFlightBatch.length > 0 || inFlight,
    pendingCount: () => pending.length,
  };
}

export type StudioSync = ReturnType<typeof createStudioSync>;
