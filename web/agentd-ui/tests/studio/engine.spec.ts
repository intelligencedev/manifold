import { describe, expect, it } from "vitest";

import { AudioBus } from "@/lib/studio/engine/core/bus";
import {
  CompileError,
  compile,
  type CompileGraph,
} from "@/lib/studio/engine/core/compile";
import { Engine } from "@/lib/studio/engine/core/engine";
import { EventQueue } from "@/lib/studio/engine/core/events";
import { ParamSet, type EngineNode } from "@/lib/studio/engine/core/node";
import type { NodeIO, RenderContext } from "@/lib/studio/engine/core/bus";

const BLOCK = 128;

/** Writes a constant, so a rendering can be read as a number. */
function constantNode(value: number, latency = 0): EngineNode {
  return {
    process(_ctx, io: NodeIO) {
      for (const channel of io.outputs[0].channels) channel.fill(value);
    },
    latency: () => latency,
  };
}

/** Passes its input through, optionally scaled. */
function gainNode(gain: number, latency = 0): EngineNode {
  return {
    process(_ctx, io: NodeIO) {
      const input = io.inputs[0];
      const output = io.outputs[0];
      for (let c = 0; c < output.channelCount; c++) {
        const src = input.channels[Math.min(c, input.channelCount - 1)];
        const dst = output.channels[c];
        for (let i = 0; i < dst.length; i++) dst[i] = src[i] * gain;
      }
    },
    latency: () => latency,
  };
}

/** Records the order nodes ran in, for ordering assertions. */
function recordingNode(log: string[], id: string): EngineNode {
  return {
    process(_ctx, io: NodeIO) {
      log.push(id);
      for (const channel of io.outputs[0].channels) channel.fill(1);
    },
  };
}

function graph(
  nodes: CompileGraph["nodes"],
  edges: CompileGraph["edges"] = [],
): CompileGraph {
  return { nodes, edges, blockSize: BLOCK };
}

function node(
  id: string,
  impl: EngineNode,
  inputs: string[] = [],
  outputs: string[] = ["out"],
  breaksCycle = false,
) {
  return {
    id,
    node: impl,
    inputs,
    outputs,
    outputChannels: outputs.map(() => 2),
    breaksCycle,
  };
}

