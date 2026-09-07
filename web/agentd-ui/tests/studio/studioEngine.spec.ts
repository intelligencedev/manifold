import { describe, expect, it } from "vitest";

import {
  changedParams,
  structuralSignature,
} from "@/stores/studio/studioEngine";
import type { StudioDocument } from "@/types/studio";

function song(): StudioDocument {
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
    graph: {
      nodes: [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.5 },
        },
        { id: "ch", type: "mix.channel", realm: "rt", params: { gain_db: 0 } },
      ],
      edges: [
        {
          id: "e1",
          from: { node: "osc", port: "out" },
          to: { node: "ch", port: "in" },
        },
      ],
    },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

describe("structural signature", () => {
  // Dragging a fader produces edits at pointer rate. Rebuilding the graph sixty
  // times a second would drop audio and reset every filter's state while the
  // user listens, so a parameter change must not look structural.
  it("ignores parameter values", () => {
    const before = song();
    const after = song();
    after.graph.nodes[0].params = { frequency: 880, gain: 0.9 };

    expect(structuralSignature(after)).toBe(structuralSignature(before));
  });

  it("changes when a node is added or removed", () => {
    const before = song();
    const after = song();
    after.graph.nodes.push({ id: "master", type: "mix.master", realm: "rt" });

    expect(structuralSignature(after)).not.toBe(structuralSignature(before));
  });

  it("changes when a connection changes", () => {
    const before = song();
    const after = song();
    after.graph.edges = [];

    expect(structuralSignature(after)).not.toBe(structuralSignature(before));
  });

  it("changes when a node's type changes", () => {
    const before = song();
    const after = song();
    after.graph.nodes[0].type = "gen.noise";

    expect(structuralSignature(after)).not.toBe(structuralSignature(before));
  });

  // Bypass changes which nodes are in the signal path, so it needs a rebuild
  // rather than a parameter message.
  it("changes when a node is bypassed", () => {
    const before = song();
    const after = song();
    after.graph.nodes[0].bypass = true;

    expect(structuralSignature(after)).not.toBe(structuralSignature(before));
  });

  // The document's array order is not meaningful, and reordering would
  // otherwise force a needless rebuild.
  it("is stable against reordering", () => {
    const before = song();
    const after = song();
    after.graph.nodes.reverse();

    expect(structuralSignature(after)).toBe(structuralSignature(before));
  });
});

describe("parameter diff", () => {
  it("reports only the parameters that changed", () => {
    const before = song();
    const after = song();
    after.graph.nodes[0].params = { frequency: 880, gain: 0.5 };

    expect(changedParams(before, after)).toEqual([
      { nodeId: "osc", param: "frequency", value: 880 },
    ]);
  });

  it("reports nothing when nothing changed", () => {
    expect(changedParams(song(), song())).toEqual([]);
  });

  it("reports changes across several nodes", () => {
    const before = song();
    const after = song();
    after.graph.nodes[0].params = { frequency: 100, gain: 0.5 };
    after.graph.nodes[1].params = { gain_db: -6 };

    const changes = changedParams(before, after);
    expect(changes).toHaveLength(2);
    expect(changes.map((c) => c.nodeId).sort()).toEqual(["ch", "osc"]);
  });

  // A string parameter changes how a node is built, not a value it reads per
  // block. Sending it as a live parameter would be silently ignored, and the
  // sound would not change until something else forced a rebuild.
  it("skips non-numeric parameters", () => {
    const before = song();
    const after = song();
    after.graph.nodes[0].params = {
      frequency: 440,
      gain: 0.5,
      waveform: "saw",
    };

    expect(changedParams(before, after)).toEqual([]);
  });

  it("ignores a node that did not exist before", () => {
    const before = song();
    const after = song();
    after.graph.nodes.push({
      id: "new",
      type: "util.gain",
      realm: "rt",
      params: { gain_db: -3 },
    });

    // A new node arrives through the structural path, which rebuilds and
    // applies its parameters at construction.
    expect(changedParams(before, after)).toEqual([]);
  });

  it("handles nodes with no parameters at all", () => {
    const before = song();
    const after = song();
    delete after.graph.nodes[0].params;
    expect(() => changedParams(before, after)).not.toThrow();
  });
});
