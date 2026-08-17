import type { Random } from "./random";

export type Waveform = "sine" | "saw" | "square" | "triangle";

/**
 * A band-limited oscillator.
 *
 * The naive way to make a saw is to ramp a counter and wrap it. That produces a
 * discontinuity at the wrap, whose infinite harmonic series folds back below
 * Nyquist as inharmonic aliasing — heard as a metallic buzz that shifts
 * *downwards* as you play *up* the keyboard, and it is the single most
 * recognisable sign of an amateur synth.
 *
 * PolyBLEP corrects it: around each discontinuity, a polynomial approximation of
 * a band-limited step is subtracted, which removes most of the aliasing for a
 * couple of multiplies per sample. It is not as clean as a wavetable, but it is
 * cheap enough to run per voice and good enough that the artefacts sit below the
 * noise floor of anything else in the mix.
 */
export class Oscillator {
  private phase = 0;
  private sampleRate: number;
  /** Retained for the triangle's leaky integrator. */
  private lastSquare = 0;

  constructor(sampleRate = 48000) {
    this.sampleRate = sampleRate;
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
  }

  /** Restarts the waveform, so a retriggered note starts from a known point. */
  reset(phase = 0): void {
    this.phase = phase;
    this.lastSquare = 0;
  }

  /** The current phase in [0, 1), for tests and for phase-locked pairs. */
  get currentPhase(): number {
    return this.phase;
  }

  /** Produces one sample and advances the phase. */
  next(frequency: number, waveform: Waveform): number {
    // Above Nyquist there is nothing to represent; going silent is better than
    // emitting an alias that sounds like a different note.
    const nyquist = this.sampleRate / 2;
    if (frequency <= 0 || frequency >= nyquist) {
      this.advance(frequency);
      return 0;
    }

    const increment = frequency / this.sampleRate;
    let sample: number;

    switch (waveform) {
      case "sine":
        // Already band-limited: a sine has no harmonics to alias.
        sample = Math.sin(2 * Math.PI * this.phase);
        break;

      case "saw": {
        sample = 2 * this.phase - 1;
        sample -= polyBlep(this.phase, increment);
        break;
      }

      case "square": {
        sample = this.phase < 0.5 ? 1 : -1;
        // A square has two discontinuities per cycle, at 0 and at 0.5.
        sample += polyBlep(this.phase, increment);
        sample -= polyBlep((this.phase + 0.5) % 1, increment);
        break;
      }

      case "triangle": {
        // A triangle is the integral of a square. Integrating the band-limited
        // square inherits its correction, which is cheaper and cleaner than
        // correcting the triangle's slope discontinuities directly.
        let square = this.phase < 0.5 ? 1 : -1;
        square += polyBlep(this.phase, increment);
        square -= polyBlep((this.phase + 0.5) % 1, increment);
        // Leaky to stop any DC offset accumulating over long notes.
        sample = increment * square + (1 - increment) * this.lastSquare;
        this.lastSquare = sample;
        // The integrator scales the amplitude down; restore roughly unity.
        sample *= 4;
        break;
      }
    }

    this.advance(frequency);
    return sample;
  }

  private advance(frequency: number): void {
    this.phase += frequency / this.sampleRate;
    // A single subtraction rather than a modulo: the phase can only ever
    // overshoot by less than one period at audio frequencies, and this avoids
    // the precision loss a repeated modulo accumulates over long notes.
    while (this.phase >= 1) this.phase -= 1;
    while (this.phase < 0) this.phase += 1;
  }
}

/**
 * A polynomial approximation of a band-limited step.
 *
 * `t` is the phase, `dt` the per-sample phase increment. Within one sample
 * either side of the discontinuity this returns the correction to subtract.
 */
function polyBlep(t: number, dt: number): number {
  if (dt <= 0) return 0;

  if (t < dt) {
    // Just after the step.
    const x = t / dt;
    return x + x - x * x - 1;
  }
  if (t > 1 - dt) {
    // Just before the next one.
    const x = (t - 1) / dt;
    return x * x + x + x + 1;
  }
  return 0;
}

/**
 * White noise.
 *
 * Seeded, so the same project renders the same noise every time — otherwise an
 * offline bounce would differ from what was heard, and a golden file would be
 * meaningless.
 */
export class NoiseGenerator {
  private random: Random;

  constructor(random: Random) {
    this.random = random;
  }

  next(): number {
    return this.random.nextBipolar();
  }

  reset(seed: number): void {
    this.random.reseed(seed);
  }
}
