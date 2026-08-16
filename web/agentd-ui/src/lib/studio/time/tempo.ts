/**
 * Tempo math: converts between ticks and seconds across tempo changes and
 * ramps.
 *
 * This is a direct port of `internal/studio/timing/tempo.go`. The two
 * implementations are pinned together by the shared fixtures in
 * `internal/studio/timing/testdata/`, which both test suites execute. Keep the
 * algorithms identical — an approximation here is audible as notes landing a
 * few milliseconds away from where the Go engine put them.
 */

import type { StudioCurve, StudioTempoEvent } from "@/types/studio";

/** Ticks per quarter note. Matches `timing.PPQ` and `STUDIO_PPQ`. */
export const PPQ = 960;

/** How a tempo is reached from the previous event. */
export type Curve = StudioCurve;

/** Sets the tempo from a tick onward. */
export type TempoEvent = StudioTempoEvent;

/** Jumps to the new tempo at the event tick. */
export const CURVE_STEP: Curve = "step";
/** Ramps linearly in BPM from the previous event to this one. */
export const CURVE_LINEAR: Curve = "linear";

/**
 * Used when a tempo map is empty. The model rejects an empty map, but this
 * module must stay total: a malformed document should not make the transport
 * divide by zero.
 */
const DEFAULT_BPM = 120.0;

/**
 * Rounds half away from zero, matching Go's `math.Round`.
 *
 * JavaScript's `Math.round` rounds halves toward +Infinity, so `Math.round(-0.5)`
 * is `-0` where Go's `math.Round(-0.5)` is `-1`. Every place the Go code calls
 * `math.Round` goes through here instead.
 */
export function roundHalfAwayFromZero(v: number): number {
  return v < 0 ? -Math.round(-v) : Math.round(v);
}

/**
 * Equivalent of Go's `sort.Search`: the smallest index in `[0, n)` for which
 * `pred` is true, or `n` when none is.
 */
