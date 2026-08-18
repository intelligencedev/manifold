import { flushDenormal } from "./units";

export type BiquadKind =
  | "lowpass"
  | "highpass"
  | "bandpass"
  | "notch"
  | "peak"
  | "lowshelf"
  | "highshelf";

/**
 * A biquad filter in transposed direct form II.
 *
 * Transposed form II rather than direct form I: it needs two state variables
 * instead of four, and it is better behaved numerically at low cutoffs, where
 * direct form I loses precision in the difference between two nearly equal
 * large numbers. At 20 Hz and 48 kHz that difference is audible as a rumbling
 * quantisation noise.
 *
 * Coefficients follow the Audio EQ Cookbook, which is the shared reference every
 * DAW's EQ is measured against — a filter that matches it will null against
 * other tools, which is what a mix engineer expects.
 */
export class Biquad {
  private b0 = 1;
  private b1 = 0;
  private b2 = 0;
  private a1 = 0;
  private a2 = 0;

  private s1 = 0;
  private s2 = 0;

  private sampleRate: number;

  constructor(sampleRate = 48000) {
    this.sampleRate = sampleRate;
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
  }

  /** Clears the filter's memory, so a seek does not smear across the jump. */
  reset(): void {
    this.s1 = 0;
    this.s2 = 0;
  }

  /**
   * Sets the response.
   *
   * `q` is resonance; `gainDb` applies to peak and shelf types only.
   */
  set(kind: BiquadKind, frequency: number, q = Math.SQRT1_2, gainDb = 0): void {
    const nyquist = this.sampleRate / 2;
    // Clamped rather than rejected: a cutoff sweeping to the top of its range
    // is normal, and a filter that explodes at the limit is worse than one that
    // flattens out.
    const f = Math.max(1, Math.min(frequency, nyquist * 0.999));
    const safeQ = Math.max(1e-4, q);

    const omega = (2 * Math.PI * f) / this.sampleRate;
    const sin = Math.sin(omega);
    const cos = Math.cos(omega);
    const alpha = sin / (2 * safeQ);
    const A = Math.pow(10, gainDb / 40);

    let b0 = 1;
    let b1 = 0;
    let b2 = 0;
    let a0 = 1;
    let a1 = 0;
    let a2 = 0;

    switch (kind) {
      case "lowpass":
        b0 = (1 - cos) / 2;
        b1 = 1 - cos;
        b2 = b0;
        a0 = 1 + alpha;
        a1 = -2 * cos;
        a2 = 1 - alpha;
        break;
      case "highpass":
        b0 = (1 + cos) / 2;
        b1 = -(1 + cos);
        b2 = b0;
        a0 = 1 + alpha;
        a1 = -2 * cos;
        a2 = 1 - alpha;
        break;
      case "bandpass":
        // Constant peak gain of 1 at the centre frequency.
        b0 = alpha;
        b1 = 0;
        b2 = -alpha;
        a0 = 1 + alpha;
        a1 = -2 * cos;
        a2 = 1 - alpha;
        break;
      case "notch":
        b0 = 1;
        b1 = -2 * cos;
        b2 = 1;
        a0 = 1 + alpha;
        a1 = -2 * cos;
        a2 = 1 - alpha;
        break;
      case "peak":
        b0 = 1 + alpha * A;
        b1 = -2 * cos;
        b2 = 1 - alpha * A;
        a0 = 1 + alpha / A;
        a1 = -2 * cos;
        a2 = 1 - alpha / A;
        break;
      case "lowshelf": {
        const beta = 2 * Math.sqrt(A) * alpha;
        b0 = A * (A + 1 - (A - 1) * cos + beta);
        b1 = 2 * A * (A - 1 - (A + 1) * cos);
        b2 = A * (A + 1 - (A - 1) * cos - beta);
        a0 = A + 1 + (A - 1) * cos + beta;
        a1 = -2 * (A - 1 + (A + 1) * cos);
        a2 = A + 1 + (A - 1) * cos - beta;
        break;
      }
      case "highshelf": {
        const beta = 2 * Math.sqrt(A) * alpha;
        b0 = A * (A + 1 + (A - 1) * cos + beta);
        b1 = -2 * A * (A - 1 + (A + 1) * cos);
        b2 = A * (A + 1 + (A - 1) * cos - beta);
        a0 = A + 1 - (A - 1) * cos + beta;
        a1 = 2 * (A - 1 - (A + 1) * cos);
        a2 = A + 1 - (A - 1) * cos - beta;
        break;
      }
    }

    this.b0 = b0 / a0;
    this.b1 = b1 / a0;
    this.b2 = b2 / a0;
    this.a1 = a1 / a0;
    this.a2 = a2 / a0;
  }

  /** Filters one sample. */
  process(input: number): number {
    const output = this.b0 * input + this.s1;
    this.s1 = flushDenormal(this.b1 * input - this.a1 * output + this.s2);
    this.s2 = flushDenormal(this.b2 * input - this.a2 * output);
    return output;
  }

