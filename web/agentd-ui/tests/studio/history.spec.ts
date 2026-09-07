import { describe, expect, it } from "vitest";

import type { Op } from "@/lib/studio/model";
import { createStudioHistory } from "@/stores/studio/studioHistory";

function op(name: string): Op {
  return { op: "project.rename", args: { name } };
}

describe("studio history", () => {
  it("starts empty", () => {
    const h = createStudioHistory();
    expect(h.canUndo.value).toBe(false);
    expect(h.canRedo.value).toBe(false);
  });

  it("records a step and exposes its label", () => {
    const h = createStudioHistory();
    h.record({ ops: [op("A")], inverse: [op("Base")], label: "Rename" });

    expect(h.canUndo.value).toBe(true);
    expect(h.undoLabel.value).toBe("Rename");
    expect(h.depth.value).toBe(1);
  });

  // A fader drag emits an operation per pointer move. Without coalescing, undo
  // would step back through a hundred intermediate values rather than the one
  // gesture the user made.
  it("merges consecutive edits sharing a coalesce key", () => {
    let clock = 1000;
    const h = createStudioHistory({ now: () => clock });

    h.record({
      ops: [op("A")],
      inverse: [op("Base")],
      label: "Fader",
      coalesceKey: "vol",
    });
    clock += 100;
    h.record({
      ops: [op("B")],
      inverse: [op("A")],
      label: "Fader",
      coalesceKey: "vol",
    });
    clock += 100;
    h.record({
      ops: [op("C")],
      inverse: [op("B")],
      label: "Fader",
      coalesceKey: "vol",
    });

    expect(h.depth.value).toBe(1);

    const entry = h.takeUndo();
    expect(entry?.ops).toHaveLength(3);
    // Undoing the merged step must reverse the newest edit first, so inverses
    // accumulate in the opposite order from the forward operations.
    expect(entry?.inverse[0]).toEqual(op("B"));
    expect(entry?.inverse.at(-1)).toEqual(op("Base"));
  });

  it("stops merging once the window closes", () => {
    let clock = 1000;
    const h = createStudioHistory({ now: () => clock });

    h.record({
      ops: [op("A")],
      inverse: [op("Base")],
      label: "Fader",
      coalesceKey: "vol",
    });
    clock += 5000;
    h.record({
      ops: [op("B")],
      inverse: [op("A")],
      label: "Fader",
      coalesceKey: "vol",
    });

    // A pause means a new gesture, and a new undo step.
    expect(h.depth.value).toBe(2);
  });

  it("does not merge edits with different keys", () => {
    const h = createStudioHistory();
    h.record({
      ops: [op("A")],
      inverse: [op("Base")],
      label: "Volume",
      coalesceKey: "vol",
    });
    h.record({
      ops: [op("B")],
      inverse: [op("A")],
      label: "Pan",
      coalesceKey: "pan",
    });
    expect(h.depth.value).toBe(2);
  });

  it("does not merge edits with no key at all", () => {
    const h = createStudioHistory();
    h.record({ ops: [op("A")], inverse: [op("Base")], label: "Edit" });
    h.record({ ops: [op("B")], inverse: [op("A")], label: "Edit" });
    expect(h.depth.value).toBe(2);
  });

  it("moves a step to redo when undone, and back again", () => {
    const h = createStudioHistory();
    h.record({ ops: [op("A")], inverse: [op("Base")], label: "Rename" });

    const entry = h.takeUndo();
    expect(entry).toBeDefined();
    h.commitUndo(entry!, [op("A")]);

    expect(h.canUndo.value).toBe(false);
    expect(h.canRedo.value).toBe(true);
    expect(h.redoLabel.value).toBe("Rename");

    const redo = h.takeRedo();
    h.commitRedo(redo!, [op("Base")]);
    expect(h.canUndo.value).toBe(true);
    expect(h.canRedo.value).toBe(false);
  });

  // Once history diverges, the old redo entries describe a document that no
  // longer exists; replaying them would apply operations to state they were
  // never computed from.
  it("clears redo when a new edit arrives", () => {
    const h = createStudioHistory();
    h.record({ ops: [op("A")], inverse: [op("Base")], label: "One" });
    h.commitUndo(h.takeUndo()!, [op("A")]);
    expect(h.canRedo.value).toBe(true);

    h.record({ ops: [op("C")], inverse: [op("Base")], label: "Two" });
    expect(h.canRedo.value).toBe(false);
  });

  it("bounds its depth", () => {
    const h = createStudioHistory();
    for (let i = 0; i < 500; i++) {
      h.record({
        ops: [op(`v${i}`)],
        inverse: [op(`v${i - 1}`)],
        label: `Edit ${i}`,
      });
    }
    expect(h.depth.value).toBeLessThanOrEqual(200);
    // The newest steps are the ones worth keeping.
    expect(h.undoLabel.value).toBe("Edit 499");
  });

  it("clears everything on demand", () => {
    const h = createStudioHistory();
    h.record({ ops: [op("A")], inverse: [op("Base")], label: "Rename" });
    h.clear();
    expect(h.canUndo.value).toBe(false);
    expect(h.canRedo.value).toBe(false);
  });
});
