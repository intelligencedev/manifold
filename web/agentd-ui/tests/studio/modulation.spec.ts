import { describe, expect, it } from "vitest";

import { buildProgram } from "@/lib/studio/engine/build";
import { compile, type CompileNode } from "@/lib/studio/engine/core/compile";
import type { EngineNode } from "@/lib/studio/engine/core/node";
import { renderBlocks, summarize } from "@/lib/studio/engine/test/golden";
import type { StudioProject } from "@/types/studio";

const SR = 48000;
const BLOCK = 128;

/**
 * The test this task exists for.
 *
 * A modulation edge is expressible in the document, drawable on the canvas and
 * savable to disk without the engine knowing anything about it — in which case
 * it draws, saves, reloads and does nothing. That is the worst kind of feature,
 * because it looks finished. These tests are about audio changing.
 */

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
      sample_rate: SR,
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

/** A tone into the master, with an LFO that may or may not be wired up. */
function patch(options: { modulate?: boolean; amount?: number } = {}) {
  // The LFO is declared *after* the node it modulates, on purpose. The
  // compiler breaks ordering ties by declaration order, so declaring it first
  // would produce the right order by accident and the ordering test below
  // would pass even if modulation edges were ignored by the topological sort.
  const nodes: StudioProject["graph"]["nodes"] = [
    {
      id: "osc",
      type: "gen.oscillator",
      realm: "rt",
      params: { frequency: 440, gain: 0.5 },
    },
    { id: "master", type: "mix.master", realm: "rt" },
    {
      id: "lfo",
      type: "mod.lfo",
      realm: "rt",
      params: { rate: 8, depth: 1, shape: "sine" },
    },
  ];
  const edges: StudioProject["graph"]["edges"] = [
    {
      id: "a1",
      from: { node: "osc", port: "out" },
      to: { node: "master", port: "in" },
    },
  ];
  if (options.modulate) {
    edges.push({
      id: "m1",
      from: { node: "lfo", port: "out" },
      to: { node: "osc", port: "param:gain" },
      amount: options.amount,
    });
  }
  return doc(nodes, edges);
}

function render(document: StudioProject, blocks = 96) {
  const { program } = buildProgram(document, {
    sampleRate: SR,
    blockSize: BLOCK,
  });
  return summarize(renderBlocks(program, blocks, { sampleRate: SR }));
}