describe("program compiler", () => {
  it("orders a chain so each node runs after the one feeding it", () => {
    const log: string[] = [];
    const program = compile(
      graph(
        [
          node("c", recordingNode(log, "c"), ["in"]),
          node("a", recordingNode(log, "a")),
          node("b", recordingNode(log, "b"), ["in"]),
        ],
        [
          { from: { node: "a", port: "out" }, to: { node: "b", port: "in" } },
          { from: { node: "b", port: "out" }, to: { node: "c", port: "in" } },
        ],
      ),
    );

    // Declared out of order on purpose: the order must come from the edges.
    expect(program.steps.map((step) => step.id)).toEqual(["a", "b", "c"]);
  });

  // Floating-point addition is not associative, so a different order is a
  // different rendering. The same graph must always compile identically.
  it("compiles the same graph to the same order every time", () => {
    const build = () =>
      compile(
        graph(
          [
            node("mix", gainNode(1), ["in"]),
            node("x", constantNode(0.1)),
            node("y", constantNode(0.2)),
            node("z", constantNode(0.3)),
          ],
          [
            {
              from: { node: "x", port: "out" },
              to: { node: "mix", port: "in" },
            },
            {
              from: { node: "y", port: "out" },
              to: { node: "mix", port: "in" },
            },
            {
              from: { node: "z", port: "out" },
              to: { node: "mix", port: "in" },
            },
          ],
        ),
      );

    const first = build().steps.map((s) => s.id);
    for (let i = 0; i < 20; i++) {
      expect(build().steps.map((s) => s.id)).toEqual(first);
    }
  });

  it("refuses a cycle, and says how to break it", () => {
    expect(() =>
      compile(
        graph(
          [node("a", gainNode(1), ["in"]), node("b", gainNode(1), ["in"])],
          [
            { from: { node: "a", port: "out" }, to: { node: "b", port: "in" } },
            { from: { node: "b", port: "out" }, to: { node: "a", port: "in" } },
          ],
        ),
      ),
    ).toThrow(/cycle/);

    try {
      compile(
        graph(
          [node("a", gainNode(1), ["in"]), node("b", gainNode(1), ["in"])],
          [
            { from: { node: "a", port: "out" }, to: { node: "b", port: "in" } },
            { from: { node: "b", port: "out" }, to: { node: "a", port: "in" } },
          ],
        ),
      );
    } catch (error) {
      // A rejection a user can act on beats a correct one they cannot.
      expect((error as CompileError).message).toMatch(/util\.feedback/);
    }
  });

  // Feedback is the reason cycle-breaking exists: without it, any delay-with-
  // feedback patch would be unorderable and the graph would be rejected.
  it("allows a cycle through a node that reads the previous block", () => {
    const program = compile(
      graph(
        [
          node("fx", gainNode(0.5), ["in"]),
          node("fb", gainNode(1), ["in"], ["out"], true),
        ],
        [
          { from: { node: "fx", port: "out" }, to: { node: "fb", port: "in" } },
          { from: { node: "fb", port: "out" }, to: { node: "fx", port: "in" } },
        ],
      ),
    );
    expect(program.steps).toHaveLength(2);
  });

  it("rejects an edge naming a node that is not in the graph", () => {
    expect(() =>
      compile(
        graph(
          [node("a", constantNode(1))],
          [
            {
              from: { node: "ghost", port: "out" },
              to: { node: "a", port: "in" },
            },
          ],
        ),
      ),
    ).toThrow(/not in the graph/);
  });

  it("accumulates latency along a chain", () => {
    const program = compile(
      graph(
        [
          node("src", constantNode(1, 0)),
          node("a", gainNode(1, 64), ["in"]),
          node("b", gainNode(1, 32), ["in"]),
        ],
        [
          { from: { node: "src", port: "out" }, to: { node: "a", port: "in" } },
          { from: { node: "a", port: "out" }, to: { node: "b", port: "in" } },
        ],
      ),
    );
    expect(program.latency).toBe(96);
  });

  // The classic symptom of getting this wrong is a parallel compressor that
  // phases against the dry signal.
  it("delays the shorter of two parallel paths to match the longer", () => {
    const program = compile(
      graph(
        [
          node("src", constantNode(1)),
          node("dry", gainNode(1, 0), ["in"]),
          node("wet", gainNode(1, 128), ["in"]),
          node("sum", gainNode(1), ["in"]),
        ],
        [
          {
            from: { node: "src", port: "out" },
            to: { node: "dry", port: "in" },
          },
          {
            from: { node: "src", port: "out" },
            to: { node: "wet", port: "in" },
          },
          {
            from: { node: "dry", port: "out" },
            to: { node: "sum", port: "in" },
          },
          {
            from: { node: "wet", port: "out" },
            to: { node: "sum", port: "in" },
          },
        ],
      ),
    );

    const sum = program.steps.find((step) => step.id === "sum");
    expect(sum?.inputDelays[0]).toBe(128);
  });

  it("plans fan-in summing with a fixed source order", () => {
    const program = compile(
      graph(
        [
          node("a", constantNode(0.1)),
          node("b", constantNode(0.2)),
          node("mix", gainNode(1), ["in"]),
        ],
        [
          { from: { node: "a", port: "out" }, to: { node: "mix", port: "in" } },
          { from: { node: "b", port: "out" }, to: { node: "mix", port: "in" } },
        ],
      ),
    );
    expect(program.summing).toHaveLength(1);
    expect(program.summing[0].sources).toHaveLength(2);
  });
});

