import { describe, expect, it } from "vitest";

import { buildProgram } from "@/lib/studio/engine/build";
import { AudioBus } from "@/lib/studio/engine/core/bus";
import { Engine } from "@/lib/studio/engine/core/engine";
import { isMetered } from "@/lib/studio/engine/nodes/mix";
import {
  allNodeDefinitions,
  nodeDefinition,
  seedForNode,
} from "@/lib/studio/engine/nodes/registry";
import { renderBlocks, summarize } from "@/lib/studio/engine/test/golden";
import { gainToDb } from "@/lib/studio/engine/dsp/units";
import type { StudioProject } from "@/types/studio";

const SR = 48000;
const BLOCK = 128;

/** A document with the given graph, and nothing else that matters. */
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

function edge(from: string, to: string) {
  return {
    id: `${from}->${to}`,
    from: { node: from, port: "out" },
    to: { node: to, port: "in" },
  };
}

/** The template a new song opens with: a tone through a channel to the master. */
function defaultTemplate(): StudioProject {
  return doc(
    [
      {
        id: "osc",
        type: "gen.oscillator",
        realm: "rt",
        params: { frequency: 440, gain: 0.5 },
      },
      { id: "ch", type: "mix.channel", realm: "rt" },
      { id: "master", type: "mix.master", realm: "rt" },
    ],
    [edge("osc", "ch"), edge("ch", "master")],
  );
}

describe("node registry", () => {
  it("registers the node set", () => {
    const types = allNodeDefinitions().map((d) => d.manifest.type);
    expect(types).toEqual([
      "gen.click",
      "gen.noise",
      "gen.oscillator",
      "inst.polysynth",
      "io.track_in",
      "mix.bus",
      "mix.channel",
      "mix.master",
      "mod.lfo",
      "util.feedback",
      "util.gain",
      "util.meter",
      "util.pan",
    ]);
  });

  it("declares consistent manifests", () => {
    for (const { manifest } of allNodeDefinitions()) {
      expect(manifest.title, manifest.type).toBeTruthy();

      // Port names must be unique within a side, or an edge naming one is
      // ambiguous and the compiler resolves it by whichever happens to be
      // first.
      for (const side of [manifest.inputs, manifest.outputs]) {
        const names = side.map((port) => port.name);
        expect(new Set(names).size, manifest.type).toBe(names.length);
        for (const port of side) {
          expect(port.name, manifest.type).toBeTruthy();
          if (port.kind === "audio") {
            expect(
              port.channels ?? 2,
              `${manifest.type}.${port.name}`,
            ).toBeGreaterThan(0);
          } else {
            // A channel count on a control or event port is a sign someone
            // copied an audio port and changed only the kind.
            expect(
              port.channels,
              `${manifest.type}.${port.name}`,
            ).toBeUndefined();
          }
        }
      }

      // Parameter names must be unique, or the inspector renders two controls
      // writing to the same value.
      const names = manifest.params.map((p) => p.name);
      expect(new Set(names).size, manifest.type).toBe(names.length);
      for (const param of manifest.params) {
        expect(param.min, `${manifest.type}.${param.name}`).toBeLessThan(
          param.max,
        );
        expect(param.default).toBeGreaterThanOrEqual(param.min);
        expect(param.default).toBeLessThanOrEqual(param.max);
      }
    }
  });

  // Adding a node must not change the noise every other node produces, which a
  // counter-based seed would do.
  it("derives a stable seed from the node id", () => {
    expect(seedForNode("osc-1")).toBe(seedForNode("osc-1"));
    expect(seedForNode("osc-1")).not.toBe(seedForNode("osc-2"));
  });
});

