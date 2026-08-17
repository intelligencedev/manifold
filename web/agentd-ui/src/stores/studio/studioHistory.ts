import { ref, computed } from "vue";

import type { Op } from "@/lib/studio/model";

/** One undoable step. */
export interface HistoryEntry {
  /** What was applied. */
  ops: Op[];
  /** What undoes it, already ordered for replay. */
  inverse: Op[];
  /** Shown in the history UI ("Move 12 notes"). */
  label: string;
  /**
   * Consecutive entries sharing a key merge into one step. A fader drag emits
   * an operation per pointer move; without this, undo would step back through
   * a hundred intermediate values instead of the gesture the user made.
   */
  coalesceKey?: string;
  at: number;
}

/** How long a coalescing window stays open after the last edit. */
const COALESCE_WINDOW_MS = 600;

/** Entries kept before the oldest is discarded. */
const MAX_DEPTH = 200;

export function createStudioHistory(options: { now?: () => number } = {}) {
  const now = options.now ?? (() => Date.now());

  const undoStack = ref<HistoryEntry[]>([]);
  const redoStack = ref<HistoryEntry[]>([]);

  const canUndo = computed(() => undoStack.value.length > 0);
  const canRedo = computed(() => redoStack.value.length > 0);
  const undoLabel = computed(() => undoStack.value.at(-1)?.label ?? "");
  const redoLabel = computed(() => redoStack.value.at(-1)?.label ?? "");

  /**
   * Records an applied edit.
   *
   * Any new edit clears the redo stack: once history diverges, the old redo
   * entries describe a document that no longer exists, and replaying them would
   * apply operations against state they were never computed from.
   */
  function record(entry: Omit<HistoryEntry, "at">) {
    redoStack.value = [];

    const previous = undoStack.value.at(-1);
    const mergeable =
      previous !== undefined &&
      entry.coalesceKey !== undefined &&
      previous.coalesceKey === entry.coalesceKey &&
      now() - previous.at <= COALESCE_WINDOW_MS;

    if (mergeable && previous) {
      // Forward operations append; inverses prepend, because undoing the merged
      // step has to reverse the newest edit first.
      previous.ops = [...previous.ops, ...entry.ops];
      previous.inverse = [...entry.inverse, ...previous.inverse];
      previous.at = now();
      return;
    }

    undoStack.value = [
      ...undoStack.value.slice(-(MAX_DEPTH - 1)),
      { ...entry, at: now() },
    ];
  }

  /**
   * Pops the newest entry for undoing. The caller applies the returned
   * `inverse` and reports back through `commitUndo`, so a failed application
   * does not silently lose the step.
   */
  function takeUndo(): HistoryEntry | undefined {
    return undoStack.value.at(-1);
  }

  function commitUndo(entry: HistoryEntry, appliedInverse: Op[]) {
    undoStack.value = undoStack.value.slice(0, -1);
    // The redo entry swaps roles: redoing means applying what was undone, and
    // its inverse is what the undo just produced.
    redoStack.value = [
      ...redoStack.value,
      { ...entry, ops: entry.inverse, inverse: appliedInverse },
    ];
  }

  function takeRedo(): HistoryEntry | undefined {
    return redoStack.value.at(-1);
  }

  function commitRedo(entry: HistoryEntry, appliedInverse: Op[]) {
    redoStack.value = redoStack.value.slice(0, -1);
    undoStack.value = [
      ...undoStack.value,
      { ...entry, ops: entry.inverse, inverse: appliedInverse },
    ];
  }

  /**
   * Discards everything. Used when the document is replaced wholesale — after a
   * conflict resync, or on opening another song — because entries recorded
   * against the old document cannot be replayed against the new one.
   */
  function clear() {
    undoStack.value = [];
    redoStack.value = [];
  }

  return {
    canUndo,
    canRedo,
    undoLabel,
    redoLabel,
    depth: computed(() => undoStack.value.length),
    record,
    takeUndo,
    commitUndo,
    takeRedo,
    commitRedo,
    clear,
  };
}

export type StudioHistory = ReturnType<typeof createStudioHistory>;