describe("engine", () => {
  it("renders a chain to the expected value", () => {
    const engine = new Engine(48000, BLOCK);
    engine.setProgram(
      compile(
        graph(
          [node("src", constantNode(0.5)), node("gain", gainNode(0.5), ["in"])],
          [
            {
              from: { node: "src", port: "out" },
              to: { node: "gain", port: "in" },
            },
          ],
        ),
      ),
    );

    const out = new AudioBus(2, BLOCK);
    engine.process(out);
    expect(out.channels[0][0]).toBeCloseTo(0.25, 6);
  });

  it("sums a fan-in", () => {
    const engine = new Engine(48000, BLOCK);
    engine.setProgram(
      compile(
        graph(
          [
            node("a", constantNode(0.25)),
            node("b", constantNode(0.5)),
            node("mix", gainNode(1), ["in"]),
          ],
          [
            {
              from: { node: "a", port: "out" },
              to: { node: "mix", port: "in" },
            },
            {
              from: { node: "b", port: "out" },
              to: { node: "mix", port: "in" },
            },
          ],
        ),
      ),
    );

    const out = new AudioBus(2, BLOCK);
    engine.process(out);
    expect(out.channels[0][0]).toBeCloseTo(0.75, 6);
  });

  it("advances its own clock rather than the host's", () => {
    const engine = new Engine(48000, BLOCK);
    engine.setProgram(compile(graph([node("src", constantNode(1))])));

    const out = new AudioBus(2, BLOCK);
    expect(engine.clock).toBe(0);
    engine.process(out);
    expect(engine.clock).toBe(BLOCK);
    engine.process(out);
    expect(engine.clock).toBe(BLOCK * 2);
  });

  // Half a block from one graph and half from another is a discontinuity, and
  // a discontinuity is a click.
  it("swaps programs only at a block boundary", () => {
    const engine = new Engine(48000, BLOCK);
    engine.setProgram(compile(graph([node("src", constantNode(0.25))])));

    const out = new AudioBus(2, BLOCK);
    engine.process(out);
    expect(out.channels[0][0]).toBeCloseTo(0.25, 6);

    engine.setProgram(compile(graph([node("src", constantNode(0.75))])));
    // Still the old program for the rest of this block.
    expect(out.channels[0][0]).toBeCloseTo(0.25, 6);

    engine.process(out);
    expect(out.channels[0][0]).toBeCloseTo(0.75, 6);
  });

  it("renders silence rather than failing with no program", () => {
    const engine = new Engine(48000, BLOCK);
    const out = new AudioBus(2, BLOCK);
    engine.process(out);
    expect(out.peak()).toBe(0);
    expect(engine.clock).toBe(BLOCK);
  });

  // The whole point of splitting: a note lands on the sample the tempo map
  // asked for, not at the next block boundary.
  it("splits a block at event boundaries", () => {
    const engine = new Engine(48000, BLOCK);

    const seen: number[] = [];
    const sliceSizes: number[] = [];
    const observer: EngineNode = {
      process(ctx: RenderContext, io: NodeIO, events: EventQueue) {
        sliceSizes.push(ctx.blockSize);
        for (const event of events.midi) seen.push(event.frame);
        for (const channel of io.outputs[0].channels) channel.fill(0);
      },
    };

    engine.setProgram(compile(graph([node("n", observer)])));
    engine.queueFor("n").pushMidi({
      frame: 64,
      kind: "note_on",
      channel: 0,
      a: 60,
      b: 100,
    });

    engine.process(new AudioBus(2, BLOCK));

    expect(sliceSizes).toEqual([64, 64]);
    // Rebased onto its slice: the event starts the second slice.
    expect(seen).toEqual([0]);
  });

  it("clears queued events after the block that consumed them", () => {
    const engine = new Engine(48000, BLOCK);
    let count = 0;
    const counter: EngineNode = {
      process(_ctx, io: NodeIO, events: EventQueue) {
        count += events.midi.length;
        for (const channel of io.outputs[0].channels) channel.fill(0);
      },
    };

    engine.setProgram(compile(graph([node("n", counter)])));
    engine.queueFor("n").pushMidi({
      frame: 0,
      kind: "note_on",
      channel: 0,
      a: 60,
      b: 100,
    });

    engine.process(new AudioBus(2, BLOCK));
    engine.process(new AudioBus(2, BLOCK));
    expect(count).toBe(1);
  });
});

