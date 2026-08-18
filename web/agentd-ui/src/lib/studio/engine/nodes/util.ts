import type { NodeIO } from "../core/bus";
import type { EventQueue } from "../core/events";
import { ParamSet, type EngineNode, type RenderContext } from "../core/node";
import { PeakMeter, RMSMeter } from "../dsp/meter";
import { dbToGain, panGains } from "../dsp/units";
import { isMetered, type Metered } from "./mix";
import {
  audioPort,
  defineNode,
  numberParam,
  type NodeContext,
} from "./registry";

/** A plain gain stage. */
class GainNode implements EngineNode {
  private readonly params: ParamSet;

  constructor(context: NodeContext) {
    this.params = new ParamSet(
      [
        {
          name: "gain_db",
          default: numberParam(context.params, "gain_db", 0),
          min: -120,
          max: 24,
          smoothingMs: 15,
        },
      ],
      context.sampleRate,
    );
  }

  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void {
    for (const event of events.params)
      this.params.set(event.param, event.value);

    const input = io.inputs[0];
    const output = io.outputs[0];
    for (let i = 0; i < ctx.blockSize; i++) {
      // Per sample so a moving fader is a ramp rather than a staircase; a block
      // step while dragging is 375 audible clicks a second.
      const gain = dbToGain(this.params.advance("gain_db", 1));
      for (let c = 0; c < output.channelCount; c++) {
        output.channels[c][i] =
          input.channels[Math.min(c, input.channelCount - 1)][i] * gain;
      }
    }
  }
}

defineNode({
  manifest: {
    type: "util.gain",
    title: "Gain",
    category: "util",
    inputs: [audioPort("in")],
    outputs: [audioPort("out")],
    description: "Scales a signal.",
    params: [
      { name: "gain_db", default: 0, min: -120, max: 24, smoothingMs: 15 },
    ],
  },
  create: (context) => new GainNode(context),
});

/** Equal-power panning. */
class PanNode implements EngineNode {
  private readonly params: ParamSet;

  constructor(context: NodeContext) {
    this.params = new ParamSet(
      [
        {
          name: "pan",
          default: numberParam(context.params, "pan", 0),
          min: -1,
          max: 1,
          smoothingMs: 15,
        },
      ],
      context.sampleRate,
    );
  }

  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void {
    for (const event of events.params)
      this.params.set(event.param, event.value);

    const input = io.inputs[0];
    const output = io.outputs[0];
    for (let i = 0; i < ctx.blockSize; i++) {
      const { left, right } = panGains(this.params.advance("pan", 1));
      const l = input.channels[0][i];
      const r = input.channels[Math.min(1, input.channelCount - 1)][i];
      output.channels[0][i] = l * left;
      if (output.channelCount > 1) output.channels[1][i] = r * right;
    }
  }
}

defineNode({
  manifest: {
    type: "util.pan",
    title: "Pan",
    category: "util",
    inputs: [audioPort("in")],
    outputs: [audioPort("out")],
    description: "Positions a signal in the stereo field.",
    params: [{ name: "pan", default: 0, min: -1, max: 1, smoothingMs: 15 }],
  },
  create: (context) => new PanNode(context),
});

/**
 * A metering tap.
 *
 * Passes its input through untouched and measures it, so a meter can be
 * inserted anywhere without altering the signal — which is what makes it useful
 * for diagnosing a chain rather than only for watching the output.
 */
class MeterNode implements EngineNode, Metered {
  readonly peakMeter: PeakMeter[];
  readonly rmsMeter: RMSMeter[];

  constructor(context: NodeContext) {
    this.peakMeter = [
      new PeakMeter(context.sampleRate),
      new PeakMeter(context.sampleRate),
    ];
    this.rmsMeter = [
      new RMSMeter(context.sampleRate),
      new RMSMeter(context.sampleRate),
    ];
  }

  process(ctx: RenderContext, io: NodeIO): void {
    const input = io.inputs[0];
    const output = io.outputs[0];
    for (let c = 0; c < output.channelCount; c++) {
      const source = input.channels[Math.min(c, input.channelCount - 1)];
      output.channels[c].set(source.subarray(0, ctx.blockSize));
    }
    for (let c = 0; c < Math.min(2, output.channelCount); c++) {
      this.peakMeter[c].process(output.channels[c]);
      this.rmsMeter[c].process(output.channels[c]);
    }
  }

  reset(): void {
    for (const meter of this.peakMeter) meter.reset();
    for (const meter of this.rmsMeter) meter.reset();
  }
}

defineNode({
  manifest: {
    type: "util.meter",
    title: "Meter",
    category: "util",
    inputs: [audioPort("in")],
    outputs: [audioPort("out")],
    description: "Measures a signal without altering it.",
    params: [],
  },
  create: (context) => new MeterNode(context),
});

/**
 * A one-block delay that lets a cycle exist.
 *
 * Feedback is impossible in a strictly ordered graph, so this node emits what it
 * was given last block. One block is the smallest delay that makes a cycle
 * orderable, and at 128 frames it is 2.7 ms — short enough to sit inside a
 * delay or reverb feedback path without being heard as a separate echo.
 */
class FeedbackNode implements EngineNode {
  private readonly buffer: Float32Array[] = [
    new Float32Array(0),
    new Float32Array(0),
  ];

  process(ctx: RenderContext, io: NodeIO): void {
    const input = io.inputs[0];
    const output = io.outputs[0];

    for (let c = 0; c < output.channelCount; c++) {
      if (this.buffer[c].length !== ctx.blockSize) {
        // Only when the block size changes, which happens at compile time
        // rather than mid-render.
        this.buffer[c] = new Float32Array(ctx.blockSize);
      }
      // Emit last block's input, then keep this block's for next time.
      output.channels[c].set(this.buffer[c].subarray(0, ctx.blockSize));
      this.buffer[c].set(
        input.channels[Math.min(c, input.channelCount - 1)].subarray(
          0,
          ctx.blockSize,
        ),
      );
    }
  }

  reset(): void {
    for (const channel of this.buffer) channel.fill(0);
  }
}

defineNode({
  manifest: {
    type: "util.feedback",
    title: "Feedback",
    category: "util",
    inputs: [audioPort("in")],
    outputs: [audioPort("out")],
    breaksCycle: true,
    description: "Delays by one block so a cycle can exist.",
    params: [],
  },
  create: () => new FeedbackNode(),
});

export { isMetered };
export type { Metered };
