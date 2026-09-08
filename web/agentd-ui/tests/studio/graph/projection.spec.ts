import { describe, expect, it } from "vitest";

import {
  autoLayoutOps,
  connectionToEdge,
  groupBox,
  groupId,
  moveOp,
  moveOps,
  project,
  trackIdOf,
  GROUP_HEADER,
  GROUP_PADDING,
  GROUP_TYPE,
  NODE_TYPE,
  type FlowGroupData,
  type FlowNodeData,
} from "@/lib/studio/graph/projection";
import { applyOps, CANVAS_NODE_MOVE } from "@/lib/studio/model";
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

/** Two loose nodes, no tracks. */
function loose(): StudioProject {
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
    canvas: {
      nodes: { osc: { x: 100, y: 50 }, master: { x: 400, y: 50 } },
    },
  });
}

/** One track owning a two-node spine, plus a loose master. */
function withTrack(): StudioProject {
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
        // The spine's input node. `io.track_in` does not exist yet (Phase 3
        // gap 3), and the document validator requires the reference to resolve,
        // so a known type stands in.
        { id: "in1", type: "util.gain", realm: "rt", track_id: "t1" },
        { id: "syn", type: "gen.oscillator", realm: "rt", track_id: "t1" },
        { id: "ch", type: "mix.channel", realm: "rt", track_id: "t1" },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      edges: [],
    },
    canvas: {
      nodes: {
        in1: { x: 200, y: 300 },
        syn: { x: 450, y: 300 },
        ch: { x: 700, y: 300 },
        master: { x: 1100, y: 300 },
      },
    },
  });
}

/** The nodes a track owns, which is what a group is sized from. */
function trackMembers(graph: StudioProject, trackId = "t1") {
  return graph.graph.nodes.filter((node) => node.track_id === trackId);
}

describe("projecting the document", () => {
  it("emits one flow node per graph node", () => {
    const { nodes, edges } = project(loose());
    expect(nodes.map((n) => n.id)).toEqual(["osc", "master"]);
    expect(nodes.every((n) => n.type === NODE_TYPE)).toBe(true);
    expect(edges).toHaveLength(1);
  });

  it("carries the port specs the canvas draws handles from", () => {
    const { nodes } = project(loose());
    const data = nodes[0].data as FlowNodeData;
    expect(data.outputs.map((p) => p.name)).toEqual(["out"]);
    expect(data.inputs).toEqual([]);
    expect(data.unknown).toBe(false);
  });

  it("maps edge ports onto handles, both ways", () => {
    const { edges } = project(loose());
    // The handle ids are how a user-drawn connection maps back to a document
    // edge, so they have to be the port names and nothing else.
    expect(edges[0].sourceHandle).toBe("out");
    expect(edges[0].targetHandle).toBe("in");
  });

  it("offers every parameter as a modulation input", () => {
    const { nodes } = project(loose());
    const data = nodes.find((n) => n.id === "osc")!.data as FlowNodeData;
    // The handle id is the port name a document edge uses, so a wire dropped
    // on the socket and a `param:` edge loaded from disk land in one place.
    expect(data.params.length).toBeGreaterThan(0);
    for (const param of data.params) {
      expect(param.handle).toBe(`param:${param.name}`);
    }
  });

  it("marks a modulation edge so it can be drawn differently", () => {
    const graph = loose();
    graph.graph.edges.push({
      id: "m1",
      from: { node: "osc", port: "out" },
      to: { node: "master", port: "param:gain_db" },
    });
    const { edges } = project(graph);
    expect(edges[0].data.modulation).toBe(false);
    expect(edges[1].data.modulation).toBe(true);
  });

  it("keeps a node this build cannot construct, marked as a stub", () => {
    const graph = loose();
    graph.graph.nodes.push({ id: "x", type: "fx.timemachine", realm: "rt" });
    const data = project(graph).nodes.find((n) => n.id === "x")!
      .data as FlowNodeData;
    // Hiding it would make the node vanish from the canvas while staying in the
    // file, so the user would delete something they cannot see.
    expect(data.unknown).toBe(true);
    expect(data.manifest).toBeNull();
  });

  it("keeps job-realm nodes on the canvas", () => {
    const graph = loose();
    graph.graph.nodes.push({ id: "ai", type: "ai.generate", realm: "job" });
    // They make no sound, but they are part of the patch the user drew.
    expect(project(graph).nodes.map((n) => n.id)).toContain("ai");
  });
});

