import { defineStore } from "pinia";
import { computed } from "vue";

import { applyOps, type Op } from "@/lib/studio/model";

import { createStudioHistory } from "./studioHistory";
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

  return {
    doc,
    isOpen,
    name,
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
    close: sync.close,
    edit,
    undo,
    redo,
    flush: sync.flush,
    resync: sync.resync,
  };
});
