export type EnvelopeStage = "idle" | "attack" | "decay" | "sustain" | "release";

export interface ADSRSettings {
  /** Milliseconds from zero to full. */
  attackMs: number;
  /** Milliseconds from full down to the sustain level. */
  decayMs: number;
  /** Level held while the key is down, 0..1. */
  sustain: number;
  /** Milliseconds from the sustain level back to zero. */
  releaseMs: number;
}

/**
 * An ADSR envelope with exponential segments.
 *
 * Exponential rather than linear because hearing is roughly logarithmic: a
 * linear decay sounds like it hangs at the top and then drops off a cliff,
 * while an exponential one sounds even. This is why a linear-decay synth is
 * immediately recognisable as such.
 *
 * The segments approach their targets asymptotically, so each aims slightly
 * past its destination and the stage ends when the target is reached. Without
 * that overshoot an exponential attack would never quite arrive at 1.0.
 */
export class ADSR {
  private stage: EnvelopeStage = "idle";
  private value = 0;
  private sampleRate: number;
  private settings: ADSRSettings;

  private attackCoefficient = 0;
  private decayCoefficient = 0;
  private releaseCoefficient = 0;

  /**
   * How far past the target each segment aims.
   *
   * A larger value gives a straighter, more linear-sounding segment; a smaller
   * one a more sharply curved one. 0.2 is close to the classic analog shape.
   */
  private static readonly OVERSHOOT = 0.2;

  constructor(sampleRate = 48000, settings?: Partial<ADSRSettings>) {
    this.sampleRate = sampleRate;
    this.settings = {
      attackMs: 5,
      decayMs: 100,
      sustain: 0.7,
      releaseMs: 200,
      ...settings,
    };
    this.recompute();
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
    this.recompute();
  }

  set(settings: Partial<ADSRSettings>): void {
    this.settings = { ...this.settings, ...settings };
    this.recompute();
  }

  private recompute(): void {
    // The overshoot ratio itself, not one plus it: the coefficient formula
    // already adds the one. Passing 1.2 here made the attack take roughly three
    // times its configured length, which reads as a soft synth that will not
    // play staccato.
    this.attackCoefficient = coefficientFor(
      this.settings.attackMs,
      this.sampleRate,
      ADSR.OVERSHOOT,
    );
    this.decayCoefficient = coefficientFor(
      this.settings.decayMs,
      this.sampleRate,
      ADSR.OVERSHOOT,
    );
    this.releaseCoefficient = coefficientFor(
      this.settings.releaseMs,
      this.sampleRate,
      ADSR.OVERSHOOT,
    );
  }

  /** Starts the envelope. */
  gateOn(): void {
    this.stage = "attack";
  }

  /**
   * Releases the envelope.
   *
   * From wherever it currently is, not from the sustain level: a key released
   * during the attack must fade from the level actually reached, or the sound
   * jumps up before falling.
   */
  gateOff(): void {
    if (this.stage !== "idle") this.stage = "release";
  }

  /** Silences the envelope immediately, for a voice being stolen. */
  reset(): void {
    this.stage = "idle";
    this.value = 0;
  }

  get currentStage(): EnvelopeStage {
    return this.stage;
  }

  get level(): number {
    return this.value;
  }

  /** True while the envelope is producing sound. */
  get active(): boolean {
    return this.stage !== "idle";
  }

  /** Advances one sample and returns the level. */
  next(): number {
    switch (this.stage) {
      case "attack": {
        const target = 1 + ADSR.OVERSHOOT;
        this.value = target + this.attackCoefficient * (this.value - target);
        if (this.value >= 1) {
          this.value = 1;
          this.stage = this.settings.decayMs > 0 ? "decay" : "sustain";
        }
        break;
      }
      case "decay": {
        const target = this.settings.sustain - ADSR.OVERSHOOT;
        this.value = target + this.decayCoefficient * (this.value - target);
        if (this.value <= this.settings.sustain) {
          this.value = this.settings.sustain;
          this.stage = "sustain";
        }
        break;
      }
      case "sustain":
        this.value = this.settings.sustain;
        break;
      case "release": {
        const target = -ADSR.OVERSHOOT;
        this.value = target + this.releaseCoefficient * (this.value - target);
        // Below the audible floor the voice is finished, which is what lets a
        // voice allocator reclaim it.
        if (this.value <= 1e-4) {
          this.value = 0;
          this.stage = "idle";
        }
        break;
      }
      case "idle":
        this.value = 0;
        break;
    }
    return this.value;
  }
}

/**
 * The per-sample coefficient for an exponential segment.
 *
 * A zero-length segment returns 0, which makes the segment complete in a single
 * sample rather than dividing by zero — a zero attack is a legitimate setting
 * for percussive sounds.
 */
function coefficientFor(
  milliseconds: number,
  sampleRate: number,
  overshoot: number,
): number {
  const samples = (milliseconds / 1000) * sampleRate;
  if (samples <= 0) return 0;
  return Math.exp(-Math.log((1 + overshoot) / overshoot) / samples);
}