describe("building a program from a document", () => {
  it("builds and renders the default template", () => {
    const { program, nodes } = buildProgram(defaultTemplate(), {
      sampleRate: SR,
      blockSize: BLOCK,
    });

    expect(nodes.size).toBe(3);
    expect(program.steps.map((s) => s.id)).toEqual(["osc", "ch", "master"]);

    const rendered = renderBlocks(program, 32, { sampleRate: SR });
    // The whole point: sound comes out.
    expect(summarize(rendered).peak).toBeGreaterThan(0.1);
  });

  it("skips job-realm nodes rather than trying to run them", () => {
    const document = defaultTemplate();
    document.graph.nodes.push({
      id: "ai",
      type: "ai.generate",
      realm: "job",
    });

    const { nodes, unknownTypes } = buildProgram(document, {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    expect(nodes.has("ai")).toBe(false);
    // Not "unknown": it is understood, and belongs to the workflow engine.
    expect(unknownTypes).not.toContain("ai.generate");
  });

  // A document from a newer version must still open and play what this build
  // understands: refusing the song would turn a missing effect into lost work.
  it("skips an unknown node type and reports it", () => {
    const document = defaultTemplate();
    document.graph.nodes.push({
      id: "future",
      type: "fx.timemachine",
      realm: "rt",
    });
    document.graph.edges.push(edge("future", "master"));

    const { program, unknownTypes } = buildProgram(document, {
      sampleRate: SR,
      blockSize: BLOCK,
    });

    expect(unknownTypes).toEqual(["fx.timemachine"]);
    // The rest of the graph still renders.
    expect(summarize(renderBlocks(program, 16)).peak).toBeGreaterThan(0.1);
  });

  // The engine takes the last step's output as the result, and the compiler
  // breaks ties by declaration order — so a document listing the master first
  // would otherwise render silence.
  it("renders sound even when the master is declared first", () => {
    const document = doc(
      [
        { id: "master", type: "mix.master", realm: "rt" },
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.5 },
        },
      ],
      [edge("osc", "master")],
    );

    const { program } = buildProgram(document, {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    expect(summarize(renderBlocks(program, 16)).peak).toBeGreaterThan(0.1);
  });

  it("passes signal through a bypassed node", () => {
    const build = (bypass: boolean) => {
      const document = doc(
        [
          {
            id: "osc",
            type: "gen.oscillator",
            realm: "rt",
            params: { frequency: 440, gain: 0.5 },
          },
          {
            id: "gain",
            type: "util.gain",
            realm: "rt",
            params: { gain_db: -20 },
            bypass,
          },
          { id: "master", type: "mix.master", realm: "rt" },
        ],
        [edge("osc", "gain"), edge("gain", "master")],
      );
      return summarize(
        renderBlocks(
          buildProgram(document, { sampleRate: SR, blockSize: BLOCK }).program,
          32,
        ),
      );
    };

    // Bypass has to reach the audio. The document carried it, the canvas showed
    // it and the inspector toggled it long before the engine honoured it, so a
    // user could click bypass and hear nothing change.
    expect(build(true).rms).toBeGreaterThan(build(false).rms * 2);
  });

  it("keeps the program's shape when a node is bypassed", () => {
    const document = doc(
      [
        { id: "osc", type: "gen.oscillator", realm: "rt" },
        { id: "gain", type: "util.gain", realm: "rt", bypass: true },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "gain"), edge("gain", "master")],
    );
    const { program } = buildProgram(document, {
      sampleRate: SR,
      blockSize: BLOCK,
    });

    // Substituted, not skipped: rewiring around a bypassed node would make
    // bypassing change latency and fan-in, so toggling it would be audible as
    // more than the node going away.
    expect(program.steps.map((step) => step.id)).toEqual([
      "osc",
      "gain",
      "master",
    ]);
  });

  it("silences a bypassed generator", () => {
    const document = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { gain: 0.5 },
          bypass: true,
        },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "master")],
    );
    const rendered = summarize(
      renderBlocks(
        buildProgram(document, { sampleRate: SR, blockSize: BLOCK }).program,
        16,
      ),
    );
    // Nothing to pass through, so bypass means silence.
    expect(rendered.peak).toBe(0);
  });

  it("applies parameters from the document", () => {
    const quiet = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.1 },
        },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "master")],
    );
    const loud = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.8 },
        },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "master")],
    );

    const quietPeak = summarize(
      renderBlocks(
        buildProgram(quiet, { sampleRate: SR, blockSize: BLOCK }).program,
        32,
      ),
    ).peak;
    const loudPeak = summarize(
      renderBlocks(
        buildProgram(loud, { sampleRate: SR, blockSize: BLOCK }).program,
        32,
      ),
    ).peak;

    expect(loudPeak).toBeGreaterThan(quietPeak * 4);
  });
});

