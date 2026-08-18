import type { NodeIO } from "../core/bus";
import type { EventQueue } from "../core/events";
import { ParamSet, type EngineNode, type RenderContext } from "../core/node";
import {
  controlPort,
  defineNode,
  numberParam,
  stringParam,
  type NodeContext,
} from "./registry";

/**
 * A low-frequency oscillator, for modulating parameters.
 *
 * Its own generator rather than the audio oscillator, for two reasons. The
 * audio one is band-limited — PolyBLEP corrects the discontinuities that cause
 * aliasing — and at 2 Hz that correction is wasted work smoothing edges nobody
 * can hear as aliasing. And an LFO wants shapes an audio oscillator does not:
 * a ramp that resets on a note, a sample-and-hold.
 *
 * Output is bipolar, -1..1, which is what makes the engine's depth arithmetic
 * mean "sweeps the parameter end to end at full amount". A unipolar shape is
 * the `offset` parameter's job.
 */
class LfoNode implements EngineNode {
  readonly params: ParamSet;
  private readonly shape: LfoShape;
  private phase = 0;

  constructor(context: NodeContext) {
    this.shape = normalizeShape(stringParam(context.params, "shape", "sine"));
    this.params = new ParamSet(
      [
        {
          name: "rate",
          default: numberParam(context.params, "rate", 2),
          min: 0.01,
          max: 40,
          curve: "exponential",
        },
        {
          name: "depth",
          default: numberParam(context.params, "depth", 1),
          min: 0,
          max: 1,
          smoothingMs: 20,
        },
        {
          name: "offset",
          default: numberParam(context.params, "offset", 0),
          min: -1,
          max: 1,
          smoothingMs: 20,
        },
      ],
      context.sampleRate,
    );
  }

  process(ctx: RenderContext, io: NodeIO): void {
    const output = io.outputs[0];
    const rate = this.params.get("rate");
    const depth = this.params.get("depth");
    const offset = this.params.get("offset");
    const increment = rate / ctx.sampleRate;

    for (let i = 0; i < ctx.blockSize; i++) {
      const value = shapeAt(this.shape, this.phase) * depth + offset;
      // Written to every channel, though a control buffer is mono today: a
      // node reading channel 1 of a control source should not find silence.
      for (let c = 0; c < output.channelCount; c++) {
        output.channels[c][i] = value;
      }
      this.phase += increment;
      // Wrapped rather than left to grow: after an hour at 48 kHz the
      // accumulator would be large enough that adding a small increment stops
      // changing it, and the LFO would silently stall.
      if (this.phase >= 1) this.phase -= 1;
    }
  }

  reset(): void {
    this.phase = 0;
  }
}

type LfoShape = "sine" | "triangle" | "saw" | "square";

function normalizeShape(value: string): LfoShape {
  return value === "triangle" || value === "saw" || value === "square"
    ? value
    : "sine";
}

/** One cycle, phase 0..1, output -1..1. */
function shapeAt(shape: LfoShape, phase: number): number {
  switch (shape) {
    case "sine":
      return Math.sin(phase * Math.PI * 2);
    case "triangle":
      return 4 * Math.abs(phase - 0.5) - 1;
    case "saw":
      return phase * 2 - 1;
    case "square":
      // No band-limiting: a square LFO is meant to step, and PolyBLEP would
      // round the very edge that makes it useful.
      return phase < 0.5 ? 1 : -1;
  }
}

defineNode({
  manifest: {
    type: "mod.lfo",
    title: "LFO",
    category: "mod",
    inputs: [],
    outputs: [controlPort("out", "Bipolar -1..1 modulation signal")],
    description: "A low-frequency oscillator for modulating parameters.",
    params: [
      { name: "rate", default: 2, min: 0.01, max: 40, curve: "exponential" },
      { name: "depth", default: 1, min: 0, max: 1, smoothingMs: 20 },
      { name: "offset", default: 0, min: -1, max: 1, smoothingMs: 20 },
    ],
    options: [
      {
        name: "shape",
        default: "sine",
        choices: [
          { value: "sine", label: "Sine" },
          { value: "triangle", label: "Triangle" },
          { value: "saw", label: "Saw" },
          { value: "square", label: "Square" },
        ],
      },
    ],
  },
  create: (context) => new LfoNode(context),
});
