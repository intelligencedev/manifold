import { describe, expect, it } from "vitest";

import { ADSR } from "@/lib/studio/engine/dsp/envelope";
import {
  Biquad,
  OnePole,
  StateVariableFilter,
} from "@/lib/studio/engine/dsp/filter";
import { PeakMeter, RMSMeter } from "@/lib/studio/engine/dsp/meter";
import {
  NoiseGenerator,
  Oscillator,
  type Waveform,
} from "@/lib/studio/engine/dsp/oscillator";
import { Random } from "@/lib/studio/engine/dsp/random";
import {
  dbToGain,
  gainToDb,
  midiToFrequency,
  panGains,
} from "@/lib/studio/engine/dsp/units";

const SR = 48000;

/** Renders n samples of an oscillator into an array. */
function render(osc: Oscillator, frequency: number, wave: Waveform, n: number) {
  const out = new Float32Array(n);
  for (let i = 0; i < n; i++) out[i] = osc.next(frequency, wave);
  return out;
}

describe("random", () => {
  // Math.random anywhere in the engine would make an offline bounce differ from
  // what was heard, and a golden file meaningless.
  it("produces the same sequence for the same seed", () => {
    const a = new Random(12345);
    const b = new Random(12345);
    for (let i = 0; i < 1000; i++) {
      expect(a.nextFloat()).toBe(b.nextFloat());
    }
  });

  it("produces different sequences for different seeds", () => {
    const a = new Random(1);
    const b = new Random(2);
    const first = Array.from({ length: 50 }, () => a.nextFloat());
    const second = Array.from({ length: 50 }, () => b.nextFloat());
    expect(first).not.toEqual(second);
  });

  // A small seed must not produce a long run of near-zero output, which is why
  // the state is expanded before use.
  it("is well distributed even from a tiny seed", () => {
    const random = new Random(1);
    const values = Array.from({ length: 4000 }, () => random.nextFloat());
    const mean = values.reduce((a, b) => a + b, 0) / values.length;
    expect(mean).toBeGreaterThan(0.45);
    expect(mean).toBeLessThan(0.55);
    expect(Math.min(...values)).toBeLessThan(0.05);
    expect(Math.max(...values)).toBeGreaterThan(0.95);
  });

  it("stays inside its declared ranges", () => {
    const random = new Random(7);
    for (let i = 0; i < 2000; i++) {
      const unit = random.nextFloat();
      expect(unit).toBeGreaterThanOrEqual(0);
      expect(unit).toBeLessThan(1);
      const bipolar = random.nextBipolar();
      expect(bipolar).toBeGreaterThanOrEqual(-1);
      expect(bipolar).toBeLessThan(1);
    }
  });

  it("returns to a known state when reseeded", () => {
    const random = new Random(99);
    const first = Array.from({ length: 10 }, () => random.nextFloat());
    random.reseed(99);
    expect(Array.from({ length: 10 }, () => random.nextFloat())).toEqual(first);
  });
});

describe("units", () => {
  it("round-trips decibels and gain", () => {
    for (const db of [-60, -24, -6, -3, 0, 6]) {
      expect(gainToDb(dbToGain(db))).toBeCloseTo(db, 6);
    }
  });

  it("maps the reference points", () => {
    expect(dbToGain(0)).toBe(1);
    expect(dbToGain(-6)).toBeCloseTo(0.5012, 3);
    expect(gainToDb(1)).toBe(0);
  });

  // A residual 1e-7 would still excite a filter and keep a "silent" track from
  // ever being skipped.
  it("makes a fader at minimum produce true silence", () => {
    expect(dbToGain(-120)).toBe(0);
    expect(dbToGain(-300)).toBe(0);
  });

  it("floors rather than returning negative infinity", () => {
    expect(gainToDb(0)).toBe(-120);
    expect(Number.isFinite(gainToDb(0))).toBe(true);
  });

  // Equal power, not equal amplitude: a linear pan sounds like it dips in the
  // middle.
  it("pans with constant power", () => {
    for (const position of [-1, -0.5, 0, 0.25, 1]) {
      const { left, right } = panGains(position);
      expect(left * left + right * right).toBeCloseTo(1, 6);
    }
  });

  it("pans centre to equal gains and the extremes to one side", () => {
    const centre = panGains(0);
    expect(centre.left).toBeCloseTo(centre.right, 6);
    expect(centre.left).toBeCloseTo(Math.SQRT1_2, 6);

    expect(panGains(-1).left).toBeCloseTo(1, 6);
    expect(panGains(-1).right).toBeCloseTo(0, 6);
    expect(panGains(1).right).toBeCloseTo(1, 6);
  });

  it("converts MIDI notes to frequencies", () => {
    expect(midiToFrequency(69)).toBeCloseTo(440, 6);
    expect(midiToFrequency(81)).toBeCloseTo(880, 6);
    expect(midiToFrequency(57)).toBeCloseTo(220, 6);
  });
});