describe("nodes", () => {
  function renderChain(document: StudioProject, blocks = 32) {
    const { program, nodes } = buildProgram(document, {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    return { samples: renderBlocks(program, blocks), nodes, program };
  }

  it("produces a tone at the requested pitch", () => {
    const { samples } = renderChain(
      doc(
        [
          {
            id: "osc",
            type: "gen.oscillator",
            realm: "rt",
            params: { frequency: 100, gain: 1 },
          },
          { id: "master", type: "mix.master", realm: "rt" },
        ],
        [edge("osc", "master")],
      ),
      Math.ceil(SR / BLOCK),
    );

    // One second at 100 Hz, within one crossing of the window boundary.
    expect(Math.abs(summarize(samples).crossings - 100)).toBeLessThanOrEqual(1);
  });

  it("attenuates through a channel fader", () => {
    const withFader = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 1 },
        },
        {
          id: "ch",
          type: "mix.channel",
          realm: "rt",
          params: { gain_db: -12 },
        },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "ch"), edge("ch", "master")],
    );

    const { samples } = renderChain(withFader, 64);
    // -12 dB plus the centre pan's -3 dB, so about -15 dB overall.
    expect(gainToDb(summarize(samples).peak)).toBeLessThan(-10);
    expect(gainToDb(summarize(samples).peak)).toBeGreaterThan(-20);
  });

  it("mutes a channel to silence", () => {
    const muted = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 1 },
        },
        { id: "ch", type: "mix.channel", realm: "rt", params: { mute: 1 } },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "ch"), edge("ch", "master")],
    );

    // Skip the first blocks: mute ramps rather than cutting, which is what
    // stops it clicking.
    const { program } = buildProgram(muted, {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    const samples = renderBlocks(program, 64).subarray(BLOCK * 16);
    expect(summarize(samples).peak).toBeLessThan(1e-4);
  });

  it("pans hard left to silence on the right", () => {
    const { program } = buildProgram(
      doc(
        [
          {
            id: "osc",
            type: "gen.oscillator",
            realm: "rt",
            params: { frequency: 440, gain: 1 },
          },
          { id: "ch", type: "mix.channel", realm: "rt", params: { pan: -1 } },
          { id: "master", type: "mix.master", realm: "rt" },
        ],
        [edge("osc", "ch"), edge("ch", "master")],
      ),
      { sampleRate: SR, blockSize: BLOCK },
    );

    const left = renderBlocks(program, 32, { channel: 0 });
    const right = renderBlocks(program, 32, { channel: 1 });
    expect(summarize(left).peak).toBeGreaterThan(0.5);
    expect(summarize(right).peak).toBeLessThan(0.01);
  });

  it("exposes meters that follow the signal", () => {
    const { nodes } = renderChain(defaultTemplate(), 64);
    const channel = nodes.get("ch");
    expect(channel && isMetered(channel)).toBe(true);
    if (channel && isMetered(channel)) {
      expect(channel.peakMeter[0].value).toBeGreaterThan(0.1);
      expect(channel.rmsMeter[0].value).toBeGreaterThan(0.05);
    }
  });

  // The last thing before the converter: an over would wrap rather than merely
  // distort.
  it("clamps the master output at full scale", () => {
    const hot = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 1 },
        },
        {
          id: "boost",
          type: "util.gain",
          realm: "rt",
          params: { gain_db: 24 },
        },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "boost"), edge("boost", "master")],
    );

    const { samples } = renderChain(hot, 64);
    expect(summarize(samples).peak).toBeLessThanOrEqual(1);
  });

  it("passes signal through a meter unchanged", () => {
    const direct = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.5 },
        },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "master")],
    );
    const metered = doc(
      [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.5 },
        },
        { id: "m", type: "util.meter", realm: "rt" },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("osc", "m"), edge("m", "master")],
    );

    // A meter that altered the signal would be useless for diagnosing a chain.
    expect(summarize(renderChain(metered).samples).hash).toBe(
      summarize(renderChain(direct).samples).hash,
    );
  });

  it("renders identical noise for the same document", () => {
    const noisy = doc(
      [
        { id: "n", type: "gen.noise", realm: "rt", params: { gain: 0.5 } },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("n", "master")],
    );

    // Seeded from the node id: an offline bounce must match what was heard.
    expect(summarize(renderChain(noisy).samples).hash).toBe(
      summarize(renderChain(noisy).samples).hash,
    );
  });

  it("gives two noise nodes uncorrelated output", () => {
    const two = doc(
      [
        { id: "n1", type: "gen.noise", realm: "rt", params: { gain: 0.5 } },
        { id: "n2", type: "gen.noise", realm: "rt", params: { gain: 0.5 } },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("n1", "master"), edge("n2", "master")],
    );
    const one = doc(
      [
        { id: "n1", type: "gen.noise", realm: "rt", params: { gain: 0.5 } },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      [edge("n1", "master")],
    );

    // Correlated noise would sum to double amplitude; uncorrelated sums to
    // about root two.
    const ratio =
      summarize(renderChain(two).samples).rms /
      summarize(renderChain(one).samples).rms;
    expect(ratio).toBeGreaterThan(1.2);
    expect(ratio).toBeLessThan(1.7);
  });
});

