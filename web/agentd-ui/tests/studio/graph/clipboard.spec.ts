import { describe, expect, it } from "vitest";

import { copySelection, duplicateOps, pasteOps } from "@/lib/studio/graph";
import { newNodeId, stemOf } from "@/lib/studio/graph/ids";
import { applyOps } from "@/lib/studio/model";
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

/** osc → gain → master, with positions. */
function chain(): StudioProject {
  return doc({
    graph: {
      nodes: [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440 },
        },
        { id: "gain", type: "util.gain", realm: "rt" },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      edges: [
        {
          id: "e1",
          from: { node: "osc", port: "out" },
          to: { node: "gain", port: "in" },
        },
        {
          id: "e2",
          from: { node: "gain", port: "out" },
          to: { node: "master", port: "in" },
        },
      ],
    },
    canvas: {
      nodes: {
        osc: { x: 0, y: 0 },
        gain: { x: 200, y: 0 },
        master: { x: 400, y: 0 },
      },
    },
  });
}

describe("identifiers", () => {
  it("makes a readable stem from a node type", () => {
    // An id appears in every diff, op log and error message, so `oscillator-k3f`
    // beats a bare uuid by a wide margin.
    expect(stemOf("gen.oscillator")).toBe("oscillator");
    expect(stemOf("mix.channel")).toBe("channel");
    expect(stemOf("weird")).toBe("weird");
  });

  it("does not collide with an existing id", () => {
    const graph = chain();
    const ids = new Set<string>();
    for (let i = 0; i < 200; i++) {
      const id = newNodeId(graph, "util.gain", ids);
      expect(ids.has(id)).toBe(false);
      expect(graph.graph.nodes.some((n) => n.id === id)).toBe(false);
      ids.add(id);
    }
  });
});

describe("copying", () => {
  it("takes only edges whose ends are both selected", () => {
    const board = copySelection(chain(), ["osc", "gain"]);
    expect(board.nodes.map((n) => n.id)).toEqual(["osc", "gain"]);
    // e2 leaves the selection. Copying it would either dangle or silently
    // reattach the copy to the original's master, which is worse.
    expect(board.edges.map((e) => e.id)).toEqual(["e1"]);
  });

  it("captures positions", () => {
    const board = copySelection(chain(), ["gain"]);
    expect(board.positions.gain).toEqual({ x: 200, y: 0 });
  });

  it("is not a live view of the document", () => {
    const graph = chain();
    const board = copySelection(graph, ["osc"]);
    graph.graph.nodes[0].params = { frequency: 999 };
    // A later edit must not reach back and change what is on the clipboard.
    expect(board.nodes[0].params).toEqual({ frequency: 440 });
  });
});