describe("modulation reaches the audio", () => {
  it("changes the sound when a parameter is modulated", () => {
    const dry = render(patch());
    const wet = render(patch({ modulate: true }));

    expect(dry.peak).toBeGreaterThan(0.05);
    // If this passes with identical output, the whole feature is decorative.
    expect(wet.hash).not.toBe(dry.hash);
  });

  it("does nothing at zero amount", () => {
    const dry = render(patch());
    const zero = render(patch({ modulate: true, amount: 0 }));
    expect(zero.hash).toBe(dry.hash);
  });

  it("goes deeper as the amount rises", () => {
    // Modulating gain downward from its midpoint: more depth means more of the
    // signal is attenuated, so less energy overall.
    const shallow = render(patch({ modulate: true, amount: 0.25 }));
    const deep = render(patch({ modulate: true, amount: 1 }));
    expect(deep.rms).not.toBeCloseTo(shallow.rms, 4);
  });

  it("stays deterministic", () => {
    const first = render(patch({ modulate: true }));
    for (let i = 0; i < 3; i++) {
      expect(render(patch({ modulate: true }))).toEqual(first);
    }
  });

  it("renders the modulator before the node it modulates", () => {
    // A modulation edge is not an input, so nothing else forces this ordering.
    // Get it wrong and the target reads the previous block's value — audible as
    // a block of latency, and silent at compile time.
    const { program } = buildProgram(patch({ modulate: true }), {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    const order = program.steps.map((step) => step.id);
    expect(order.indexOf("lfo")).toBeLessThan(order.indexOf("osc"));
  });

  it("keeps the master as the program output, whatever else is unconnected", () => {
    // A node that feeds nothing is a terminal, and an unconnected LFO declared
    // after the master used to become the final step — so the program's output
    // was a control signal rather than the mix. The graph is valid and looks
    // right on the canvas; only the sound is wrong.
    const graph = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.5 },
        },
        { id: "master", type: "mix.master", realm: "rt" },
        { id: "lfo", type: "mod.lfo", realm: "rt", params: { rate: 3 } },
      ],
      [
        {
          id: "a1",
          from: { node: "osc", port: "out" },
          to: { node: "master", port: "in" },
        },
      ],
    );

    const { program } = buildProgram(graph, {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    expect(program.steps.at(-1)!.id).toBe("master");

    // And it still sounds like the oscillator, not like a 3 Hz ramp: 4096
    // samples at 440 Hz is about 37 cycles, where the LFO would give under two.
    const rendered = summarize(renderBlocks(program, 32, { sampleRate: SR }));
    expect(rendered.crossings).toBeGreaterThan(20);
  });

  it("resolves the source buffer at compile time", () => {
    const { program } = buildProgram(patch({ modulate: true }), {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    const osc = program.steps.find((step) => step.id === "osc")!;

    expect(osc.modulation).toHaveLength(1);
    expect(osc.modulation[0].param).toBe("gain");
    // Looked up once, not per block: a map lookup in the audio callback is
    // work that has to happen 375 times a second for no reason.
    expect(osc.modulation[0].source).toBeGreaterThanOrEqual(0);
  });

  it("defaults an unspecified amount to full depth", () => {
    const { program } = buildProgram(patch({ modulate: true }), {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    const osc = program.steps.find((step) => step.id === "osc")!;
    expect(osc.modulation[0].amount).toBe(1);
  });

  it("ignores a modulation edge naming a parameter that does not exist", () => {
    const graph = patch({ modulate: true });
    graph.graph.edges[1].to.port = "param:nonsense";
    // The document is legal enough to load; the engine must not throw, and
    // must render the rest of the patch.
    expect(render(graph).peak).toBeGreaterThan(0.05);
  });

  it("does not delay the audio path to compensate for a control edge", () => {
    // Built against `compile` directly with nodes that actually report latency.
    // Going through `buildProgram` would compare zero to zero: no node type in
    // the registry reports any latency yet, so the assertion would pass
    // whatever the compiler did.
    //
    // Observed through delay compensation rather than `program.latency`, which
    // is the maximum over every node and so counts the slow node either way.
    // What matters is whether the *target* is pushed back.
    const build = (targetPort: string) => {
      const slow: EngineNode = { process: () => {}, latency: () => 512 };
      const plain = (): EngineNode => ({ process: () => {} });
      const node = (id: string, engine: EngineNode): CompileNode => ({
        id,
        node: engine,
        inputs: ["in"],
        outputs: ["out"],
        outputChannels: [2],
      });

      return compile({
        blockSize: BLOCK,
        nodes: [
          node("slow", slow),
          node("mid", plain()),
          node("direct", plain()),
          node("sink", plain()),
        ],
        edges: [
          // The edge under test: either modulation or plain audio.
          {
            from: { node: "slow", port: "out" },
            to: { node: "mid", port: targetPort },
          },
          {
            from: { node: "mid", port: "out" },
            to: { node: "sink", port: "in" },
          },
          {
            from: { node: "direct", port: "out" },
            to: { node: "sink", port: "in" },
          },
        ],
      });
    };

    // Two paths meet at `sink`, so the compiler aligns them and the delay it
    // inserts is exactly the latency it believes `mid` carries.
    const modulated = build("param:gain");
    const wired = build("in");

    const delayOf = (program: ReturnType<typeof build>) =>
      program.steps.find((step) => step.id === "sink")!.inputDelays[0];

    // A control edge carries no sound, so compensating for it would delay a
    // path nobody hears against one they do.
    expect(delayOf(modulated)).toBe(0);
    // The other half of the rule: excluding control edges must not accidentally
    // exclude audio ones.
    expect(delayOf(wired)).toBe(512);
  });
});

describe("the LFO", () => {
  function lfoOnly(params: Record<string, unknown>) {
    return doc([{ id: "lfo", type: "mod.lfo", realm: "rt", params }]);
  }

  it("produces a bipolar signal", () => {
    const { program } = buildProgram(lfoOnly({ rate: 20, depth: 1 }), {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    const rendered = renderBlocks(program, 128, { sampleRate: SR });

    let min = Infinity;
    let max = -Infinity;
    for (const sample of rendered) {
      if (sample < min) min = sample;
      if (sample > max) max = sample;
    }
    // Bipolar is what makes "amount 1 sweeps the parameter end to end" true.
    expect(min).toBeLessThan(-0.9);
    expect(max).toBeGreaterThan(0.9);
  });

  it("shifts with offset", () => {
    const { program } = buildProgram(
      lfoOnly({ rate: 20, depth: 0, offset: 0.5 }),
      { sampleRate: SR, blockSize: BLOCK },
    );
    const rendered = renderBlocks(program, 8, { sampleRate: SR });
    // Zero depth and a half offset is a steady value, which is how a unipolar
    // modulation source is built out of a bipolar one.
    expect(rendered[100]).toBeCloseTo(0.5, 5);
  });

  it("keeps running past the point a naive phase accumulator would stall", () => {
    const { program } = buildProgram(lfoOnly({ rate: 1, depth: 1 }), {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    // Long enough to catch a phase that grows without wrapping.
    const rendered = renderBlocks(program, 4000, { sampleRate: SR });
    const tail = rendered.subarray(rendered.length - 48000);

    let min = Infinity;
    let max = -Infinity;
    for (const sample of tail) {
      if (sample < min) min = sample;
      if (sample > max) max = sample;
    }
    expect(max - min).toBeGreaterThan(1);
  });

  it("renders each shape distinctly", () => {
    const hashes = new Set(
      ["sine", "triangle", "saw", "square"].map((shape) => {
        const { program } = buildProgram(lfoOnly({ rate: 20, shape }), {
          sampleRate: SR,
          blockSize: BLOCK,
        });
        return summarize(renderBlocks(program, 32, { sampleRate: SR })).hash;
      }),
    );
    expect(hashes.size).toBe(4);
  });

  it("falls back to sine for a shape it does not know", () => {
    const build = (shape: string) => {
      const { program } = buildProgram(lfoOnly({ rate: 20, shape }), {
        sampleRate: SR,
        blockSize: BLOCK,
      });
      return summarize(renderBlocks(program, 16, { sampleRate: SR })).hash;
    };
    expect(build("bagpipe")).toBe(build("sine"));
  });
});
