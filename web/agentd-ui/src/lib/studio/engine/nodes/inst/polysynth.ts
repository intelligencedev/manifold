import type { NodeIO } from "../../core/bus";
import type { EventQueue } from "../../core/events";
import { ParamSet, type EngineNode, type RenderContext } from "../../core/node";
import { ADSR } from "../../dsp/envelope";
import { StateVariableFilter } from "../../dsp/filter";
import { Oscillator, type Waveform } from "../../dsp/oscillator";
import { Random } from "../../dsp/random";
import {
  audioPort,
  defineNode,
  eventPort,
  numberParam,
  stringParam,
  type NodeContext,
} from "../registry";
import { allocate, emptyPool, findHeld, type VoiceSlot } from "./voices";

/**
 * A subtractive polyphonic synthesiser.
 *
 * Two detuned oscillators into a state-variable filter, with an envelope on
 * each. Enough to be a usable instrument and small enough that every part of it
 * can be reasoned about — which matters more than features here, because this
 * is the first node whose output depends on a *history* of events rather than
 * on its parameters alone, and that history has to reproduce exactly.
 */

/**
 * Voices in the pool.
 *
 * Sixteen because it is enough for two hands plus sustain, and because voices
 * are cheap only until they are not: every one runs two oscillators and a
 * filter per sample whether or not it is sounding. Idle voices are skipped, so
 * the cost is what is actually being played.
 */
const VOICE_COUNT = 16;

/** Semitones of pitch bend at full deflection. */
const BEND_SEMITONES = 2;

const CC_MODULATION = 1;
const CC_SUSTAIN = 64;

interface Voice {
  slot: VoiceSlot;
  oscA: Oscillator;
  oscB: Oscillator;
  amp: ADSR;
  filterEnv: ADSR;
  filter: StateVariableFilter;
  velocity: number;
  /** Set while a key is down but the sustain pedal is holding the note. */
  sustained: boolean;
}

class PolysynthNode implements EngineNode {
  readonly params: ParamSet;

  private readonly voices: Voice[] = [];
  private readonly pool: VoiceSlot[];
  private readonly waveform: Waveform;
  private readonly subWaveform: Waveform;

  private bend = 0;
  private modulation = 0;
  private pressure = 0;
  private sustainPedal = false;
  /** Monotonic note counter; see VoiceSlot.age. */
  private age = 0;

