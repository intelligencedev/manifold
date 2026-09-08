import { describe, expect, it, vi } from "vitest";
import { ref } from "vue";

import { applyOps, cloneProject, type Op } from "@/lib/studio/model";
import { createStudioGraphView } from "@/stores/studio/studioGraphView";
import type { StudioProject } from "@/types/studio";

function doc(over: Partial<StudioProject> = {}): StudioProject {
  return {
    schema: 1,
    id: "s",
    name: "s",
    manifold_project_id: "",
    settings: {
      sample_rate: 48000,
      ppq: 960,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [],
    graph: { nodes: [], edges: [] },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
    ...over,
  };
}

function chain(): StudioProject {
  return doc({
    graph: {
      nodes: [
        { id: "osc", type: "gen.oscillator", realm: "rt" },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      edges: [
        {
          id: "e1",
          from: { node: "osc", port: "out" },
          to: { node: "master", port: "in" },
        },
      ],
    },
    canvas: { nodes: { osc: { x: 0, y: 0 }, master: { x: 300, y: 0 } } },
  });
}

/**
 * A view wired to a document that actually applies its own operations.
 *
 * Applying rather than merely recording matters: a store test that only checks
 * which ops were emitted passes just as happily when those ops would be
 * rejected by the document validator.
 */
function harness(initial: StudioProject = chain()) {
  const current = ref<StudioProject | null>(initial);
  const batches: Array<{ ops: Op[]; label: string }> = [];

  const view = createStudioGraphView({
    doc: current,
    edit: (ops, meta) => {
      batches.push({ ops, label: meta.label });
      current.value = applyOps(current.value!, ...ops).doc;
    },
  });

  return { view, current, batches };
}

describe("the graph view store", () => {
  it("projects the open document", () => {
    const { view } = harness();
    expect(view.flow.value.nodes.map((n) => n.id)).toEqual(["osc", "master"]);
    expect(view.flow.value.edges).toHaveLength(1);
  });

  it("holds no copy of the graph", () => {
    const { view, current } = harness();
    current.value = doc();
    // Derived on demand, so the canvas cannot show something the engine is not
    // playing.
    expect(view.flow.value.nodes).toEqual([]);
  });

  it("survives having no document open", () => {
    const current = ref<StudioProject | null>(null);
    const view = createStudioGraphView({ doc: current, edit: vi.fn() });
    expect(view.flow.value.nodes).toEqual([]);
    expect(view.diagnostics.value).toEqual([]);
    expect(view.addNode("util.gain", { x: 0, y: 0 })).toBeNull();
  });

  it("offers a palette grouped by category", () => {
    const { view } = harness();
    const categories = view.palette.value.map((group) => group.category);
    expect(categories).toContain("gen");
    expect(categories).toContain("mix");
  });
});

describe("adding and connecting", () => {
  it("adds a node at a position, in one undo step", () => {
    const { view, current, batches } = harness();
    const id = view.addNode("util.gain", { x: 120, y: 60 })!;

    expect(current.value!.graph.nodes.some((n) => n.id === id)).toBe(true);
    expect(current.value!.canvas.nodes[id]).toEqual({ x: 120, y: 60 });
    // Add and place are one batch, or undo leaves a node at the origin.
    expect(batches).toHaveLength(1);
    expect(view.selection.value).toEqual([id]);
  });

  it("connects two ports", () => {
    const { view, current } = harness(
      doc({
        graph: {
          nodes: [
            { id: "osc", type: "gen.oscillator", realm: "rt" },
            { id: "master", type: "mix.master", realm: "rt" },
          ],
          edges: [],
        },
      }),
    );

    expect(
      view.connect({
        source: "osc",
        target: "master",
        sourceHandle: "out",
        targetHandle: "in",
      }).ok,
    ).toBe(true);
    expect(current.value!.graph.edges).toHaveLength(1);
  });

  it("refuses a bad connection with a reason, and changes nothing", () => {
    const { view, current, batches } = harness();
    const before = cloneProject(current.value!);

    const result = view.connect({
      source: "osc",
      target: "master",
      sourceHandle: "out",
      targetHandle: "in",
    });

    expect(result.ok).toBe(false);
    expect(result.reason).toContain("already connected");
    // The reason is kept, because a wire that springs back with no explanation
    // is the most frustrating thing a node editor does.
    expect(view.lastRefusal.value).toBe(result.reason);
    expect(batches).toHaveLength(0);
    expect(current.value).toEqual(before);
  });

  it("refuses a connection with no handle", () => {
    const { view } = harness();
    expect(
      view.connect({ source: "osc", target: "master", sourceHandle: null }).ok,
    ).toBe(false);
  });

  it("clears the refusal once a connection succeeds", () => {
    const { view } = harness();
    view.connect({
      source: "osc",
      target: "master",
      sourceHandle: "out",
      targetHandle: "in",
    });
    expect(view.lastRefusal.value).not.toBe("");

    view.removeEdges(["e1"]);
    view.connect({
      source: "osc",
      target: "master",
      sourceHandle: "out",
      targetHandle: "in",
    });
    expect(view.lastRefusal.value).toBe("");
  });

  it("answers Vue Flow's own validity check the same way for a new wire", () => {
    const { view } = harness();
    // Two code paths asking the same question must not disagree, or a wire is
    // shown as legal and then refused on drop.
    expect(
      view.isValidConnection({
        source: "osc",
        target: "osc",
        sourceHandle: "out",
        targetHandle: "in",
      }),
    ).toBe(false);
    expect(
      view.isValidConnection({ source: "osc", target: "master" }),
    ).toBe(false);
  });

  it("holds an edge already in the document to be valid", () => {
    const { view } = harness();
    // Vue Flow re-validates every existing edge each time the edge array is
    // replaced. `connect` rightly refuses a duplicate of this wire, but the
    // wire itself must stay: answering no here is what made every edge vanish
    // the moment a node was dragged.
    expect(
      view.isValidConnection({
        source: "osc",
        target: "master",
        sourceHandle: "out",
        targetHandle: "in",
      }),
    ).toBe(true);
    expect(
      view.connect({
        source: "osc",
        target: "master",
        sourceHandle: "out",
        targetHandle: "in",
      }).ok,
    ).toBe(false);
  });
});

describe("measured sizes", () => {
  function grouped(): StudioProject {
    return doc({
      tracks: [
        {
          id: "t1",
          name: "Lead",
          kind: "instrument",
          nodes: { input: "in1", instrument: "syn", channel: "ch" },
        },
      ],
      graph: {
        nodes: [
          { id: "in1", type: "util.gain", realm: "rt", track_id: "t1" },
          { id: "syn", type: "gen.oscillator", realm: "rt", track_id: "t1" },
          { id: "ch", type: "mix.channel", realm: "rt", track_id: "t1" },
        ],
        edges: [],
      },
      canvas: {
        nodes: { in1: { x: 0, y: 0 }, syn: { x: 200, y: 0 }, ch: { x: 400, y: 0 } },
      },
    });
  }

  it("sizes a track group from what the canvas measured", () => {
    const { view, current } = harness(grouped());
    const group = () =>
      view.flow.value.nodes.find((n) => n.id === "track:t1")!;
    const before = group().style!.height;

    view.setNodeSizes([{ id: "syn", w: 176, h: 240 }]);
    expect(group().style!.height).not.toBe(before);
    // A measurement is view state; the document must not have moved.
    expect(current.value!.canvas.nodes.syn).toEqual({ x: 200, y: 0 });
  });

  it("does not churn when a size is reported unchanged", () => {
    const { view } = harness(grouped());
    view.setNodeSizes([{ id: "syn", w: 176, h: 100 }]);
    const flow = view.flow.value;
    view.setNodeSizes([{ id: "syn", w: 176, h: 100 }]);
    // Same projection object: nothing recomputed, nothing handed back to Vue
    // Flow to re-validate.
    expect(view.flow.value).toBe(flow);
  });

  it("moves a track's members when its group is dragged", () => {
    const { view, current, batches } = harness(grouped());
    const group = view.flow.value.nodes.find((n) => n.id === "track:t1")!;
    view.moveNodes([
      {
        id: "track:t1",
        position: { x: group.position.x + 50, y: group.position.y + 20 },
      },
    ]);
    expect(batches).toHaveLength(1);
    expect(current.value!.canvas.nodes.in1).toEqual({ x: 50, y: 20 });
    expect(current.value!.canvas.nodes.syn).toEqual({ x: 250, y: 20 });
    expect(current.value!.canvas.nodes.ch).toEqual({ x: 450, y: 20 });
  });
});

describe("deleting", () => {
  it("removes a node and the edges touching it", () => {
    const { view, current } = harness();
    view.removeNodes(["osc"]);

    // Leaving the edge would produce a document naming a node that is gone,
    // which the validator rejects — so the delete would appear to do nothing.
    expect(current.value!.graph.nodes.map((n) => n.id)).toEqual(["master"]);
    expect(current.value!.graph.edges).toEqual([]);
  });

  it("removes an edge on its own", () => {
    const { view, current } = harness();
    view.removeEdges(["e1"]);
    expect(current.value!.graph.edges).toEqual([]);
    expect(current.value!.graph.nodes).toHaveLength(2);
  });

  it("ignores an edge id that is not there", () => {
    const { view, batches } = harness();
    view.removeEdges(["ghost"]);
    expect(batches).toHaveLength(0);
  });

  it("deletes the whole selection at once", () => {
    const { view, current, batches } = harness();
    view.selection.value = ["osc", "master"];
    view.deleteSelection();

    expect(current.value!.graph.nodes).toEqual([]);
    expect(batches).toHaveLength(1);
    expect(view.selection.value).toEqual([]);
  });

  it("drops deleted ids from the selection", () => {
    const { view } = harness();
    view.selection.value = ["osc", "master"];
    view.removeNodes(["osc"]);
    expect(view.selection.value).toEqual(["master"]);
  });
});

describe("moving", () => {
  it("records a drag as one coalesced step", () => {
    const { view, current, batches } = harness();
    view.moveNodes([{ id: "osc", position: { x: 50, y: 25 } }]);

    expect(current.value!.canvas.nodes.osc).toEqual({ x: 50, y: 25 });
    expect(batches).toHaveLength(1);
  });

  it("emits nothing when nothing moved", () => {
    const { view, batches } = harness();
    view.moveNodes([{ id: "osc", position: { x: 0, y: 0 } }]);
    // A click that merely selects must not push an undo entry.
    expect(batches).toHaveLength(0);
  });
});

describe("clipboard", () => {
  it("copies and pastes a selection", () => {
    const { view, current } = harness();
    view.selection.value = ["osc"];
    view.copy();
    expect(view.hasClipboard.value).toBe(true);

    view.paste();
    expect(current.value!.graph.nodes).toHaveLength(3);
    // Selection follows the paste, so the next drag moves what was just made.
    expect(view.selection.value).toHaveLength(1);
    expect(view.selection.value[0]).not.toBe("osc");
  });

  it("duplicates in place", () => {
    const { view, current } = harness();
    view.selection.value = ["osc"];
    view.duplicate();
    expect(current.value!.graph.nodes).toHaveLength(3);
  });

  it("does nothing with an empty clipboard", () => {
    const { view, batches } = harness();
    view.paste();
    expect(batches).toHaveLength(0);
  });
});

describe("locking", () => {
  it("blocks every mutation while locked", () => {
    const { view, batches } = harness();
    view.locked.value = true;
    view.selection.value = ["osc"];

    view.addNode("util.gain", { x: 0, y: 0 });
    view.connect({
      source: "osc",
      target: "master",
      sourceHandle: "out",
      targetHandle: "in",
    });
    view.removeNodes(["osc"]);
    view.removeEdges(["e1"]);
    view.moveNodes([{ id: "osc", position: { x: 99, y: 99 } }]);
    view.duplicate();
    view.autoLayout();
    view.setBypass("osc", true);

    // Lock has to mean the whole canvas, not just dragging: a half-locked
    // canvas is worse than none, because it implies the rest is safe.
    expect(batches).toEqual([]);
  });
});

describe("diagnostics", () => {
  it("reports what is wrong with the open document", () => {
    const graph = chain();
    graph.graph.nodes.push({ id: "x", type: "fx.nope", realm: "rt" });
    const { view } = harness(graph);

    expect(view.diagnostics.value).toHaveLength(1);
    expect(view.diagnostics.value[0].severity).toBe("warning");
  });

  it("keeps up as the document changes", () => {
    const { view, current } = harness();
    expect(view.diagnostics.value).toEqual([]);

    current.value = applyOps(current.value!, {
      op: "graph.node.add",
      args: { node: { id: "x", type: "fx.nope", realm: "rt" } },
    }).doc;
    expect(view.diagnostics.value).toHaveLength(1);
  });
});

describe("bypass and layout", () => {
  it("toggles bypass", () => {
    const { view, current } = harness();
    view.setBypass("osc", true);
    expect(current.value!.graph.nodes[0].bypass).toBe(true);
  });

  it("lays the graph out left to right", () => {
    const { view, current } = harness();
    view.autoLayout("LR");
    expect(current.value!.canvas.nodes.osc.x).toBeLessThan(
      current.value!.canvas.nodes.master.x,
    );
  });
});
