import type { NodeIO } from "../core/bus";
import type { EventQueue } from "../core/events";
import { ParamSet, type EngineNode, type RenderContext } from "../core/node";
import { ADSR } from "../dsp/envelope";
import { NoiseGenerator, Oscillator, type Waveform } from "../dsp/oscillator";
import { Random } from "../dsp/random";
import {
  audioPort,
  defineNode,
  eventPort,
  numberParam,
  stringParam,
  type NodeContext,
} from "./registry";

const WAVEFORMS: Waveform[] = ["sine", "saw", "square", "triangle"];

/**
 * A single free-running oscillator.
 *
 * Not an instrument: it ignores MIDI and simply produces a tone, which makes it
 * the simplest thing that can prove the whole chain works end to end. The
 * polyphonic instruments arrive in Phase 4.
 */
class OscillatorNode implements EngineNode {
  private readonly osc: Oscillator;
  private readonly params: ParamSet;
  private waveform: Waveform;

  constructor(context: NodeContext) {
    this.osc = new Oscillator(context.sampleRate);
    this.waveform = WAVEFORMS.includes(
      stringParam(context.params, "waveform", "sine") as Waveform,
    )
      ? (stringParam(context.params, "waveform", "sine") as Waveform)
      : "sine";

    this.params = new ParamSet(
      [
        // Smoothed: stepping a frequency produces an audible jump, and a
        // sweeping oscillator is the normal case rather than the exception.
        {
          name: "frequency",
          default: numberParam(context.params, "frequency", 440),
          min: 0,
          max: 20000,
          smoothingMs: 5,
        },
        {
          name: "gain",
          default: numberParam(context.params, "gain", 0.5),
          min: 0,
          max: 1,
          smoothingMs: 10,
        },
      ],
      context.sampleRate,
    );
  }

  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void {
    for (const event of events.params)
      this.params.set(event.param, event.value);

    const frequency = this.params.advance("frequency", ctx.blockSize);
    const gain = this.params.advance("gain", ctx.blockSize);
    const output = io.outputs[0];

    for (let i = 0; i < ctx.blockSize; i++) {
      const sample = this.osc.next(frequency, this.waveform) * gain;
      for (let c = 0; c < output.channelCount; c++)
        output.channels[c][i] = sample;
    }
  }

  reset(): void {
    this.osc.reset();
  }
}

defineNode({
  manifest: {
    type: "gen.oscillator",
    title: "Oscillator",
    category: "gen",
    inputs: [],
    outputs: [audioPort("out")],
    description: "A band-limited tone source.",
    params: [
      { name: "frequency", default: 440, min: 0, max: 20000, smoothingMs: 5 },
      { name: "gain", default: 0.5, min: 0, max: 1, smoothingMs: 10 },
    ],
    // Declared, because the node has always read it. Undeclared, the inspector
    // could not offer a waveform at all — a "manifest-driven" panel with a
    // hardcoded exception for the one node that needed one.
    options: [
      {
        name: "waveform",
        default: "sine",
        choices: [
          { value: "sine", label: "Sine" },
          { value: "saw", label: "Saw" },
          { value: "square", label: "Square" },
          { value: "triangle", label: "Triangle" },
        ],
      },
    ],
  },
  create: (context) => new OscillatorNode(context),
});

/** White noise, seeded so a render reproduces exactly. */
class NoiseNode implements EngineNode {
  private readonly noise: NoiseGenerator;
  private readonly params: ParamSet;
  private readonly seed: number;

  constructor(context: NodeContext) {
    this.seed = context.seed;
    this.noise = new NoiseGenerator(new Random(context.seed));
    this.params = new ParamSet(
      [
        {
          name: "gain",
          default: numberParam(context.params, "gain", 0.5),
          min: 0,
          max: 1,
          smoothingMs: 10,
        },
      ],
      context.sampleRate,
    );
  }

  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void {
    for (const event of events.params)
      this.params.set(event.param, event.value);

    const gain = this.params.advance("gain", ctx.blockSize);
    const output = io.outputs[0];

    for (let i = 0; i < ctx.blockSize; i++) {
      // Independent samples per channel: identical noise in both would be a
      // mono signal sitting dead centre rather than the wide field expected.
      for (let c = 0; c < output.channelCount; c++) {
        output.channels[c][i] = this.noise.next() * gain;
      }
    }
  }

  reset(): void {
    // Back to the same sequence, so a seek re-renders identically.
    this.noise.reset(this.seed);
  }
}

defineNode({
  manifest: {
    type: "gen.noise",
    title: "Noise",
    category: "gen",
    inputs: [],
    outputs: [audioPort("out")],
    description: "Seeded white noise.",
    params: [{ name: "gain", default: 0.5, min: 0, max: 1, smoothingMs: 10 }],
  },
  create: (context) => new NoiseNode(context),
});

/**
 * The metronome click.
 *
 * A short enveloped sine rather than a sample, so it needs no asset and is
 * audible against a dense mix. Accented downbeats are a fifth higher and
 * slightly louder, which is what makes a count-in legible without counting.
 */
class ClickNode implements EngineNode {
  private readonly osc: Oscillator;
  private readonly envelope: ADSR;
  private readonly params: ParamSet;
  private frequency = 1000;

  constructor(context: NodeContext) {
    this.osc = new Oscillator(context.sampleRate);
    this.envelope = new ADSR(context.sampleRate, {
      attackMs: 1,
      decayMs: 30,
      sustain: 0,
      releaseMs: 10,
    });
    this.params = new ParamSet(
      [
        {
          name: "gain",
          default: numberParam(context.params, "gain", 0.4),
          min: 0,
          max: 1,
        },
        {
          name: "frequency",
          default: numberParam(context.params, "frequency", 1000),
          min: 100,
          max: 8000,
        },
      ],
      context.sampleRate,
    );
  }

  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void {
    const output = io.outputs[0];
    const gain = this.params.get("gain");
    const base = this.params.get("frequency");

    // Events arrive with sample offsets; a click is triggered by a note-on
    // whose pitch encodes the accent.
    let nextEvent = 0;
    const midi = events.midi;

    for (let i = 0; i < ctx.blockSize; i++) {
      while (nextEvent < midi.length && midi[nextEvent].frame === i) {
        const event = midi[nextEvent];
        if (event.kind === "note_on") {
          // A downbeat is sent as a higher note; a perfect fifth above reads as
          // an accent rather than as a different instrument.
          this.frequency = event.a >= 72 ? base * 1.5 : base;
          this.osc.reset();
          this.envelope.gateOn();
        }
        nextEvent++;
      }

      const level = this.envelope.next();
      const sample = this.envelope.active
        ? this.osc.next(this.frequency, "sine") * level * gain
        : 0;
      for (let c = 0; c < output.channelCount; c++)
        output.channels[c][i] = sample;
    }
  }

  reset(): void {
    this.envelope.reset();
    this.osc.reset();
  }
}

defineNode({
  manifest: {
    type: "gen.click",
    title: "Metronome",
    category: "gen",
    // Declared rather than implied: this node is driven entirely by note
    // events, and a palette that showed it with no inputs would suggest it
    // makes sound on its own.
    inputs: [eventPort("notes", "Note events; pitch >= 72 accents")],
    outputs: [audioPort("out")],
    description: "The metronome click, triggered by note events.",
    params: [
      { name: "gain", default: 0.4, min: 0, max: 1 },
      { name: "frequency", default: 1000, min: 100, max: 8000 },
    ],
  },
  create: (context) => new ClickNode(context),
});