describe("oscillator", () => {
  it("produces a sine of the right amplitude and mean", () => {
    const osc = new Oscillator(SR);
    const out = render(osc, 440, "sine", SR);

    expect(Math.max(...out)).toBeCloseTo(1, 2);
    expect(Math.min(...out)).toBeCloseTo(-1, 2);
    // A sine has no DC component.
    const mean = out.reduce((a, b) => a + b, 0) / out.length;
    expect(Math.abs(mean)).toBeLessThan(0.01);
  });

  it("completes the expected number of cycles", () => {
    const osc = new Oscillator(SR);
    const out = render(osc, 100, "sine", SR);

    // Count upward zero crossings over one second at 100 Hz. The count is
    // exact to within one, because whether the final crossing falls inside the
    // window depends on where the window ends relative to the phase.
    let crossings = 0;
    for (let i = 1; i < out.length; i++) {
      if (out[i - 1] < 0 && out[i] >= 0) crossings++;
    }
    expect(Math.abs(crossings - 100)).toBeLessThanOrEqual(1);
  });

  it("stays within range for every waveform", () => {
    for (const wave of ["sine", "saw", "square", "triangle"] as Waveform[]) {
      const out = render(new Oscillator(SR), 220, wave, SR);
      const peak = Math.max(...Array.from(out, Math.abs));
      expect(peak, `${wave} peak`).toBeGreaterThan(0.3);
      expect(peak, `${wave} peak`).toBeLessThan(1.6);
    }
  });

  // The naive saw's aliasing folds back below Nyquist and is heard as a
  // metallic buzz that shifts downwards as you play upwards. PolyBLEP removes
  // most of it, which shows up as much less energy above Nyquist/2 for a high
  // note whose harmonics would otherwise fold.
  it("suppresses aliasing on a high saw", () => {
    const osc = new Oscillator(SR);
    const corrected = render(osc, 8000, "saw", 4096);

    // A naive saw for comparison.
    const naive = new Float32Array(4096);
    let phase = 0;
    for (let i = 0; i < naive.length; i++) {
      naive[i] = 2 * phase - 1;
      phase += 8000 / SR;
      while (phase >= 1) phase -= 1;
    }

    // Aliasing manifests as sample-to-sample discontinuity beyond what the
    // fundamental requires; comparing total variation is a cheap proxy for
    // high-frequency energy without needing an FFT.
    const variation = (data: Float32Array) => {
      let total = 0;
      for (let i = 1; i < data.length; i++)
        total += Math.abs(data[i] - data[i - 1]);
      return total;
    };

    expect(variation(corrected)).toBeLessThan(variation(naive));
  });

  it("goes silent rather than aliasing above Nyquist", () => {
    const osc = new Oscillator(SR);
    // A note that cannot be represented would otherwise sound as a different,
    // lower pitch.
    const out = render(osc, SR, "saw", 512);
    expect(Math.max(...Array.from(out, Math.abs))).toBe(0);
  });

  it("restarts from a known phase", () => {
    const osc = new Oscillator(SR);
    render(osc, 440, "sine", 100);
    osc.reset();
    expect(osc.currentPhase).toBe(0);
    expect(osc.next(440, "sine")).toBeCloseTo(0, 6);
  });

  it("produces deterministic noise", () => {
    const a = new NoiseGenerator(new Random(42));
    const b = new NoiseGenerator(new Random(42));
    for (let i = 0; i < 500; i++) expect(a.next()).toBe(b.next());
  });
});