  /**
   * The filter's gain at a frequency, evaluated from the coefficients.
   *
   * Used by tests to verify the response analytically rather than by measuring
   * a sweep: measuring conflates the filter with the measurement, while
   * evaluating H(e^jw) checks the coefficients themselves.
   */
  magnitudeAt(frequency: number): number {
    const omega = (2 * Math.PI * frequency) / this.sampleRate;
    const cos1 = Math.cos(-omega);
    const sin1 = Math.sin(-omega);
    const cos2 = Math.cos(-2 * omega);
    const sin2 = Math.sin(-2 * omega);

    const numeratorReal = this.b0 + this.b1 * cos1 + this.b2 * cos2;
    const numeratorImag = this.b1 * sin1 + this.b2 * sin2;
    const denominatorReal = 1 + this.a1 * cos1 + this.a2 * cos2;
    const denominatorImag = this.a1 * sin1 + this.a2 * sin2;

    const numerator = Math.hypot(numeratorReal, numeratorImag);
    const denominator = Math.hypot(denominatorReal, denominatorImag);
    return denominator === 0 ? 0 : numerator / denominator;
  }
}

/**
 * A state-variable filter.
 *
 * Kept alongside the biquad because it gives all three responses from one pass
 * and stays stable when its cutoff is modulated quickly — a biquad's
 * coefficients have to be recomputed on every change, and sweeping one fast
 * enough produces zipper noise. This is the filter a synth voice wants; the
 * biquad is the one an EQ wants.
 *
 * Topology-preserving transform, so the cutoff remains accurate near Nyquist
 * rather than warping the way a naive digital SVF does.
 */
export class StateVariableFilter {
  private ic1 = 0;
  private ic2 = 0;
  private g = 0;
  private k = 0;
  private a1 = 0;
  private a2 = 0;
  private a3 = 0;
  private sampleRate: number;

  constructor(sampleRate = 48000) {
    this.sampleRate = sampleRate;
    this.set(1000, 0.707);
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
  }

  reset(): void {
    this.ic1 = 0;
    this.ic2 = 0;
  }

  set(frequency: number, q = Math.SQRT1_2): void {
    const nyquist = this.sampleRate / 2;
    const f = Math.max(1, Math.min(frequency, nyquist * 0.999));
    // The bilinear transform's frequency warping, pre-compensated.
    this.g = Math.tan((Math.PI * f) / this.sampleRate);
    this.k = 1 / Math.max(1e-4, q);
    this.a1 = 1 / (1 + this.g * (this.g + this.k));
    this.a2 = this.g * this.a1;
    this.a3 = this.g * this.a2;
  }

  /** Filters one sample, returning all three responses at once. */
  /**
   * The low-pass output alone, without allocating.
   *
   * `process` returns all three outputs as an object, which reads well and is
   * fine once per block. A polyphonic synthesiser calls a filter once per voice
   * per *sample* — sixteen voices at 48 kHz is over three quarters of a million
   * objects a second — and the engine's rule is that `process` must not
   * allocate, because a collection pause inside the audio callback is a
   * dropout. Callers wanting one output take this instead.
   */
  lowpass(input: number): number {
    const v3 = input - this.ic2;
    const v1 = this.a1 * this.ic1 + this.a2 * v3;
    const v2 = this.ic2 + this.a2 * this.ic1 + this.a3 * v3;

    this.ic1 = flushDenormal(2 * v1 - this.ic1);
    this.ic2 = flushDenormal(2 * v2 - this.ic2);
    return v2;
  }

  process(input: number): {
    lowpass: number;
    bandpass: number;
    highpass: number;
  } {
    const v3 = input - this.ic2;
    const v1 = this.a1 * this.ic1 + this.a2 * v3;
    const v2 = this.ic2 + this.a2 * this.ic1 + this.a3 * v3;

    this.ic1 = flushDenormal(2 * v1 - this.ic1);
    this.ic2 = flushDenormal(2 * v2 - this.ic2);

    return {
      lowpass: v2,
      bandpass: v1,
      highpass: input - this.k * v1 - v2,
    };
  }
}

/**
 * A one-pole low-pass.
 *
 * The cheapest useful smoother, used for parameter ramps, envelope followers
 * and gentle tone shaping where a biquad's steepness is not wanted.
 */
export class OnePole {
  private state = 0;
  private coefficient = 0;

  constructor(
    private sampleRate = 48000,
    frequency = 1000,
  ) {
    this.set(frequency);
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
  }

  set(frequency: number): void {
    const f = Math.max(0.01, Math.min(frequency, this.sampleRate / 2));
    this.coefficient = Math.exp((-2 * Math.PI * f) / this.sampleRate);
  }

  /** Sets the coefficient from a time constant instead of a frequency. */
  setTimeConstant(milliseconds: number): void {
    const samples = Math.max(1, (milliseconds / 1000) * this.sampleRate);
    this.coefficient = Math.exp(-1 / samples);
  }

  reset(value = 0): void {
    this.state = value;
  }

  process(input: number): number {
    this.state = flushDenormal(input + this.coefficient * (this.state - input));
    return this.state;
  }

  get value(): number {
    return this.state;
  }
}