describe("pasting", () => {
  it("produces a document that is still valid", () => {
    const graph = chain();
    const { ops } = pasteOps(graph, copySelection(graph, ["osc", "gain"]));
    // applyOps validates; a paste that produced a dangling edge would throw.
    const after = applyOps(graph, ...ops).doc;
    expect(after.graph.nodes).toHaveLength(5);
    expect(after.graph.edges).toHaveLength(3);
  });

  it("remaps ids so the copy is independent", () => {
    const graph = chain();
    const board = copySelection(graph, ["osc", "gain"]);
    const { ops, idMap } = pasteOps(graph, board);
    const after = applyOps(graph, ...ops).doc;

    const newOsc = idMap.get("osc")!;
    const newGain = idMap.get("gain")!;
    expect(newOsc).not.toBe("osc");

    // The pasted edge must join the pasted nodes, not the originals.
    const pasted = after.graph.edges.find((e) => e.from.node === newOsc)!;
    expect(pasted.to.node).toBe(newGain);
  });

  it("does not rewire the originals", () => {
    const graph = chain();
    const { ops } = pasteOps(graph, copySelection(graph, ["osc", "gain"]));
    const after = applyOps(graph, ...ops).doc;

    const original = after.graph.edges.find((e) => e.id === "e1")!;
    expect(original.from.node).toBe("osc");
    expect(original.to.node).toBe("gain");
  });

  it("keeps parameters", () => {
    const graph = chain();
    const board = copySelection(graph, ["osc"]);
    const { ops, idMap } = pasteOps(graph, board);
    const after = applyOps(graph, ...ops).doc;

    const copy = after.graph.nodes.find((n) => n.id === idMap.get("osc"))!;
    expect(copy.params).toEqual({ frequency: 440 });
  });

  it("offsets the copy so it does not land under the original", () => {
    const graph = chain();
    const board = copySelection(graph, ["osc"]);
    const { ops, idMap } = pasteOps(graph, board, { offset: { x: 40, y: 20 } });
    const after = applyOps(graph, ...ops).doc;

    expect(after.canvas.nodes[idMap.get("osc")!]).toEqual({ x: 40, y: 20 });
  });

  it("keeps the shape of a multi-node selection", () => {
    const graph = chain();
    const board = copySelection(graph, ["osc", "gain"]);
    const { ops, idMap } = pasteOps(graph, board, { offset: { x: 0, y: 100 } });
    const after = applyOps(graph, ...ops).doc;

    const a = after.canvas.nodes[idMap.get("osc")!];
    const b = after.canvas.nodes[idMap.get("gain")!];
    // The 200px gap between them has to survive, or a paste rearranges the
    // patch it copied.
    expect(b.x - a.x).toBe(200);
  });

  it("detaches a pasted node from its original's track", () => {
    const graph = doc({
      tracks: [
        {
          id: "t1",
          name: "Lead",
          kind: "instrument",
          nodes: { input: "g", channel: "g" },
        },
      ],
      graph: {
        nodes: [{ id: "g", type: "util.gain", realm: "rt", track_id: "t1" }],
        edges: [],
      },
      canvas: { nodes: { g: { x: 0, y: 0 } } },
    });

    const { ops, idMap } = pasteOps(graph, copySelection(graph, ["g"]));
    const after = applyOps(graph, ...ops).doc;
    const copy = after.graph.nodes.find((n) => n.id === idMap.get("g"))!;

    // Keeping the track would make the copy part of a track it is nowhere near,
    // and the track's spine would claim a node the user never put there.
    expect(copy.track_id).toBeUndefined();
  });

  it("gives every node in one paste a distinct id", () => {
    const graph = chain();
    const board = copySelection(graph, ["osc", "gain", "master"]);
    const { idMap } = pasteOps(graph, board);
    // The document does not change until the batch applies, so ids have to be
    // reserved as they are generated.
    expect(new Set(idMap.values()).size).toBe(3);
  });

  it("survives being pasted repeatedly", () => {
    let graph = chain();
    const board = copySelection(graph, ["osc", "gain"]);
    for (let i = 0; i < 5; i++) {
      graph = applyOps(graph, ...pasteOps(graph, board).ops).doc;
    }
    expect(graph.graph.nodes).toHaveLength(3 + 10);
  });

  it("drops an edge whose endpoints are not in the clipboard", () => {
    // A clipboard can arrive from another document or an older build.
    const graph = chain();
    const board = copySelection(graph, ["osc"]);
    board.edges.push({
      id: "orphan",
      from: { node: "ghost", port: "out" },
      to: { node: "osc", port: "in" },
    });
    expect(() => applyOps(graph, ...pasteOps(graph, board).ops)).not.toThrow();
  });

  it("does nothing with an empty clipboard", () => {
    const graph = chain();
    expect(pasteOps(graph, copySelection(graph, [])).ops).toEqual([]);
  });
});

describe("duplicating", () => {
  it("keeps the track, unlike a paste", () => {
    const graph = doc({
      tracks: [
        {
          id: "t1",
          name: "Lead",
          kind: "instrument",
          nodes: { input: "g", channel: "g" },
        },
      ],
      graph: {
        nodes: [{ id: "g", type: "util.gain", realm: "rt", track_id: "t1" }],
        edges: [],
      },
      canvas: { nodes: { g: { x: 0, y: 0 } } },
    });

    const { ops, idMap } = duplicateOps(graph, ["g"]);
    const after = applyOps(graph, ...ops).doc;
    const copy = after.graph.nodes.find((n) => n.id === idMap.get("g"))!;

    // Duplicating extends a chain in place; the copy belongs where the original
    // was.
    expect(copy.track_id).toBe("t1");
  });
});