describe("biquad", () => {
  it("passes the band and rejects above the cutoff", () => {
    const filter = new Biquad(SR);
    filter.set("lowpass", 1000);

    expect(filter.magnitudeAt(100)).toBeCloseTo(1, 1);
    // -3 dB at the cutoff is the definition of the corner frequency.
    expect(gainToDb(filter.magnitudeAt(1000))).toBeCloseTo(-3, 0);
    // Two poles give 12 dB per octave, so three octaves up is about -36 dB.
    expect(gainToDb(filter.magnitudeAt(8000))).toBeLessThan(-30);
  });

  it("mirrors the low-pass as a high-pass", () => {
    const filter = new Biquad(SR);
    filter.set("highpass", 1000);

    expect(filter.magnitudeAt(100)).toBeLessThan(0.05);
    expect(gainToDb(filter.magnitudeAt(1000))).toBeCloseTo(-3, 0);
    expect(filter.magnitudeAt(10000)).toBeCloseTo(1, 1);
  });

  it("peaks at the centre of a band-pass and falls either side", () => {
    const filter = new Biquad(SR);
    filter.set("bandpass", 1000, 4);

    expect(filter.magnitudeAt(1000)).toBeCloseTo(1, 1);
    expect(filter.magnitudeAt(250)).toBeLessThan(0.4);
    expect(filter.magnitudeAt(4000)).toBeLessThan(0.4);
  });

  it("notches out its centre frequency", () => {
    const filter = new Biquad(SR);
    filter.set("notch", 1000, 10);

    expect(filter.magnitudeAt(1000)).toBeLessThan(0.05);
    expect(filter.magnitudeAt(200)).toBeCloseTo(1, 1);
    expect(filter.magnitudeAt(6000)).toBeCloseTo(1, 1);
  });

  it("applies the requested gain at a peak filter's centre", () => {
    const filter = new Biquad(SR);
    filter.set("peak", 1000, 1, 6);
    expect(gainToDb(filter.magnitudeAt(1000))).toBeCloseTo(6, 1);

    filter.set("peak", 1000, 1, -12);
    expect(gainToDb(filter.magnitudeAt(1000))).toBeCloseTo(-12, 1);
  });

  it("shelves the low end without touching the top", () => {
    const filter = new Biquad(SR);
    filter.set("lowshelf", 200, Math.SQRT1_2, 9);

    expect(gainToDb(filter.magnitudeAt(20))).toBeCloseTo(9, 0);
    expect(gainToDb(filter.magnitudeAt(10000))).toBeCloseTo(0, 0);
  });

  it("stays stable when driven, and settles to silence", () => {
    const filter = new Biquad(SR);
    filter.set("lowpass", 500, 8);

    // An impulse into a resonant filter rings; it must decay, not grow.
    let output = filter.process(1);
    let peak = Math.abs(output);
    for (let i = 0; i < SR; i++) {
      output = filter.process(0);
      peak = Math.max(peak, Math.abs(output));
      expect(Number.isFinite(output)).toBe(true);
    }
    expect(Math.abs(output)).toBeLessThan(1e-6);
    expect(peak).toBeLessThan(10);
  });

  // A cutoff sweeping to the top of its range is normal; a filter that explodes
  // at the limit is worse than one that flattens out.
  it("clamps rather than exploding at the extremes", () => {
    const filter = new Biquad(SR);
    for (const frequency of [0, -100, SR, SR * 10]) {
      filter.set("lowpass", frequency);
      filter.reset();
      for (let i = 0; i < 100; i++) {
        expect(Number.isFinite(filter.process(0.5))).toBe(true);
      }
    }
  });

  it("forgets its state when reset", () => {
    const filter = new Biquad(SR);
    filter.set("lowpass", 1000);
    for (let i = 0; i < 100; i++) filter.process(1);
    filter.reset();
    // With cleared memory the first sample of silence must be silence.
    expect(filter.process(0)).toBe(0);
  });
});

