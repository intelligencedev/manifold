import { describe, expect, it } from "vitest";

import {
  assignable,
  canConnect,
  createsCycle,
  findCycle,
  paramPort,
  portsOf,
  resolvePort,
  validateGraph,
} from "@/lib/studio/graph";
import { findNode } from "@/lib/studio/graph/portTypes";
import type { StudioProject } from "@/types/studio";

function doc(
  nodes: StudioProject["graph"]["nodes"],
  edges: StudioProject["graph"]["edges"] = [],
): StudioProject {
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
    graph: { nodes, edges },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

function node(id: string, type: string, realm: "rt" | "job" = "rt") {
  return { id, type, realm };
}

function edge(
  id: string,
  from: string,
  to: string,
  fromPort = "out",
  toPort = "in",
) {
  return {
    id,
    from: { node: from, port: fromPort },
    to: { node: to, port: toPort },
  };
}

/** A chain that works: oscillator into a channel into the master. */
function chain(): StudioProject {
  return doc(
    [
      node("osc", "gen.oscillator"),
      node("ch", "mix.channel"),
      node("master", "mix.master"),
    ],
    [edge("e1", "osc", "ch"), edge("e2", "ch", "master")],
  );
}

describe("resolving a port", () => {
  it("finds a declared port and its channel count", () => {
    const resolved = resolvePort(findNode(chain(), "osc"), "out", "output");
    expect(resolved.found).toBe(true);
    if (!resolved.found) return;
    expect(resolved.kind).toBe("audio");
    expect(resolved.channels).toBe(2);
  });

  it("distinguishes the two sides of a node", () => {
    // `util.gain` has an `in` and an `out`. Looking up "out" as an input must
    // fail, or an edge with its ends swapped would resolve to something.
    const graph = doc([node("g", "util.gain")]);
    expect(resolvePort(findNode(graph, "g"), "out", "input").found).toBe(false);
    expect(resolvePort(findNode(graph, "g"), "in", "input").found).toBe(true);
  });

  it("lists the available ports when one is missing", () => {
    const resolved = resolvePort(findNode(chain(), "ch"), "sidechain", "input");
    expect(resolved.found).toBe(false);
    if (resolved.found) return;
    // A reason that names what does exist saves a round trip to the docs.
    expect(resolved.reason).toContain("sidechain");
    expect(resolved.reason).toContain("in");
  });

  it("resolves a parameter target", () => {
    const resolved = resolvePort(
      findNode(chain(), "osc"),
      paramPort("frequency"),
      "input",
    );
    expect(resolved.found).toBe(true);
    if (!resolved.found || !resolved.isParam) throw new Error("not a param");
    expect(resolved.param).toBe("frequency");
    expect(resolved.kind).toBe("control");
    expect(resolved.max).toBeGreaterThan(resolved.min);
  });

  it("refuses a parameter as a source", () => {
    const resolved = resolvePort(
      findNode(chain(), "osc"),
      paramPort("frequency"),
      "output",
    );
    expect(resolved.found).toBe(false);
    if (resolved.found) return;
    expect(resolved.reason).toContain("destination");
  });

  it("names a parameter that does not exist", () => {
    const resolved = resolvePort(
      findNode(chain(), "osc"),
      paramPort("resonance"),
      "input",
    );
    expect(resolved.found).toBe(false);
    if (resolved.found) return;
    expect(resolved.reason).toContain("resonance");
  });

  it("explains a job-realm node rather than calling it unknown", () => {
    const graph = doc([node("ai", "ai.generate", "job")]);
    const resolved = resolvePort(findNode(graph, "ai"), "out", "output");
    expect(resolved.found).toBe(false);
    if (resolved.found) return;
    // "unknown node type" would be wrong and would send someone looking for a
    // bug: it is understood, it just does not run in the audio graph.
    expect(resolved.reason).toContain("workflow engine");
  });

  it("lists a node's ports for the canvas to draw handles", () => {
    const graph = chain();
    expect(portsOf(findNode(graph, "ch")!, "input").map((p) => p.name)).toEqual(
      ["in"],
    );
    expect(portsOf(findNode(graph, "osc")!, "input")).toEqual([]);
  });
});

describe("assignability", () => {
  const graph = doc([
    node("osc", "gen.oscillator"),
    node("ch", "mix.channel"),
    node("click", "gen.click"),
  ]);
  const out = (id: string, port = "out") =>
    resolvePort(findNode(graph, id), port, "output");
  const into = (id: string, port = "in") =>
    resolvePort(findNode(graph, id), port, "input");

  it("allows audio into audio", () => {
    expect(assignable(out("osc"), into("ch")).ok).toBe(true);
  });

  it("allows audio to modulate a parameter", () => {
    // Audio-rate modulation is a technique, not an accident; refusing it would
    // rule out a whole family of patches.
    const verdict = assignable(out("osc"), into("ch", paramPort("gain_db")));
    expect(verdict.ok).toBe(true);
    expect(verdict.warning).toContain("left channel");
  });

  it("refuses events into a parameter, and says what to use instead", () => {
    const verdict = assignable(
      resolvePort(findNode(graph, "click"), "notes", "input"),
      into("ch", paramPort("gain_db")),
    );
    expect(verdict.ok).toBe(false);
    expect(verdict.reason).toContain("note-to-control");
  });

  it("gives every refusal a reason a person can act on", () => {
    const refusals = [
      assignable(out("nope"), into("ch")),
      assignable(out("osc"), into("ch", "missing")),
      assignable(out("osc"), into("osc", paramPort("nope"))),
    ];
    for (const verdict of refusals) {
      expect(verdict.ok).toBe(false);
      // Not a code, not "invalid connection": a sentence with a noun in it.
      expect(verdict.reason!.length).toBeGreaterThan(15);
      expect(verdict.reason).not.toMatch(/^invalid/i);
    }
  });
});

describe("cycles", () => {
  it("detects a direct loop", () => {
    const graph = doc(
      [node("a", "util.gain"), node("b", "util.gain")],
      [edge("e1", "a", "b"), edge("e2", "b", "a")],
    );
    expect(findCycle(graph)).not.toBeNull();
  });

  it("names the nodes in the loop", () => {
    const graph = doc(
      [node("a", "util.gain"), node("b", "util.gain"), node("c", "util.gain")],
      [edge("e1", "a", "b"), edge("e2", "b", "c"), edge("e3", "c", "b")],
    );
    const loop = findCycle(graph);
    // "your graph has a cycle" in a patch of forty nodes is not actionable.
    expect(loop).toContain("b");
    expect(loop).toContain("c");
    expect(loop).not.toContain("a");
  });

  it("does not call a feedback node's loop a cycle", () => {
    // util.feedback exists precisely so a loop can be closed deliberately: it
    // reads the previous block, so the compiler can still order the graph.
    const graph = doc(
      [node("a", "util.gain"), node("fb", "util.feedback")],
      [edge("e1", "a", "fb"), edge("e2", "fb", "a")],
    );
    expect(findCycle(graph)).toBeNull();
  });

  it("finds nothing in an acyclic graph", () => {
    expect(findCycle(chain())).toBeNull();
  });

  it("predicts a loop before the edge exists", () => {
    const graph = doc(
      [node("a", "util.gain"), node("b", "util.gain")],
      [edge("e1", "a", "b")],
    );
    expect(createsCycle(graph, "b", "a")).toBe(true);
    expect(createsCycle(graph, "a", "b")).toBe(false);
  });
});

describe("canConnect", () => {
  it("accepts a sensible wire", () => {
    const graph = doc([
      node("osc", "gen.oscillator"),
      node("ch", "mix.channel"),
    ]);
    expect(
      canConnect(
        graph,
        { node: "osc", port: "out" },
        { node: "ch", port: "in" },
      ).ok,
    ).toBe(true);
  });

  it("refuses a node connecting to itself", () => {
    const graph = doc([node("g", "util.gain")]);
    const check = canConnect(
      graph,
      { node: "g", port: "out" },
      { node: "g", port: "in" },
    );
    expect(check.ok).toBe(false);
    expect(check.reason).toContain("itself");
  });

  it("refuses a duplicate connection", () => {
    const check = canConnect(
      chain(),
      { node: "osc", port: "out" },
      { node: "ch", port: "in" },
    );
    expect(check.ok).toBe(false);
    expect(check.reason).toContain("already connected");
  });

  it("refuses a loop and suggests the feedback node", () => {
    const graph = doc(
      [node("a", "util.gain"), node("b", "util.gain")],
      [edge("e1", "a", "b")],
    );
    const check = canConnect(
      graph,
      { node: "b", port: "out" },
      { node: "a", port: "in" },
    );
    expect(check.ok).toBe(false);
    expect(check.reason).toContain("Feedback");
  });

  it("never throws, whatever it is handed", () => {
    // Called on every pointer move while a wire is being dragged. A validator
    // that throws mid-drag leaves the canvas stuck until a reload.
    const graph = chain();
    const nonsense = [
      { node: "", port: "" },
      { node: "ghost", port: "out" },
      { node: "osc", port: "param:" },
      { node: "osc", port: "param:nope" },
    ];
    for (const from of nonsense) {
      for (const to of nonsense) {
        expect(() => canConnect(graph, from, to)).not.toThrow();
      }
    }
  });
});

describe("validating a whole graph", () => {
  it("finds nothing wrong with a working chain", () => {
    expect(validateGraph(chain())).toEqual([]);
  });

  it("reports duplicate node ids", () => {
    const graph = doc([node("a", "util.gain"), node("a", "util.gain")]);
    const found = validateGraph(graph);
    expect(found[0].severity).toBe("error");
    expect(found[0].message).toContain("share the id");
  });

  it("warns about an unknown type rather than failing the document", () => {
    const graph = chain();
    graph.graph.nodes.push(node("future", "fx.timemachine"));
    const found = validateGraph(graph);

    // A song from a newer build must still open: refusing it would turn a
    // missing effect into lost work.
    expect(found).toHaveLength(1);
    expect(found[0].severity).toBe("warning");
    expect(found[0].nodeId).toBe("future");
  });

  it("does not double-report edges on an unknown node", () => {
    const graph = chain();
    graph.graph.nodes.push(node("future", "fx.timemachine"));
    graph.graph.edges.push(edge("e3", "future", "master"));
    // One warning about the node, not one per edge touching it.
    expect(validateGraph(graph)).toHaveLength(1);
  });

  it("warns about a parameter the node type does not declare", () => {
    const graph = doc([node("g", "util.gain")]);
    graph.graph.nodes[0].params = { gain: 0.5 };

    // util.gain declares `gain_db`. Writing `gain` is dead data the node never
    // reads, so a control bound to it appears to work and changes nothing —
    // silent enough to cost an afternoon.
    const found = validateGraph(graph);
    expect(found).toHaveLength(1);
    expect(found[0].severity).toBe("warning");
    expect(found[0].message).toContain("gain");
    expect(found[0].nodeId).toBe("g");
  });

  it("accepts declared parameters and options", () => {
    const graph = doc([node("osc", "gen.oscillator")]);
    graph.graph.nodes[0].params = { frequency: 440, waveform: "saw" };
    // Options count as declared: they live beside params rather than in them.
    expect(validateGraph(graph)).toEqual([]);
  });

  it("does not second-guess a node type it cannot load", () => {
    const graph = doc([node("x", "fx.timemachine")]);
    graph.graph.nodes[0].params = { anything: 1 };
    // One warning about the missing type, not one per parameter it might have
    // had. This build has no idea what that type declares.
    expect(validateGraph(graph)).toHaveLength(1);
  });

  it("stays quiet about job-realm nodes", () => {
    const graph = chain();
    graph.graph.nodes.push(node("ai", "ai.generate", "job"));
    expect(validateGraph(graph)).toEqual([]);
  });

  it("reports a bad edge against the edge, so it can be selected", () => {
    const graph = chain();
    graph.graph.edges.push(edge("bad", "osc", "ch", "out", "sidechain"));
    const found = validateGraph(graph);
    expect(found[0].severity).toBe("error");
    expect(found[0].edgeId).toBe("bad");
  });

  it("puts errors before warnings", () => {
    const graph = chain();
    graph.graph.nodes.push(node("future", "fx.timemachine"));
    graph.graph.edges.push(edge("bad", "osc", "ch", "out", "sidechain"));

    const severities = validateGraph(graph).map((d) => d.severity);
    // A list that buries the thing preventing playback under cosmetic notes is
    // one people stop reading.
    expect(severities).toEqual(["error", "warning"]);
  });

  it("reports the same document the same way twice", () => {
    const graph = chain();
    graph.graph.nodes.push(node("future", "fx.timemachine"));
    expect(validateGraph(graph)).toEqual(validateGraph(graph));
  });
});