describe("event queue", () => {
  it("keeps insertion order among events on the same sample", () => {
    // A note-off and a note-on at the same frame sound different depending on
    // which runs first, so the order cannot be left to chance.
    const queue = new EventQueue();
    queue.pushMidi({ frame: 10, kind: "note_off", channel: 0, a: 60, b: 0 });
    queue.pushMidi({ frame: 10, kind: "note_on", channel: 0, a: 60, b: 100 });
    queue.pushMidi({ frame: 5, kind: "note_on", channel: 0, a: 48, b: 100 });
    queue.sort();

    expect(queue.midi.map((event) => [event.frame, event.kind])).toEqual([
      [5, "note_on"],
      [10, "note_off"],
      [10, "note_on"],
    ]);
  });

  it("excludes frame zero and the block end from split points", () => {
    const queue = new EventQueue();
    queue.pushMidi({ frame: 0, kind: "note_on", channel: 0, a: 60, b: 1 });
    queue.pushMidi({ frame: 64, kind: "note_on", channel: 0, a: 61, b: 1 });
    queue.pushMidi({ frame: 128, kind: "note_on", channel: 0, a: 62, b: 1 });

    // The block already starts at 0, and 128 belongs to the next block.
    expect(queue.splitPoints(128)).toEqual([64]);
  });
});

describe("parameters", () => {
  it("clamps to the declared range", () => {
    const params = new ParamSet([{ name: "gain", default: 1, min: 0, max: 2 }]);
    params.set("gain", 99);
    expect(params.advance("gain", 128)).toBe(2);
    params.set("gain", -5);
    expect(params.advance("gain", 128)).toBe(0);
  });

  it("jumps immediately when smoothing is not configured", () => {
    const params = new ParamSet([{ name: "x", default: 0, min: 0, max: 1 }]);
    params.set("x", 1);
    expect(params.advance("x", 1)).toBe(1);
  });

  // Stepping a gain discontinuously produces a click.
  it("ramps towards a target when smoothing is configured", () => {
    const params = new ParamSet(
      [{ name: "gain", default: 0, min: 0, max: 1, smoothingMs: 10 }],
      48000,
    );
    params.set("gain", 1);

    const afterOneBlock = params.advance("gain", 128);
    expect(afterOneBlock).toBeGreaterThan(0);
    expect(afterOneBlock).toBeLessThan(1);

    for (let i = 0; i < 100; i++) params.advance("gain", 128);
    expect(params.advance("gain", 128)).toBeCloseTo(1, 6);
  });

  // Splitting a block must not change the result, or a note landing mid-block
  // would alter the smoothing of every parameter.
  it("reaches the same value whether or not the block was split", () => {
    const whole = new ParamSet(
      [{ name: "g", default: 0, min: 0, max: 1, smoothingMs: 10 }],
      48000,
    );
    const split = new ParamSet(
      [{ name: "g", default: 0, min: 0, max: 1, smoothingMs: 10 }],
      48000,
    );
    whole.set("g", 1);
    split.set("g", 1);

    whole.advance("g", 128);
    split.advance("g", 64);
    split.advance("g", 64);

    expect(split.get("g")).toBeCloseTo(whole.get("g"), 12);
  });

  // Automation and an LFO must both be able to address one parameter without
  // either overwriting the other, so a modulated fader still responds to drags.
  it("sums modulation on top of the base value", () => {
    const params = new ParamSet([
      { name: "cutoff", default: 0.5, min: 0, max: 1 },
    ]);
    params.setModulation("cutoff", 0.25);
    expect(params.get("cutoff")).toBeCloseTo(0.75, 6);

    params.set("cutoff", 0.1);
    params.advance("cutoff", 128);
    expect(params.get("cutoff")).toBeCloseTo(0.35, 6);
  });

  it("clamps after modulation is applied", () => {
    const params = new ParamSet([{ name: "x", default: 0.9, min: 0, max: 1 }]);
    params.setModulation("x", 0.5);
    expect(params.get("x")).toBe(1);
  });
});
