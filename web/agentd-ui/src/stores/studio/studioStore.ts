import { defineStore } from "pinia";
import { computed, markRaw } from "vue";

import { applyOps, type Op } from "@/lib/studio/model";

import { createStudioEngine } from "./studioEngine";
import { createStudioGraphView } from "./studioGraphView";
import { createStudioHistory } from "./studioHistory";
import { createStudioRender } from "./studioRender";
import { createStudioSync } from "./studioSync";

/**
 * The Studio workstation store: one open song, its edit history, and the sync
 * loop that keeps the server in step.
 *
 * Composed from factories rather than written as one block, following the chat
 * store: each piece is independently testable, and the store is the composition
 * root that wires them together. The one thing that cannot live in a factory is
 * undo, because it spans both — it reads history and writes through sync.
 */
export const useStudioStore = defineStore("studio", () => {
  const history = createStudioHistory();
  const sync = createStudioSync({ history });
  // The engine watches the document the sync layer owns, so an edit reaches
  // audio by the same path it reaches the server: there is no second copy of
  // the song to keep in step.
  const engine = createStudioEngine({ doc: sync.doc });
  // Rendering reads the same document, in a Worker, through the same engine
  // the worklet runs — which is what makes a bounce match what was heard.
  const render = createStudioRender({ doc: sync.doc });
  // The canvas edits through the same `edit` every other client uses, so a
  // drag is indistinguishable from an operation an agent sent.
  const graphView = createStudioGraphView({ doc: sync.doc, edit });

  const doc = computed(() => sync.doc.value);
  const isOpen = computed(() => sync.doc.value !== null);
  const name = computed(() => sync.doc.value?.name ?? "");

  /** Applies an edit optimistically and queues it for the server. */
  function edit(ops: Op[], meta: { label: string; coalesceKey?: string }) {
    sync.edit(ops, meta);
  }

  /**
   * Undoes the newest step.
   *
   * The inverse is applied through the same path as any other edit, so the
   * server sees an ordinary operation batch rather than a special "undo"
   * message. That is what lets undo work across clients and agents without any
   * of them needing to know another client's history.
   */
  function undo(): boolean {
    const entry = history.takeUndo();
    const current = sync.doc.value;
    if (!entry || !current) return false;

    let result;
    try {
      result = applyOps(current, ...entry.inverse);
    } catch {
      // The document has moved beyond what this entry was recorded against.
      // Dropping the whole history is the honest response: replaying older
      // entries would apply them to state they were never computed from.
      history.clear();
      return false;
    }

    sync.doc.value = result.doc;
    history.commitUndo(entry, result.inverse);
    sync.queue(entry.inverse);
    return true;
  }

  /** Redoes the newest undone step. */
  function redo(): boolean {
    const entry = history.takeRedo();
    const current = sync.doc.value;
    if (!entry || !current) return false;

    let result;
    try {
      result = applyOps(current, ...entry.inverse);
    } catch {
      history.clear();
      return false;
    }

    sync.doc.value = result.doc;
    history.commitRedo(entry, result.inverse);
    sync.queue(entry.inverse);
    return true;
  }

  /**
   * Starts audio. Must be called from a user gesture, because browsers refuse
   * to start a context otherwise.
   */
  async function startAudio(): Promise<void> {
    await engine.start();
  }

  return {
    doc,
    isOpen,
    name,

    // markRaw, because Pinia calls reactive() on what a store returns and
    // reactive() unwraps nested refs. Without it `graph.flow` would be a plain
    // Projection at runtime while every consumer reads `graph.flow.value`, so
    // the canvas would render nothing and the types would look fine. The refs
    // inside stay reactive; only the container is skipped.
    graph: markRaw(graphView),

    engineStatus: engine.status,
    engineRunning: engine.isRunning,
    engineError: engine.lastError,
    engineLoad: engine.load,
    engineOverruns: engine.overruns,
    unsupportedNodes: engine.unsupported,
    meters: engine.meters,
    masterPeak: engine.masterPeak,
    positionTick: engine.positionTick,
    playing: engine.playing,

    rendering: render.rendering,
    renderProgress: render.progress,
    renderError: render.lastError,
    renderResult: render.result,
    render: render.render,
    cancelRender: render.cancel,

    startAudio,
    stopAudio: engine.shutdown,
    play: engine.play,
    pause: engine.pause,
    seek: engine.seek,
    setNodeParam: engine.setParam,
    // Tempo reaches the engine directly. Persisting it as a document edit is
    // Phase 5's tempo lane; until then a change is audible but not saved, which
    // the transport bar's readout makes obvious.
    setTempoBpm: engine.setTempo,
    version: sync.version,
    projectId: sync.projectId,
    syncState: sync.state,
    lastError: sync.lastError,
    canUndo: history.canUndo,
    canRedo: history.canRedo,
    undoLabel: history.undoLabel,
    redoLabel: history.redoLabel,
    historyDepth: history.depth,

    open: sync.open,
    close: async () => {
      await sync.close();
      await engine.shutdown();
    },
    edit,
    undo,
    redo,
    save: sync.save,
    drain: sync.drain,
    hasUnsaved: sync.hasUnsaved,
    flush: sync.flush,
    resync: sync.resync,
  };
});
