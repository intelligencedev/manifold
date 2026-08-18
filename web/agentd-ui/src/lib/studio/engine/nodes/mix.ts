import type { NodeIO } from "../core/bus";
import type { EventQueue } from "../core/events";
import { ParamSet, type EngineNode, type RenderContext } from "../core/node";
import { PeakMeter, RMSMeter } from "../dsp/meter";
import { clampSample, dbToGain, panGains } from "../dsp/units";
import {
  audioPort,
  defineNode,
  numberParam,
  type NodeContext,
} from "./registry";

/**
 * A node that exposes metering, so the host can read levels without knowing
 * which node type it is holding.
 */
export interface Metered {
  readonly peakMeter: PeakMeter[];
  readonly rmsMeter: RMSMeter[];
}

export function isMetered(node: unknown): node is Metered {
  return (
    typeof node === "object" &&
    node !== null &&
    Array.isArray((node as Metered).peakMeter)
  );
}

/**
 * A mixer channel: fader, pan, mute, solo, metering.
 *
 * Gain is applied per sample from a smoothed parameter rather than once per
 * block, because a fader moved during playback would otherwise step at block
 * boundaries — 375 audible clicks a second while dragging.
 *
 * Metering happens *after* the fader, so the meter shows what is actually being
 * sent onward. A pre-fader meter is occasionally wanted, but showing it by
 * default makes a muted channel appear to be playing.
 */
class ChannelNode implements EngineNode, Metered {
  readonly peakMeter: PeakMeter[];
  readonly rmsMeter: RMSMeter[];
  private readonly params: ParamSet;

  /**
   * Solo is resolved by the host rather than here: a channel cannot know
   * whether any *other* channel is soloed, and that is what decides whether
   * this one should be silent.
   */
  private mutedBySolo = false;

  constructor(context: NodeContext) {
    this.peakMeter = [
      new PeakMeter(context.sampleRate),
      new PeakMeter(context.sampleRate),
    ];
    this.rmsMeter = [
      new RMSMeter(context.sampleRate),
      new RMSMeter(context.sampleRate),
    ];

    this.params = new ParamSet(
      [
        {
          name: "gain_db",
          default: numberParam(context.params, "gain_db", 0),
          min: -120,
          max: 12,
          smoothingMs: 15,
        },
        {
          name: "pan",
          default: numberParam(context.params, "pan", 0),
          min: -1,
          max: 1,
          smoothingMs: 15,
        },
        {
          name: "mute",
          default: numberParam(context.params, "mute", 0),
          min: 0,
          max: 1,
          // Short but non-zero: an instant mute clicks, and a long one feels
          // unresponsive.
          smoothingMs: 8,
        },
      ],
      context.sampleRate,
    );
  }

  setMutedBySolo(muted: boolean): void {
    this.mutedBySolo = muted;
  }

  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void {
    for (const event of events.params)
      this.params.set(event.param, event.value);

    const input = io.inputs[0];
    const output = io.outputs[0];

    const muted = this.params.target("mute") > 0.5 || this.mutedBySolo;
    // Muting is a gain change rather than a branch, so it ramps like any other
    // parameter instead of cutting mid-waveform.
    this.params.set("mute", muted ? 1 : 0);

    for (let i = 0; i < ctx.blockSize; i++) {
      // One sample at a time so a moving fader is a ramp, not a staircase.
      const db = this.params.advance("gain_db", 1);
      const pan = this.params.advance("pan", 1);
      const muteAmount = this.params.advance("mute", 1);

      const gain = dbToGain(db) * (1 - muteAmount);
      const { left, right } = panGains(pan);

      const l = input.channels[0][i] * gain * left;
      const r =
        input.channels[Math.min(1, input.channelCount - 1)][i] * gain * right;

      output.channels[0][i] = l;
      if (output.channelCount > 1) output.channels[1][i] = r;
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

const channelParams = [
  { name: "gain_db", default: 0, min: -120, max: 12, smoothingMs: 15 },
  { name: "pan", default: 0, min: -1, max: 1, smoothingMs: 15 },
  { name: "mute", default: 0, min: 0, max: 1, smoothingMs: 8 },
];

defineNode({
  manifest: {
    type: "mix.channel",
    title: "Channel",
    category: "mix",
    inputs: [audioPort("in")],
    outputs: [audioPort("out")],
    description: "A mixer channel strip: fader, pan, mute and metering.",
    params: channelParams,
  },
  create: (context) => new ChannelNode(context),
});

// A bus is a channel that happens to be fed by sends and other channels. Same
// processing, different role, so it shares the implementation rather than
// duplicating a strip that would then drift.
defineNode({
  manifest: {
    type: "mix.bus",
    title: "Bus",
    category: "mix",
    inputs: [audioPort("in")],
    outputs: [audioPort("out")],
    description: "A summing bus with its own fader and metering.",
    params: channelParams,
  },
  create: (context) => new ChannelNode(context),
});

/**
 * The master output.
 *
 * Identical to a channel except that it clamps: this is the last thing before
 * the audio device or the file, and a sample beyond full scale would wrap or
 * distort in the converter. Clamping here makes overs audible as clipping
 * rather than as the harsher artefacts of an integer wrap.
 */
class MasterNode implements EngineNode, Metered {
  readonly peakMeter: PeakMeter[];
  readonly rmsMeter: RMSMeter[];
  private readonly params: ParamSet;

  constructor(context: NodeContext) {
    this.peakMeter = [
      new PeakMeter(context.sampleRate),
      new PeakMeter(context.sampleRate),
    ];
    this.rmsMeter = [
      new RMSMeter(context.sampleRate),
      new RMSMeter(context.sampleRate),
    ];
    this.params = new ParamSet(
      [
        {
          name: "gain_db",
          default: numberParam(context.params, "gain_db", 0),
          min: -120,
          max: 12,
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
      const gain = dbToGain(this.params.advance("gain_db", 1));
      for (let c = 0; c < output.channelCount; c++) {
        const source = input.channels[Math.min(c, input.channelCount - 1)][i];
        output.channels[c][i] = clampSample(source * gain);
      }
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
    type: "mix.master",
    title: "Master",
    category: "mix",
    inputs: [audioPort("in")],
    outputs: [audioPort("out")],
    description: "The final output stage.",
    params: [
      { name: "gain_db", default: 0, min: -120, max: 12, smoothingMs: 15 },
    ],
  },
  create: (context) => new MasterNode(context),
});
