import { describe, expect, it } from "vitest";

import {
  denormalize,
  dragTo,
  formatValue,
  incomingModulation,
  inspect,
  normalize,
} from "@/lib/studio/graph/inspector";
import type { ParamSpec } from "@/lib/studio/engine/core/node";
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

function withOsc(params: Record<string, unknown> = {}): StudioProject {
  return doc({
    graph: {
      nodes: [{ id: "osc", type: "gen.oscillator", realm: "rt", params }],
      edges: [],
    },
  });
}

describe("inspecting a node", () => {
  it("lists the manifest's parameters with their current values", () => {
    const found = inspect(withOsc({ frequency: 220 }), "osc")!;
    const frequency = found.params.find((p) => p.spec.name === "frequency")!;

    expect(frequency.value).toBe(220);
    expect(frequency.explicit).toBe(true);
  });

  it("falls back to the manifest default", () => {
    const found = inspect(withOsc(), "osc")!;
    const gain = found.params.find((p) => p.spec.name === "gain")!;

    expect(gain.value).toBe(0.5);
    // Marked, so the panel can show that nothing has been set rather than
    // implying the user chose the default.
    expect(gain.explicit).toBe(false);
  });

  it("ignores a stored value that is not a finite number", () => {
    // A document from another tool, or a half-written edit.
    for (const bad of [null, "loud", NaN, Infinity, {}]) {
      const found = inspect(withOsc({ gain: bad }), "osc")!;
      const gain = found.params.find((p) => p.spec.name === "gain")!;
      expect(gain.value).toBe(0.5);
      expect(gain.explicit).toBe(false);
    }
  });

  it("lists options separately from parameters", () => {
    const found = inspect(withOsc({ waveform: "saw" }), "osc")!;
    // Discrete choices are not smoothed and cannot be modulated, so mixing them
    // in with params would offer controls that silently do nothing.
    expect(found.options.map((o) => o.spec.name)).toEqual(["waveform"]);
    expect(found.options[0].value).toBe("saw");
    expect(found.params.some((p) => p.spec.name === "waveform")).toBe(false);
  });

  it("falls back when an option holds a value not in its choices", () => {
    const found = inspect(withOsc({ waveform: "bagpipe" }), "osc")!;
    expect(found.options[0].value).toBe("sine");
  });

  it("describes an unknown node instead of returning nothing", () => {
    const graph = doc({
      graph: {
        nodes: [{ id: "x", type: "fx.timemachine", realm: "rt" }],
        edges: [],
      },
    });
    const found = inspect(graph, "x")!;

    // An empty panel looks broken; the user needs to see what is selected and
    // why there is nothing to edit.
    expect(found.unknown).toBe(true);
    expect(found.title).toBe("fx.timemachine");
    expect(found.params).toEqual([]);
  });

  it("returns null for a node that is not there", () => {
    expect(inspect(withOsc(), "ghost")).toBeNull();
  });

  it("prefers the node's own title", () => {
    const graph = withOsc();
    graph.graph.nodes[0].title = "Bass";
    expect(inspect(graph, "osc")!.title).toBe("Bass");
  });
});

describe("modulation on a parameter", () => {
  function modulated(): StudioProject {
    return doc({
      graph: {
        nodes: [
          { id: "osc", type: "gen.oscillator", realm: "rt" },
          { id: "src", type: "gen.noise", realm: "rt" },
        ],
        edges: [
          {
            id: "m1",
            from: { node: "src", port: "out" },
            to: { node: "osc", port: "param:frequency" },
            amount: 0.25,
          },
          {
            id: "a1",
            from: { node: "src", port: "out" },
            to: { node: "osc", port: "in" },
          },
        ],
      },
    });
  }

  it("attaches control edges to the parameter they target", () => {
    const found = inspect(modulated(), "osc")!;
    const frequency = found.params.find((p) => p.spec.name === "frequency")!;

    expect(frequency.modulation.map((e) => e.id)).toEqual(["m1"]);
    expect(frequency.modulation[0].amount).toBe(0.25);
  });

  it("does not mistake a signal edge for modulation", () => {
    const byParam = incomingModulation(modulated(), "osc");
    expect([...byParam.keys()]).toEqual(["frequency"]);
  });

  it("leaves unmodulated parameters empty", () => {
    const found = inspect(modulated(), "osc")!;
    expect(
      found.params.find((p) => p.spec.name === "gain")!.modulation,
    ).toEqual([]);
  });
});

