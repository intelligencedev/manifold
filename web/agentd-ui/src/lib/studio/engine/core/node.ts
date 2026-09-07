import type { NodeIO } from "./bus";
import type { EventQueue } from "./events";

/** Everything a node needs to know about the block it is rendering. */
export interface RenderContext {
  readonly sampleRate: number;
  /** Frames in this render call. Splitting makes this smaller than the host's block. */
  readonly blockSize: number;
  /**
   * Frames elapsed since the engine started, at the first sample of this call.
   *
   * This is the engine's clock, not the host's: it advances by exactly
   * blockSize per call, so a node that derives phase from it produces the same
   * samples in the worklet, the offline worker and a test.
   */
  readonly sampleClock: number;
  /** Transport position at the first sample, in ticks. */
  readonly tick: number;
  readonly playing: boolean;
}

/**
 * A unit of DSP.
 *
 * `process` must not allocate: everything it needs is allocated at compile
 * time. A garbage collection pause inside the audio callback is an audible
 * dropout, and the callback has 2.7 ms at 128 frames and 48 kHz.
 */
export interface EngineNode {
  /** Renders one block. */
  process(ctx: RenderContext, io: NodeIO, events: EventQueue): void;

  /**
   * The node's parameters, exposed so the engine can apply modulation.
   *
   * Optional because not every node has parameters, and readonly because the
   * engine only ever calls `setModulation` on it — a node's own value handling
   * stays the node's business.
   */
  readonly params?: ParamSet;

  /**
   * Processing latency in samples, for delay compensation.
   *
   * Reported once at compile time. A node whose latency varies with a parameter
   * must report its worst case, because the compiler aligns parallel paths from
   * these numbers and cannot re-align mid-render without a click.
   */
  latency?(): number;

  /** Returns the node to its initial state, for seek and stop. */
  reset?(): void;
}

/** How a parameter's value maps onto its control range. */
export type ParamCurve = "linear" | "exponential";

/**
 * A choice that is not a number.
 *
 * Lives beside {@link ParamSpec} because it is the other half of the same
 * question — what a node exposes — and because putting it in the registry would
 * make the registry and this module import each other.
 *
 * The distinction is real, not cosmetic. A `ParamSpec` is a continuous value
 * the engine smooths and modulation can reach; an option is a discrete choice
 * that changes how the node is *built*, so changing one rebuilds the program.
 * That is the same line the store already draws between a parameter message and
 * a structural reload.
 */
export interface OptionSpec {
  name: string;
  default: string;
  choices: Array<{ value: string; label: string }>;
  description?: string;
}

export interface ParamSpec {
  name: string;
  default: number;
  min: number;
  max: number;
  curve?: ParamCurve;
  /**
   * Smoothing time in milliseconds. Stepping a gain or a filter cutoff
   * discontinuously produces a click, so parameters that reach the signal path
   * are ramped rather than jumped.
   */
  smoothingMs?: number;
}

/**
 * A node's parameter values, with smoothing and modulation.
 *
 * Values are held as plain numbers rather than per-sample arrays: most
 * parameters change rarely, and allocating a block-length array per parameter
 * per block would cost more than the smoothing saves. A parameter that needs
 * per-sample resolution asks for it explicitly through `valueAt`.
 */
export class ParamSet {
  private readonly specs = new Map<string, ParamSpec>();
  private readonly targets = new Map<string, number>();
  private readonly current = new Map<string, number>();
  private readonly modulation = new Map<string, number>();
  private sampleRate = 48000;

  constructor(specs: ParamSpec[], sampleRate = 48000) {
    this.sampleRate = sampleRate;
    for (const spec of specs) {
      this.specs.set(spec.name, spec);
      this.targets.set(spec.name, spec.default);
      this.current.set(spec.name, spec.default);
      this.modulation.set(spec.name, 0);
    }
  }

  /** Sets a target the value ramps towards, honouring the spec's smoothing. */
  set(name: string, value: number): void {
    const spec = this.specs.get(name);
    if (!spec) return;
    this.targets.set(name, clamp(value, spec.min, spec.max));
  }

  /** Sets a value with no ramp, for seek and initialisation. */
  setImmediate(name: string, value: number): void {
    const spec = this.specs.get(name);
    if (!spec) return;
    const clamped = clamp(value, spec.min, spec.max);
    this.targets.set(name, clamped);
    this.current.set(name, clamped);
  }

  /**
   * Sets the modulation offset contributed by control-rate inputs.
   *
   * Modulation is summed separately from the base value so that automation and
   * an LFO can both address one parameter without either overwriting the other
   * — which is what makes a modulated fader still respond to being dragged.
   */
  setModulation(name: string, offset: number): void {
    if (this.specs.has(name)) this.modulation.set(name, offset);
  }

  /** The value at the start of the block, after smoothing and modulation. */
  get(name: string): number {
    const spec = this.specs.get(name);
    if (!spec) return 0;
    const base = this.current.get(name) ?? spec.default;
    return clamp(base + (this.modulation.get(name) ?? 0), spec.min, spec.max);
  }

  /** The declaration for one parameter, or undefined. */
  spec(name: string): ParamSpec | undefined {
    return this.specs.get(name);
  }

  /** The raw target, ignoring smoothing and modulation. */
  target(name: string): number {
    return this.targets.get(name) ?? this.specs.get(name)?.default ?? 0;
  }

  /**
   * Advances smoothing by `frames` and returns the value at the end.
   *
   * A one-pole approach to the target: the coefficient depends only on the
   * sample rate and the spec, so the same call sequence yields the same values
   * in every host.
   */
  advance(name: string, frames: number): number {
    const spec = this.specs.get(name);
    if (!spec) return 0;

    const target = this.targets.get(name) ?? spec.default;
    const smoothingMs = spec.smoothingMs ?? 0;

    if (smoothingMs <= 0 || frames <= 0) {
      this.current.set(name, target);
      return this.get(name);
    }

    const current = this.current.get(name) ?? spec.default;
    const tau = (smoothingMs / 1000) * this.sampleRate;
    // exp(-frames/tau) is the exact one-pole response over the span, rather
    // than a per-sample loop, so splitting a block does not change the result.
    const coefficient = Math.exp(-frames / Math.max(tau, 1));
    const next = target + (current - target) * coefficient;

    // Snap once the remaining distance is inaudible, so a value does not
    // asymptote forever and keep the node from ever being considered idle.
    this.current.set(name, Math.abs(next - target) < 1e-6 ? target : next);
    return this.get(name);
  }

  /** The declared specs, for the inspector and for tests. */
  list(): ParamSpec[] {
    return [...this.specs.values()];
  }

  setSampleRate(rate: number): void {
    this.sampleRate = rate;
  }
}

export function clamp(value: number, min: number, max: number): number {
  if (value < min) return min;
  if (value > max) return max;
  return value;
}