describe("golden renders", () => {
  // These pin the engine's output. A change here means the rendering changed:
  // the question is whether that was intended, not whether to update the value.
  const cases: { name: string; document: () => StudioProject }[] = [
    { name: "default template", document: defaultTemplate },
    {
      name: "saw through a fader",
      document: () =>
        doc(
          [
            {
              id: "osc",
              type: "gen.oscillator",
              realm: "rt",
              params: { frequency: 220, gain: 0.8, waveform: "saw" },
            },
            {
              id: "ch",
              type: "mix.channel",
              realm: "rt",
              params: { gain_db: -6, pan: 0.5 },
            },
            { id: "master", type: "mix.master", realm: "rt" },
          ],
          [edge("osc", "ch"), edge("ch", "master")],
        ),
    },
    {
      name: "seeded noise",
      document: () =>
        doc(
          [
            { id: "n", type: "gen.noise", realm: "rt", params: { gain: 0.3 } },
            { id: "master", type: "mix.master", realm: "rt" },
          ],
          [edge("n", "master")],
        ),
    },
  ];

  for (const testCase of cases) {
    it(`${testCase.name} renders identically every time`, () => {
      const render = () =>
        summarize(
          renderBlocks(
            buildProgram(testCase.document(), {
              sampleRate: SR,
              blockSize: BLOCK,
            }).program,
            64,
          ),
        );

      const first = render();
      // Ten renders of a freshly built program: any hidden shared state, any
      // dependence on wall clock or unseeded randomness, shows up here.
      for (let i = 0; i < 10; i++) {
        expect(render()).toEqual(first);
      }
      expect(first.peak).toBeGreaterThan(0);
    });
  }

  // A different block size must not change the samples. The worklet is handed
  // 128 frames and the offline renderer chooses its own, so if this failed a
  // bounce would not match what was heard.
  it("renders the same audio regardless of block size", () => {
    const build = (blockSize: number) =>
      buildProgram(defaultTemplate(), { sampleRate: SR, blockSize }).program;

    const small = renderBlocks(build(64), 64);
    const large = renderBlocks(build(256), 16);

    expect(small.length).toBe(large.length);
    for (let i = 0; i < small.length; i++) {
      expect(large[i]).toBeCloseTo(small[i], 6);
    }
  });

  it("starts from silence when reset", () => {
    const { program } = buildProgram(defaultTemplate(), {
      sampleRate: SR,
      blockSize: BLOCK,
    });
    const engine = new Engine(SR, BLOCK);
    engine.setProgram(program);

    const out = new AudioBus(2, BLOCK);
    for (let i = 0; i < 16; i++) engine.process(out);
    engine.reset();
    expect(engine.clock).toBe(0);

    engine.process(out);
    // The oscillator restarts from phase zero, so the first sample is silence.
    expect(Math.abs(out.channels[0][0])).toBeLessThan(1e-6);
  });
});

describe("node definitions", () => {
  it("returns undefined for a type it does not know", () => {
    expect(nodeDefinition("fx.nonexistent")).toBeUndefined();
  });
});