describe("tracks as groups", () => {
  it("emits a group node per track, behind its members", () => {
    const { nodes } = project(withTrack());
    const group = nodes.find((n) => n.type === GROUP_TYPE)!;

    expect(group.id).toBe(groupId("t1"));
    expect((group.data as FlowGroupData).memberCount).toBe(3);
    // Behind, or the group's surface swallows every click meant for a node.
    const member = nodes.find((n) => n.id === "syn")!;
    expect(group.zIndex!).toBeLessThan(member.zIndex!);
  });

  it("parents a track's nodes to its group", () => {
    const { nodes } = project(withTrack());
    expect(nodes.find((n) => n.id === "syn")!.parentNode).toBe(groupId("t1"));
    expect(nodes.find((n) => n.id === "in1")!.parentNode).toBe(groupId("t1"));
    // The master belongs to no track and must stay at the root.
    expect(nodes.find((n) => n.id === "master")!.parentNode).toBeUndefined();
  });

  it("positions grouped nodes relative to the group", () => {
    const graph = withTrack();
    const { nodes } = project(graph);
    const box = groupBox(graph, trackMembers(graph));
    const first = nodes.find((n) => n.id === "in1")!;

    // Vue Flow positions a child relative to its parent; the document stores
    // absolute. Getting this wrong stacks every track's nodes at the origin,
    // which reads as a layout bug rather than a coordinate-space one.
    expect(first.position.x).toBeCloseTo(200 - box.x, 6);
    expect(first.position.y).toBeCloseTo(300 - box.y, 6);
    expect(first.position.x).toBe(GROUP_PADDING);
    expect(first.position.y).toBe(GROUP_PADDING + GROUP_HEADER);
  });

  it("leaves ungrouped nodes in absolute coordinates", () => {
    const { nodes } = project(withTrack());
    expect(nodes.find((n) => n.id === "master")!.position).toEqual({
      x: 1100,
      y: 300,
    });
  });

  it("sizes a group to hold its members", () => {
    const graph = withTrack();
    const box = groupBox(graph, trackMembers(graph));
    // Members span x 200..700+width; the box must contain them plus padding.
    expect(box.x).toBeLessThan(200);
    expect(box.width).toBeGreaterThan(700 - 200);
  });

  it("sizes a group from measured cards when it has them", () => {
    const graph = withTrack();
    const guessed = groupBox(graph, trackMembers(graph));
    const measured = groupBox(graph, trackMembers(graph), {
      syn: { w: 176, h: 300 },
    });
    // A taller card makes a taller box; a fallback guess cannot know that.
    expect(measured.height).toBeGreaterThan(guessed.height);
    expect(measured.height).toBe(300 + GROUP_PADDING * 2 + GROUP_HEADER);
  });

  it("ignores a measurement of nothing", () => {
    const graph = withTrack();
    const zero = groupBox(graph, trackMembers(graph), { syn: { w: 0, h: 0 } });
    // Vue Flow reports 0×0 before a card has laid out; treating that as a
    // size would collapse the group around an invisible node.
    expect(zero).toEqual(groupBox(graph, trackMembers(graph)));
  });

  it("still gives an empty track a box", () => {
    const graph = withTrack();
    for (const node of graph.graph.nodes) delete node.track_id;
    const group = project(graph).nodes.find((n) => n.type === GROUP_TYPE)!;
    // A group that vanishes with its last node takes the drop target with it.
    expect(group.style!.width).not.toBe("0px");
  });

  it("ignores a track_id naming a track that does not exist", () => {
    const graph = loose();
    graph.graph.nodes[0].track_id = "ghost";
    const node = project(graph).nodes.find((n) => n.id === "osc")!;
    expect(node.parentNode).toBeUndefined();
    expect(node.position).toEqual({ x: 100, y: 50 });
  });

  it("round-trips a group id", () => {
    expect(trackIdOf(groupId("t1"))).toBe("t1");
    expect(trackIdOf("syn")).toBeNull();
  });
});

describe("dragging a group", () => {
  it("moves every member by the distance the group travelled", () => {
    const graph = withTrack();
    const box = groupBox(graph, trackMembers(graph));
    const ops = moveOps(graph, [
      { id: groupId("t1"), position: { x: box.x + 10, y: box.y - 5 } },
    ]);
    const moved = applyOps(graph, ...ops).doc;

    expect(moved.canvas.nodes.in1).toEqual({ x: 210, y: 295 });
    expect(moved.canvas.nodes.syn).toEqual({ x: 460, y: 295 });
    expect(moved.canvas.nodes.ch).toEqual({ x: 710, y: 295 });
    // Not a member; not moved.
    expect(moved.canvas.nodes.master).toEqual({ x: 1100, y: 300 });
  });

  it("emits nothing for a group that did not move", () => {
    const graph = withTrack();
    const box = groupBox(graph, trackMembers(graph));
    expect(
      moveOps(graph, [{ id: groupId("t1"), position: { x: box.x, y: box.y } }]),
    ).toEqual([]);
  });

  it("lets an explicit member move win over its group's", () => {
    const graph = withTrack();
    const box = groupBox(graph, trackMembers(graph));
    const ops = moveOps(graph, [
      { id: "syn", position: { x: 0, y: 0 } },
      { id: groupId("t1"), position: { x: box.x + 100, y: box.y } },
    ]);
    const moved = applyOps(graph, ...ops).doc;
    // syn went where it was put — the group's origin — not there plus 100.
    expect(moved.canvas.nodes.syn).toEqual({ x: box.x, y: box.y });
    expect(moved.canvas.nodes.in1).toEqual({ x: 300, y: 300 });
    // One op per node, never two for the same node.
    expect(ops.map((op) => op.args.id).sort()).toEqual(["ch", "in1", "syn"]);
  });
});

