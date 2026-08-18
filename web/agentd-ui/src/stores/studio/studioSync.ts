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
  let flushTimer: ReturnType<typeof setTimeout> | undefined;
  let stopStream: (() => void) | undefined;

  function scheduleFlush() {
    if (flushTimer !== undefined) return;
    flushTimer = setTimeout(() => {
      flushTimer = undefined;
      void flush();
    }, debounceMs);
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
    scheduleFlush();
  }

  async function flush(): Promise<void> {
    if (inFlight || pending.length === 0 || !projectId.value) return;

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
        await resync();
      } else {
        state.value = "error";
        lastError.value =
          error instanceof Error ? error.message : String(error);
      }
    } finally {
      inFlight = false;
      inFlightBatch = [];

      // A remote event that arrived mid-flight deferred its resync rather than
      // fetching a document the server was in the middle of changing. Now that
      // the round trip has settled, it is safe to run.
      if (resyncWhenSettled) {
        resyncWhenSettled = false;
        void resync();
      }
      if (pending.length > 0 && state.value !== "error") scheduleFlush();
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
  async function resync(): Promise<{ dropped: number }> {
    if (!projectId.value) return { dropped: 0 };

    const detail = await api.fetch(projectId.value);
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

  /** Handles one event from the server stream. */
  function ingest(event: StudioServerEvent) {
    if (event.origin === origin) {
      // Our own write coming back. It is already applied locally.
      return;
    }

    if (event.type === "snapshot") {
      if (event.version === version.value) return;
      if (inFlight) resyncWhenSettled = true;
      else void resync();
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
      void resync();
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
      void resync();
    }
  }

  /** Opens a song and starts listening for other clients' edits. */
  async function open(id: string): Promise<void> {
    close();
    projectId.value = id;
    const detail = await api.fetch(id);
    doc.value = detail.document;
    version.value = detail.version;
    pending = [];
    history.clear();
    state.value = "idle";

    stopStream = api.stream(id, ingest, () => {
      // The stream dropped. The document is still usable; it is simply no
      // longer live, and a resync on reconnect brings it back.
      state.value = "offline";
    });
  }

  function close() {
    stopStream?.();
    stopStream = undefined;
    if (flushTimer !== undefined) {
      clearTimeout(flushTimer);
      flushTimer = undefined;
    }
    pending = [];
    doc.value = null;
    projectId.value = "";
    version.value = 0;
    inFlightBatch = [];
    resyncWhenSettled = false;
    state.value = "idle";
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
    resync,
    ingest,
    open,
    close,
    pendingCount: () => pending.length,
  };
}

export type StudioSync = ReturnType<typeof createStudioSync>;