describe("state variable filter", () => {
  it("splits a signal into three responses that recombine", () => {
    const filter = new StateVariableFilter(SR);
    filter.set(1000, 0.5);

    // Low + band*k + high reconstructs the input, which is the identity a
    // correctly implemented SVF satisfies.
    const input = 0.7;
    const { lowpass, bandpass, highpass } = filter.process(input);
    expect(lowpass + bandpass * 2 + highpass).toBeCloseTo(input, 5);
  });

  it("attenuates high frequencies on its low-pass output", () => {
    const filter = new StateVariableFilter(SR);
    filter.set(500);

    const osc = new Oscillator(SR);
    let peak = 0;
    for (let i = 0; i < SR / 10; i++) {
      const { lowpass } = filter.process(osc.next(8000, "sine"));
      if (i > 1000) peak = Math.max(peak, Math.abs(lowpass));
    }
    expect(peak).toBeLessThan(0.2);
  });

  it("stays stable at high resonance", () => {
    const filter = new StateVariableFilter(SR);
    filter.set(1000, 20);

    let value = filter.process(1).lowpass;
    for (let i = 0; i < SR; i++) {
      value = filter.process(0).lowpass;
      expect(Number.isFinite(value)).toBe(true);
    }
    expect(Math.abs(value)).toBeLessThan(0.01);
  });
});

describe("one-pole", () => {
  it("approaches a step without overshooting", () => {
    const filter = new OnePole(SR, 100);
    let previous = 0;
    for (let i = 0; i < SR; i++) {
      const value = filter.process(1);
      // Monotonic and bounded: a smoother that overshoots would click.
      expect(value).toBeGreaterThanOrEqual(previous - 1e-9);
      expect(value).toBeLessThanOrEqual(1 + 1e-9);
      previous = value;
    }
    expect(previous).toBeCloseTo(1, 4);
  });

  it("reaches about 63 percent of a step in one time constant", () => {
    const filter = new OnePole(SR);
    filter.setTimeConstant(10);
    for (let i = 0; i < (10 / 1000) * SR; i++) filter.process(1);
    expect(filter.value).toBeCloseTo(1 - Math.exp(-1), 2);
  });
});

describe("ADSR", () => {
  it("rises, falls to sustain, holds, then releases", () => {
    const env = new ADSR(SR, {
      attackMs: 10,
      decayMs: 20,
      sustain: 0.5,
      releaseMs: 30,
    });

    env.gateOn();
    expect(env.currentStage).toBe("attack");

    // Through the attack.
    for (let i = 0; i < (10 / 1000) * SR + 10; i++) env.next();
    expect(env.level).toBeGreaterThan(0.9);

    // Through the decay to sustain.
    for (let i = 0; i < (20 / 1000) * SR + 10; i++) env.next();
    expect(env.currentStage).toBe("sustain");
    expect(env.level).toBeCloseTo(0.5, 2);

    // Holding: sustain does not move.
    for (let i = 0; i < 1000; i++) env.next();
    expect(env.level).toBeCloseTo(0.5, 6);

    env.gateOff();
    for (let i = 0; i < (30 / 1000) * SR + 100; i++) env.next();
    expect(env.currentStage).toBe("idle");
    expect(env.level).toBe(0);
  });

  it("rises monotonically through the attack", () => {
    const env = new ADSR(SR, {
      attackMs: 50,
      decayMs: 10,
      sustain: 1,
      releaseMs: 10,
    });
    env.gateOn();

    let previous = -1;
    for (let i = 0; i < (50 / 1000) * SR; i++) {
      const value = env.next();
      expect(value).toBeGreaterThanOrEqual(previous);
      previous = value;
    }
  });

  // A key released during the attack must fade from the level actually
  // reached, or the sound jumps up before falling.
  it("releases from wherever it currently is", () => {
    const env = new ADSR(SR, {
      attackMs: 1000,
      decayMs: 10,
      sustain: 1,
      releaseMs: 50,
    });
    env.gateOn();
    for (let i = 0; i < 1000; i++) env.next();

    const atRelease = env.level;
    expect(atRelease).toBeLessThan(0.5);

    env.gateOff();
    // The very next sample must not jump upwards.
    expect(env.next()).toBeLessThanOrEqual(atRelease);
  });

  // A zero attack is a legitimate setting for percussive sounds.
  it("handles a zero-length attack", () => {
    const env = new ADSR(SR, {
      attackMs: 0,
      decayMs: 10,
      sustain: 0.5,
      releaseMs: 10,
    });
    env.gateOn();
    env.next();
    expect(env.level).toBeGreaterThan(0.5);
    expect(Number.isFinite(env.level)).toBe(true);
  });

  it("reports itself finished so a voice can be reclaimed", () => {
    const env = new ADSR(SR, {
      attackMs: 1,
      decayMs: 1,
      sustain: 0.5,
      releaseMs: 1,
    });
    env.gateOn();
    for (let i = 0; i < 1000; i++) env.next();
    expect(env.active).toBe(true);

    env.gateOff();
    for (let i = 0; i < 1000; i++) env.next();
    expect(env.active).toBe(false);
  });

  it("silences immediately when a voice is stolen", () => {
    const env = new ADSR(SR);
    env.gateOn();
    for (let i = 0; i < 100; i++) env.next();
    env.reset();
    expect(env.level).toBe(0);
    expect(env.active).toBe(false);
  });
});