function search(n: number, pred: (index: number) => boolean): number {
  let lo = 0;
  let hi = n;
  while (lo < hi) {
    // Both bounds are non-negative, so floor and trunc agree.
    const mid = Math.floor((lo + hi) / 2);
    if (!pred(mid)) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

function approxEqual(a: number, b: number): boolean {
  return Math.abs(a - b) < 1e-12;
}

function lerpBPM(from: TempoEvent, to: TempoEvent, tick: number): number {
  const span = to.tick - from.tick;
  if (span <= 0) {
    return to.bpm;
  }
  let x = (tick - from.tick) / span;
  if (x < 0) {
    x = 0;
  } else if (x > 1) {
    x = 1;
  }
  return from.bpm + (to.bpm - from.bpm) * x;
}

/**
 * Elapsed time from `from.tick` to `tick`, where `tick` lies within the segment
 * ending at `to`.
 *
 * For a step segment the tempo is constant. For a linear ramp the tempo is
 * b(x) = b0 + (b1-b0)x over the segment, and elapsed time is the integral of
 * 60/b(x) dx scaled by the segment's beat length:
 *
 *   t(x) = (60 * beats / (b1-b0)) * ln( (b0 + (b1-b0)x) / b0 )
 *
 * The average-BPM and midpoint approximations are close for gentle ramps and
 * drift audibly over a long accelerando.
 */
function segmentSeconds(
  from: TempoEvent,
  to: TempoEvent,
  tick: number,
): number {
  const span = to.tick - from.tick;
  if (span <= 0) {
    return 0;
  }
  let at = tick;
  if (at > to.tick) {
    at = to.tick;
  }
  const beatsTotal = span / PPQ;
  const x = (at - from.tick) / span;

  if (to.curve !== CURVE_LINEAR || approxEqual(from.bpm, to.bpm)) {
    // Step, or a "ramp" whose endpoints match: the exact formula has a
    // removable singularity at b1 == b0, so take the constant-tempo form.
    return (beatsTotal * x * 60.0) / from.bpm;
  }

  const delta = to.bpm - from.bpm;
  return (
    ((60.0 * beatsTotal) / delta) * Math.log((from.bpm + delta * x) / from.bpm)
  );
}

/**
 * Inverts {@link segmentSeconds} within a linear ramp: given elapsed seconds
 * from the segment start, returns the tick offset.
 *
 * Inverting t(x) gives x = (b0 * (exp(t*delta / (60*beats)) - 1)) / delta.
 */
function rampTicksForSeconds(
  from: TempoEvent,
  to: TempoEvent,
  seconds: number,
): number {
  const span = to.tick - from.tick;
  if (span <= 0) {
    return 0;
  }
  const beatsTotal = span / PPQ;
  if (approxEqual(from.bpm, to.bpm)) {
    return ((seconds * from.bpm) / 60.0) * PPQ;
  }
  const delta = to.bpm - from.bpm;
  const x =
    (from.bpm * (Math.exp((seconds * delta) / (60.0 * beatsTotal)) - 1)) /
    delta;
  return x * span;
}

/**
 * Converts ticks to seconds and back across tempo changes and ramps.
 *
 * Construction precomputes the elapsed seconds at each event, so a lookup is a
 * binary search plus one segment evaluation rather than a walk from the start.
 * Playback queries this per block, and a long song with many tempo changes
 * would otherwise get slower the further into it you are.
 */
export class TempoMap {
  private readonly evs: TempoEvent[];
  /** `starts[i]` is the elapsed time at `evs[i].tick`. */
  private readonly starts: number[];

  /**
   * Events are copied, repaired and sorted, so callers need not pre-sort and
   * cannot mutate the map afterwards.
   */
  constructor(events: readonly TempoEvent[] = []) {
    const cleaned: TempoEvent[] = [];
    for (const ev of events) {
      if (ev.bpm > 0) {
        cleaned.push({
          tick: ev.tick,
          bpm: ev.bpm,
          curve: ev.curve === CURVE_LINEAR ? CURVE_LINEAR : CURVE_STEP,
        });
      }
    }
    if (cleaned.length === 0) {
      cleaned.push({ tick: 0, bpm: DEFAULT_BPM, curve: CURVE_STEP });
    }
    // Array.prototype.sort is stable per spec, matching sort.SliceStable.
    cleaned.sort((a, b) => (a.tick < b.tick ? -1 : a.tick > b.tick ? 1 : 0));

    this.evs = cleaned;
    this.starts = new Array<number>(cleaned.length).fill(0);
    for (let i = 1; i < cleaned.length; i++) {
      this.starts[i] =
        this.starts[i - 1] +
        segmentSeconds(cleaned[i - 1], cleaned[i], cleaned[i].tick);
    }
  }

  /** A copy of the normalized event list. */
  events(): TempoEvent[] {
    return this.evs.map((ev) => ({ ...ev }));
  }

  /** The instantaneous tempo at a tick. */
  bpmAt(tick: number): number {
    const i = this.indexAt(tick);
    const next = i + 1;
    if (next >= this.evs.length || this.evs[next].curve !== CURVE_LINEAR) {
      return this.evs[i].bpm;
    }
    return lerpBPM(this.evs[i], this.evs[next], tick);
  }

  /**
   * Elapsed seconds at a tick. Ticks before the first event extrapolate at the
   * first tempo, which is what a count-in or pre-roll needs.
   */
  secondsAt(tick: number): number {
    if (tick < this.evs[0].tick) {
      const beats = (tick - this.evs[0].tick) / PPQ;
      return (beats * 60.0) / this.evs[0].bpm;
    }
    const i = this.indexAt(tick);
    if (i + 1 < this.evs.length) {
      return (
        this.starts[i] + segmentSeconds(this.evs[i], this.evs[i + 1], tick)
      );
    }
    // Past the last event the tempo is constant.
    const beats = (tick - this.evs[i].tick) / PPQ;
    return this.starts[i] + (beats * 60.0) / this.evs[i].bpm;
  }

  /** The inverse of {@link secondsAt}. */
  tickAt(seconds: number): number {
    if (seconds < 0) {
      return (seconds / 60.0) * this.evs[0].bpm * PPQ;
    }
    // Find the last event starting at or before `seconds`.
    let i = search(this.starts.length, (k) => this.starts[k] > seconds) - 1;
    if (i < 0) {
      i = 0;
    }
    const rest = seconds - this.starts[i];

    if (i + 1 < this.evs.length && this.evs[i + 1].curve === CURVE_LINEAR) {
      return (
        this.evs[i].tick +
        rampTicksForSeconds(this.evs[i], this.evs[i + 1], rest)
      );
    }
    return this.evs[i].tick + ((rest * this.evs[i].bpm) / 60.0) * PPQ;
  }

  /**
   * Converts a tick to a sample position, rounding to nearest. The engine
   * schedules on integer samples, so the rounding belongs here rather than at
   * each call site where it would be applied inconsistently.
   */
  samplesAt(tick: number, sampleRate: number): number {
    return roundHalfAwayFromZero(this.secondsAt(tick) * sampleRate);
  }

  /** The inverse of {@link samplesAt}. */
  tickAtSample(sample: number, sampleRate: number): number {
    return this.tickAt(sample / sampleRate);
  }

  /** Index of the last event at or before `tick`. */
  private indexAt(tick: number): number {
    const i = search(this.evs.length, (k) => this.evs[k].tick > tick) - 1;
    return i < 0 ? 0 : i;
  }
}