  constructor(context: NodeContext) {
    this.waveform = normalizeWave(
      stringParam(context.params, "waveform", "saw"),
    );
    this.subWaveform = normalizeWave(
      stringParam(context.params, "sub_waveform", "saw"),
    );

    this.params = new ParamSet(
      [
        {
          name: "gain",
          default: numberParam(context.params, "gain", 0.25),
          min: 0,
          max: 1,
          smoothingMs: 10,
        },
        {
          name: "cutoff",
          default: numberParam(context.params, "cutoff", 4000),
          min: 20,
          max: 20000,
          curve: "exponential",
          smoothingMs: 12,
        },
        {
          name: "resonance",
          default: numberParam(context.params, "resonance", 0.3),
          min: 0,
          max: 0.95,
          smoothingMs: 12,
        },
        {
          name: "attack",
          default: numberParam(context.params, "attack", 5),
          min: 0.5,
          max: 4000,
          curve: "exponential",
        },
        {
          name: "decay",
          default: numberParam(context.params, "decay", 200),
          min: 1,
          max: 8000,
          curve: "exponential",
        },
        {
          name: "sustain",
          default: numberParam(context.params, "sustain", 0.7),
          min: 0,
          max: 1,
        },
        {
          name: "release",
          default: numberParam(context.params, "release", 300),
          min: 1,
          max: 8000,
          curve: "exponential",
        },
        {
          name: "filter_env",
          default: numberParam(context.params, "filter_env", 0.4),
          min: -1,
          max: 1,
          smoothingMs: 12,
        },
        {
          name: "detune",
          default: numberParam(context.params, "detune", 8),
          min: 0,
          max: 50,
          smoothingMs: 20,
        },
        {
          name: "mod_depth",
          default: numberParam(context.params, "mod_depth", 0.5),
          min: 0,
          max: 1,
          smoothingMs: 20,
        },
      ],
      context.sampleRate,
    );

    this.pool = emptyPool(VOICE_COUNT);
    // Seeded from the node id, so two synths in one project have different
    // per-voice drift and the same synth reproduces exactly.
    const random = new Random(context.seed);
    for (const slot of this.pool) {
      const voice: Voice = {
        slot,
        oscA: new Oscillator(context.sampleRate),
        oscB: new Oscillator(context.sampleRate),
        amp: new ADSR(context.sampleRate),
        filterEnv: new ADSR(context.sampleRate),
        filter: new StateVariableFilter(context.sampleRate),
        velocity: 0,
        sustained: false,
      };
      // Staggered start phases, so sixteen voices on the same note do not all
      // begin at zero and sum into a click four times the height of one voice.
      voice.oscA.reset(random.nextFloat());
      voice.oscB.reset(random.nextFloat());
      this.voices.push(voice);
    }
  }

  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void {
    const output = io.outputs[0];
    let nextEvent = 0;
    const midi = events.midi;

    for (const event of events.params) {
      this.params.set(event.param, event.value);
    }

    const gain = this.params.get("gain");
    const cutoff = this.params.get("cutoff");
    const resonance = this.params.get("resonance");
    const filterEnvAmount = this.params.get("filter_env");
    const detuneCents = this.params.get("detune");
    const modDepth = this.params.get("mod_depth");

    const envelope = {
      attackMs: this.params.get("attack"),
      decayMs: this.params.get("decay"),
      sustain: this.params.get("sustain"),
      releaseMs: this.params.get("release"),
    };
    for (const voice of this.voices) {
      voice.amp.set(envelope);
      voice.filterEnv.set(envelope);
    }

    for (let i = 0; i < ctx.blockSize; i++) {
      while (nextEvent < midi.length && midi[nextEvent].frame === i) {
        this.handle(midi[nextEvent]);
        nextEvent++;
      }

      let sample = 0;
      for (const voice of this.voices) {
        // Skipped rather than rendered and multiplied by zero: an idle voice
        // costs two oscillators and a filter per sample, and sixteen of them is
        // most of the budget for silence.
        if (voice.slot.state === "free") continue;

        const level = voice.amp.next();
        if (!voice.amp.active) {
          this.retire(voice);
          continue;
        }

        // Modulation and aftertouch both open the filter, which is what a
        // player expects from a mod wheel and from leaning into a key.
        const envValue = voice.filterEnv.next();
        const openBy =
          filterEnvAmount * envValue +
          modDepth * this.modulation +
          modDepth * this.pressure;
        const frequency = clamp(
          cutoff * Math.pow(2, openBy * 4),
          20,
          Math.min(20000, ctx.sampleRate * 0.45),
        );
        voice.filter.set(frequency, resonance);

        const pitch = midiToHz(voice.slot.note + this.bend * BEND_SEMITONES);
        const spread = Math.pow(2, detuneCents / 1200);
        const raw =
          voice.oscA.next(pitch, this.waveform) * 0.5 +
          voice.oscB.next(pitch * spread, this.subWaveform) * 0.5;

        sample += voice.filter.lowpass(raw) * level * voice.velocity;
      }

      const value = sample * gain;
      for (let c = 0; c < output.channelCount; c++) {
        output.channels[c][i] = value;
      }
    }

    // Events past the end of the block would be lost; there are none, because
    // the engine splits blocks at event boundaries, but a stray one must not
    // silently vanish either.
    while (nextEvent < midi.length) {
      this.handle(midi[nextEvent]);
      nextEvent++;
    }
  }

