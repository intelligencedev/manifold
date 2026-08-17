import { gainToDb } from "./units";

/**
 * A peak meter with the ballistics an engineer expects.
 *
 * A meter that simply showed the current sample would be unreadable: at 60 fps
 * you would see every 800th sample and miss most transients. So the peak rises
 * instantly — a transient must never be under-reported, since that is the whole
 * point of a peak meter — and falls slowly enough to be read.
 *
 * The hold is separate from the fall: a peak is held briefly at its maximum
 * before the decay starts, which is what lets you catch a single loud hit that
 * would otherwise have faded before your eye reached the meter.
 */
export class PeakMeter {
  private peak = 0;
  private held = 0;
  private holdSamplesLeft = 0;

  private decayCoefficient = 0;
  private holdSamples = 0;
  private sampleRate: number;

  /** True once the signal has reached or exceeded full scale. */
  private clipped = false;

  constructor(sampleRate = 48000, decayMs = 300, holdMs = 1000) {
    this.sampleRate = sampleRate;
    this.setBallistics(decayMs, holdMs);
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
  }

  setBallistics(decayMs: number, holdMs: number): void {
    const samples = Math.max(1, (decayMs / 1000) * this.sampleRate);
    // Decay to roughly -60 dB over the configured time.
    this.decayCoefficient = Math.pow(0.001, 1 / samples);
    this.holdSamples = Math.round((holdMs / 1000) * this.sampleRate);
  }

  /** Feeds a block and updates the meter. */
  process(samples: Float32Array): void {
    let blockPeak = 0;
    for (let i = 0; i < samples.length; i++) {
      const magnitude = Math.abs(samples[i]);
      if (magnitude > blockPeak) blockPeak = magnitude;
    }

    // Full scale counts as clipped: a sample at exactly 1.0 has almost
    // certainly been limited, and a converter will reproduce it as distortion.
    if (blockPeak >= 1) this.clipped = true;

    if (blockPeak >= this.peak) {
      this.peak = blockPeak;
      this.held = blockPeak;
      this.holdSamplesLeft = this.holdSamples;
    } else {
      // Decay applied per block rather than per sample: the meter is read at
      // frame rate, so per-sample accuracy on the way down buys nothing.
      this.peak *= Math.pow(this.decayCoefficient, samples.length);
      this.holdSamplesLeft -= samples.length;
      if (this.holdSamplesLeft <= 0) this.held = this.peak;
    }
  }

  /** Current level, 0..1 and beyond if the signal is over. */
  get value(): number {
    return this.peak;
  }

  get db(): number {
    return gainToDb(this.peak);
  }

  /** The held peak, for the marker above the bar. */
  get holdValue(): number {
    return this.held;
  }

  get holdDb(): number {
    return gainToDb(this.held);
  }

  get hasClipped(): boolean {
    return this.clipped;
  }

  /** Clears the clip indicator, which is a deliberate user action. */
  clearClip(): void {
    this.clipped = false;
  }

  reset(): void {
    this.peak = 0;
    this.held = 0;
    this.holdSamplesLeft = 0;
    this.clipped = false;
  }
}

/**
 * An RMS meter.
 *
 * RMS tracks perceived loudness far better than peak, which is why a mix looks
 * wrong on peak meters alone: a limited master and a dynamic one can share a
 * peak level while differing hugely in how loud they sound.
 *
 * A sliding window over the mean square, with the window length set in
 * milliseconds. 300 ms is the usual choice, matching the integration time of
 * classic VU-style metering.
 */
export class RMSMeter {
  private sum = 0;
  private readonly history: Float32Array;
  private writeIndex = 0;
  private filled = 0;

  constructor(sampleRate = 48000, windowMs = 300) {
    const length = Math.max(1, Math.round((windowMs / 1000) * sampleRate));
    this.history = new Float32Array(length);
  }

  process(samples: Float32Array): void {
    for (let i = 0; i < samples.length; i++) {
      const square = samples[i] * samples[i];
      // Subtract the sample leaving the window before adding the new one, so
      // the running sum stays exact rather than drifting.
      this.sum -= this.history[this.writeIndex];
      this.history[this.writeIndex] = square;
      this.sum += square;

      this.writeIndex = (this.writeIndex + 1) % this.history.length;
      if (this.filled < this.history.length) this.filled++;
    }
    // Floating-point error accumulates over a long running sum; a negative sum
    // is impossible for squares and means drift has occurred.
    if (this.sum < 0) this.sum = 0;
  }

  get value(): number {
    if (this.filled === 0) return 0;
    return Math.sqrt(this.sum / this.filled);
  }

  get db(): number {
    return gainToDb(this.value);
  }

  reset(): void {
    this.history.fill(0);
    this.sum = 0;
    this.writeIndex = 0;
    this.filled = 0;
  }
}