describe("reading a drag back into operations", () => {
  it("produces the move a direct op batch would have produced", () => {
    const graph = loose();
    const op = moveOp(graph, "osc", { x: 250, y: 175 })!;

    const viaCanvas = applyOps(graph, op);
    const viaOps = applyOps(graph, {
      op: CANVAS_NODE_MOVE,
      args: { id: "osc", x: 250, y: 175 },
    });

    // The canvas is a view; a drag must be indistinguishable from the operation
    // an agent or another client would send.
    expect(viaCanvas.doc).toEqual(viaOps.doc);
    expect(viaCanvas.doc.canvas.nodes.osc).toEqual({ x: 250, y: 175 });
  });

  it("converts a grouped node's position back to absolute", () => {
    const graph = withTrack();
    const box = groupBox(graph, trackMembers(graph));

    // Vue Flow reports the child's position relative to the group.
    const op = moveOp(graph, "syn", { x: 40, y: 60 })!;
    const moved = applyOps(graph, op).doc;

    expect(moved.canvas.nodes.syn).toEqual({
      x: Math.round(40 + box.x),
      y: Math.round(60 + box.y),
    });
  });

  it("survives a projection round trip unchanged", () => {
    const graph = withTrack();
    const projected = project(graph);

    // Feed every projected position straight back. Nothing moved, so nothing
    // should be written — this is the test that catches a coordinate-space
    // conversion that is wrong in one direction only.
    const ops = moveOps(
      graph,
      projected.nodes
        .filter((n) => n.type === NODE_TYPE)
        .map((n) => ({ id: n.id, position: n.position })),
    );
    expect(ops).toEqual([]);
  });

  it("emits nothing when a node has not moved", () => {
    const graph = loose();
    expect(moveOp(graph, "osc", { x: 100, y: 50 })).toBeNull();
    // A click that merely selects must not push an undo entry.
    expect(moveOp(graph, "osc", { x: 100.4, y: 49.8 })).toBeNull();
  });

  it("rounds fractional drag positions", () => {
    const graph = loose();
    const op = moveOp(graph, "osc", { x: 250.7, y: 175.2 })!;
    // Storing sub-pixel positions would make a document differ from itself
    // after a round trip through the canvas.
    expect(op.args).toMatchObject({ x: 251, y: 175 });
  });

  it("ignores a node that is not in the graph", () => {
    expect(moveOp(loose(), "ghost", { x: 1, y: 2 })).toBeNull();
  });

  it("skips unmoved nodes in a multi-select drag", () => {
    const graph = loose();
    const ops = moveOps(graph, [
      { id: "osc", position: { x: 100, y: 50 } },
      { id: "master", position: { x: 500, y: 90 } },
    ]);
    expect(ops).toHaveLength(1);
    expect(ops[0].args).toMatchObject({ id: "master" });
  });
});

describe("auto layout", () => {
  it("moves nodes and stays applicable", () => {
    const graph = doc({
      graph: {
        nodes: [
          { id: "osc", type: "gen.oscillator", realm: "rt" },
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
    });

    const ops = autoLayoutOps(graph, "LR");
    expect(ops.length).toBeGreaterThan(0);

    const laid = applyOps(graph, ...ops).doc;
    // Left to right: a chain should come out ordered along x.
    const at = (id: string) => laid.canvas.nodes[id].x;
    expect(at("osc")).toBeLessThan(at("gain"));
    expect(at("gain")).toBeLessThan(at("master"));
  });

  it("is idempotent", () => {
    const graph = loose();
    const once = applyOps(graph, ...autoLayoutOps(graph)).doc;
    // Running layout twice must settle, or the button appears to do something
    // different every press.
    expect(autoLayoutOps(once)).toEqual([]);
  });

  it("does nothing to an empty graph", () => {
    expect(autoLayoutOps(doc())).toEqual([]);
  });
});

describe("turning a connection into an edge", () => {
  it("uses the handles as port names", () => {
    const edge = connectionToEdge(
      {
        source: "osc",
        target: "ch",
        sourceHandle: "out",
        targetHandle: "in",
      },
      "e9",
    );
    expect(edge).toEqual({
      id: "e9",
      from: { node: "osc", port: "out" },
      to: { node: "ch", port: "in" },
    });
  });

  it("refuses a connection with no handle", () => {
    // Vue Flow allows a node-level connection when a node has one handle.
    // Inventing a port name here would resolve to nothing and fail later,
    // further from the cause.
    for (const partial of [
      { source: "a", target: "b", sourceHandle: null, targetHandle: "in" },
      { source: "a", target: "b", sourceHandle: "out", targetHandle: null },
      { source: null, target: "b", sourceHandle: "out", targetHandle: "in" },
    ]) {
      expect(connectionToEdge(partial, "e")).toBeNull();
    }
  });

  it("keeps a param: handle intact", () => {
    const edge = connectionToEdge(
      {
        source: "lfo",
        target: "ch",
        sourceHandle: "out",
        targetHandle: "param:gain_db",
      },
      "m1",
    );
    expect(edge!.to.port).toBe("param:gain_db");
  });
});