  private handle(event: { kind: string; a: number; b: number }): void {
    switch (event.kind) {
      case "note_on": {
        const slot = allocate(this.pool, event.a);
        const voice = this.voices[slot.index];
        // Reset before reuse: a stolen voice carries the previous note's filter
        // state, which rings audibly on the new one.
        voice.filter.reset();
        voice.velocity = Math.max(1, event.b) / 127;
        voice.sustained = false;
        slot.note = event.a;
        slot.state = "held";
        slot.age = this.age++;
        voice.amp.gateOn();
        voice.filterEnv.gateOn();
        break;
      }

      case "note_off": {
        for (const slot of findHeld(this.pool, event.a)) {
          const voice = this.voices[slot.index];
          if (this.sustainPedal) {
            // The key is up but the pedal holds the note. Marked rather than
            // released, so lifting the pedal releases exactly the notes whose
            // keys were let go while it was down.
            voice.sustained = true;
            continue;
          }
          this.release(voice);
        }
        break;
      }

      case "control_change":
        if (event.a === CC_SUSTAIN) {
          const down = event.b >= 64;
          this.sustainPedal = down;
          if (!down) {
            for (const voice of this.voices) {
              if (voice.sustained) this.release(voice);
            }
          }
        } else if (event.a === CC_MODULATION) {
          this.modulation = event.b / 127;
        }
        break;

      case "pitch_bend":
        // Already -1..1 by the time it reaches the engine.
        this.bend = event.a;
        break;

      case "aftertouch":
        this.pressure = event.b / 127;
        break;

      case "all_notes_off":
        for (const voice of this.voices) {
          if (voice.slot.state !== "free") this.release(voice);
        }
        this.sustainPedal = false;
        break;
    }
  }

  private release(voice: Voice): void {
    voice.sustained = false;
    voice.slot.state = "released";
    voice.amp.gateOff();
    voice.filterEnv.gateOff();
  }

  private retire(voice: Voice): void {
    voice.slot.state = "free";
    voice.slot.note = -1;
    voice.sustained = false;
  }

  reset(): void {
    for (const voice of this.voices) {
      voice.amp.reset();
      voice.filterEnv.reset();
      voice.filter.reset();
      this.retire(voice);
    }
    this.bend = 0;
    this.modulation = 0;
    this.pressure = 0;
    this.sustainPedal = false;
    this.age = 0;
  }

  /** Voices currently sounding, for tests and for a UI indicator. */
  get activeVoices(): number {
    return this.pool.filter((slot) => slot.state !== "free").length;
  }
}

function midiToHz(note: number): number {
  return 440 * Math.pow(2, (note - 69) / 12);
}

function clamp(value: number, min: number, max: number): number {
  return value < min ? min : value > max ? max : value;
}

function normalizeWave(value: string): Waveform {
  return value === "sine" || value === "square" || value === "triangle"
    ? value
    : "saw";
}

const WAVE_CHOICES = [
  { value: "saw", label: "Saw" },
  { value: "square", label: "Square" },
  { value: "triangle", label: "Triangle" },
  { value: "sine", label: "Sine" },
];

defineNode({
  manifest: {
    type: "inst.polysynth",
    title: "Polysynth",
    category: "inst",
    inputs: [eventPort("notes", "Notes, pedal, bend and aftertouch")],
    outputs: [audioPort("out")],
    description: "A sixteen-voice subtractive synthesiser.",
    params: [
      { name: "gain", default: 0.25, min: 0, max: 1, smoothingMs: 10 },
      {
        name: "cutoff",
        default: 4000,
        min: 20,
        max: 20000,
        curve: "exponential",
        smoothingMs: 12,
      },
      { name: "resonance", default: 0.3, min: 0, max: 0.95, smoothingMs: 12 },
      { name: "attack", default: 5, min: 0.5, max: 4000, curve: "exponential" },
      { name: "decay", default: 200, min: 1, max: 8000, curve: "exponential" },
      { name: "sustain", default: 0.7, min: 0, max: 1 },
      {
        name: "release",
        default: 300,
        min: 1,
        max: 8000,
        curve: "exponential",
      },
      { name: "filter_env", default: 0.4, min: -1, max: 1, smoothingMs: 12 },
      { name: "detune", default: 8, min: 0, max: 50, smoothingMs: 20 },
      { name: "mod_depth", default: 0.5, min: 0, max: 1, smoothingMs: 20 },
    ],
    options: [
      { name: "waveform", default: "saw", choices: WAVE_CHOICES },
      { name: "sub_waveform", default: "saw", choices: WAVE_CHOICES },
    ],
  },
  create: (context) => new PolysynthNode(context),
});

export { PolysynthNode };