describe("control scaling", () => {
  const linear: ParamSpec = { name: "gain", default: 0.5, min: 0, max: 1 };
  const exponential: ParamSpec = {
    name: "frequency",
    default: 440,
    min: 0,
    max: 20000,
    curve: "exponential",
  };

  it("maps a linear parameter proportionally", () => {
    expect(normalize(linear, 0)).toBe(0);
    expect(normalize(linear, 0.5)).toBeCloseTo(0.5, 10);
    expect(normalize(linear, 1)).toBe(1);
  });

  it("round-trips both curves", () => {
    for (const spec of [linear, exponential]) {
      for (const position of [0, 0.1, 0.25, 0.5, 0.75, 0.9, 1]) {
        expect(normalize(spec, denormalize(spec, position))).toBeCloseTo(
          position,
          6,
        );
      }
    }
  });

  it("gives the audible range real travel on an exponential control", () => {
    // A linear frequency control spends nine tenths of its travel above 2 kHz
    // and makes the octave a musician wants unusable.
    const at440 = normalize(exponential, 440);
    expect(at440).toBeGreaterThan(0.4);
    expect(at440).toBeLessThan(0.85);
  });

  it("survives a minimum of zero on an exponential curve", () => {
    // log(0) is -Infinity, and `frequency` legitimately starts at 0.
    expect(Number.isFinite(normalize(exponential, 0))).toBe(true);
    expect(normalize(exponential, 0)).toBe(0);
    expect(Number.isFinite(denormalize(exponential, 0))).toBe(true);
  });

  it("clamps rather than escaping its range", () => {
    expect(normalize(linear, 5)).toBe(1);
    expect(normalize(linear, -5)).toBe(0);
    expect(denormalize(linear, 5)).toBe(1);
    expect(denormalize(linear, -5)).toBe(0);
  });

  it("handles a zero-width range without dividing by zero", () => {
    const stuck: ParamSpec = { name: "x", default: 1, min: 1, max: 1 };
    expect(Number.isFinite(normalize(stuck, 1))).toBe(true);
  });
});

describe("dragging a control", () => {
  const spec: ParamSpec = { name: "gain", default: 0.5, min: 0, max: 1 };

  it("moves the value with the pointer", () => {
    expect(dragTo(spec, 0.5, 100, { pixelsForFullRange: 200 })).toBeCloseTo(
      1,
      6,
    );
    expect(dragTo(spec, 0.5, -100, { pixelsForFullRange: 200 })).toBeCloseTo(
      0,
      6,
    );
  });

  it("moves a twentieth as far when fine", () => {
    const coarse = dragTo(spec, 0.5, 20, { pixelsForFullRange: 200 });
    const fine = dragTo(spec, 0.5, 20, {
      pixelsForFullRange: 200,
      fine: true,
    });
    // What makes a 0–20000 Hz control usable for setting 440.
    expect(fine - 0.5).toBeCloseTo((coarse - 0.5) * 0.05, 6);
  });

  it("stops at the ends", () => {
    expect(dragTo(spec, 0.9, 9999)).toBe(1);
    expect(dragTo(spec, 0.1, -9999)).toBe(0);
  });
});

describe("formatting a value", () => {
  it("labels decibels, hertz and pan", () => {
    expect(
      formatValue({ name: "gain_db", default: 0, min: -60, max: 6 }, -6),
    ).toBe("-6.0 dB");
    expect(
      formatValue({ name: "frequency", default: 440, min: 0, max: 20000 }, 440),
    ).toBe("440.0 Hz");
    expect(
      formatValue(
        { name: "frequency", default: 440, min: 0, max: 20000 },
        5000,
      ),
    ).toBe("5.00 kHz");
  });

  it("reads pan the way a mixer does", () => {
    const pan: ParamSpec = { name: "pan", default: 0, min: -1, max: 1 };
    // "L50" is what an engineer says; "-0.500" is what a computer says.
    expect(formatValue(pan, -0.5)).toBe("L50");
    expect(formatValue(pan, 0.5)).toBe("R50");
    expect(formatValue(pan, 0)).toBe("C");
  });

  it("falls back to a plain ratio", () => {
    expect(
      formatValue({ name: "gain", default: 0.5, min: 0, max: 1 }, 0.25),
    ).toBe("0.250");
  });
});