describe("meters", () => {
  it("rises instantly to a transient", () => {
    const meter = new PeakMeter(SR);
    const block = new Float32Array(128);
    block[64] = 0.8;
    meter.process(block);
    // A transient must never be under-reported: that is the point of a peak meter.
    expect(meter.value).toBeCloseTo(0.8, 6);
  });

  it("falls slowly enough to be read", () => {
    const meter = new PeakMeter(SR, 300, 0);
    const loud = new Float32Array(128).fill(0.9);
    meter.process(loud);

    const silence = new Float32Array(128);
    // A tenth of the decay time should barely move it.
    for (let i = 0; i < Math.round((SR * 0.03) / 128); i++)
      meter.process(silence);
    expect(meter.value).toBeGreaterThan(0.3);

    for (let i = 0; i < Math.round((SR * 1.0) / 128); i++)
      meter.process(silence);
    expect(meter.value).toBeLessThan(0.01);
  });

  it("holds the peak above the falling bar", () => {
    const meter = new PeakMeter(SR, 100, 1000);
    const loud = new Float32Array(128).fill(0.9);
    meter.process(loud);

    const silence = new Float32Array(128);
    for (let i = 0; i < 50; i++) meter.process(silence);

    expect(meter.holdValue).toBeCloseTo(0.9, 6);
    expect(meter.value).toBeLessThan(meter.holdValue);
  });

  // A sample at exactly 1.0 has almost certainly been limited, and a converter
  // reproduces it as distortion.
  it("latches a clip at full scale until cleared", () => {
    const meter = new PeakMeter(SR);
    const over = new Float32Array(4).fill(1.0);
    meter.process(over);
    expect(meter.hasClipped).toBe(true);

    meter.process(new Float32Array(128));
    expect(meter.hasClipped).toBe(true);

    meter.clearClip();
    expect(meter.hasClipped).toBe(false);
  });

  it("measures RMS of a sine at its known value", () => {
    const meter = new RMSMeter(SR, 100);
    const osc = new Oscillator(SR);
    const block = new Float32Array(SR / 10);
    for (let i = 0; i < block.length; i++) block[i] = osc.next(440, "sine");
    meter.process(block);

    // A sine's RMS is its amplitude over root two.
    expect(meter.value).toBeCloseTo(Math.SQRT1_2, 2);
  });

  it("distinguishes a limited signal from a dynamic one at equal peak", () => {
    const limited = new RMSMeter(SR, 100);
    const dynamic = new RMSMeter(SR, 100);

    const flat = new Float32Array(SR / 10).fill(0.9);
    const spiky = new Float32Array(SR / 10);
    for (let i = 0; i < spiky.length; i += 100) spiky[i] = 0.9;

    limited.process(flat);
    dynamic.process(spiky);

    // Equal peak, very different loudness — which is why peak meters alone
    // make a mix look wrong.
    expect(limited.value).toBeGreaterThan(dynamic.value * 5);
  });
});
