/**
 * Meter math: converts between ticks and bar:beat:tick.
 *
 * A direct port of `internal/studio/timing/meter.go`, pinned to the Go
 * implementation by the shared fixtures in
 * `internal/studio/timing/testdata/meter.json`.
 */

import type { StudioTimeSignature } from "@/types/studio";
import { PPQ } from "./tempo";

/** Sets the meter from a bar onward. */
export type TimeSignature = StudioTimeSignature;

/**
 * A musical position as a musician reads it: bar 1, beat 1, tick 0 is the start
 * of the song. Bars and beats are 1-based because that is how they appear in
 * every DAW transport and in conversation; converting at the boundary keeps the
 * off-by-one in one place instead of at every call site.
 */
export interface Position {
  bar: number;
  beat: number;
  tick: number;
}

/**
 * Length of one bar in ticks. A denominator of 4 means the beat is a quarter
 * note (PPQ ticks); 8 means an eighth (PPQ/2), and so on.
 */
function barTicks(sig: TimeSignature): number {
  return sig.numerator * beatTicks(sig);
}

function beatTicks(sig: TimeSignature): number {
  // Go integer division. The numerator and denominator are both positive here
  // (the constructor drops non-positive denominators), so trunc == floor.
  return Math.trunc((PPQ * 4) / sig.denominator);
}

/** Equivalent of Go's `sort.Search`. */
function search(n: number, pred: (index: number) => boolean): number {
  let lo = 0;
  let hi = n;
  while (lo < hi) {
    const mid = Math.floor((lo + hi) / 2);
    if (!pred(mid)) {
      lo = mid + 1;
    } else {
      hi = mid;
    }
  }
  return lo;
}

/** Converts between ticks and bar:beat:tick. */
export class MeterMap {
  private readonly sigs: TimeSignature[];
  /** `starts[i]` is the tick at which `sigs[i].bar` begins. */
  private readonly starts: number[];

  /**
   * Like `TempoMap`, this copies, sorts and repairs its input so callers
   * cannot corrupt it and need not pre-sort.
   */
  constructor(signatures: readonly TimeSignature[] = []) {
    let cleaned: TimeSignature[] = [];
    for (const sig of signatures) {
      if (sig.numerator > 0 && sig.denominator > 0 && sig.bar >= 1) {
        cleaned.push({
          bar: sig.bar,
          numerator: sig.numerator,
          denominator: sig.denominator,
        });
      }
    }
    if (cleaned.length === 0) {
      cleaned.push({ bar: 1, numerator: 4, denominator: 4 });
    }
    // Array.prototype.sort is stable per spec, matching sort.SliceStable.
    cleaned.sort((a, b) => (a.bar < b.bar ? -1 : a.bar > b.bar ? 1 : 0));
    if (cleaned[0].bar !== 1) {
      cleaned = [{ bar: 1, numerator: 4, denominator: 4 }, ...cleaned];
    }

    this.sigs = cleaned;
    this.starts = new Array<number>(cleaned.length).fill(0);
    for (let i = 1; i < cleaned.length; i++) {
      const bars = cleaned[i].bar - cleaned[i - 1].bar;
      this.starts[i] = this.starts[i - 1] + bars * barTicks(cleaned[i - 1]);
    }
  }

  /** A copy of the normalized signature list. */
  signatures(): TimeSignature[] {
    return this.sigs.map((sig) => ({ ...sig }));
  }

  /** The signature governing a tick. */
  signatureAt(tick: number): TimeSignature {
    return { ...this.sigs[this.indexAt(tick)] };
  }

  /** Converts a tick to bar:beat:tick. */
  positionAt(tick: number): Position {
    let at = tick;
    if (at < 0) {
      at = 0;
    }
    const i = this.indexAt(at);
    const sig = this.sigs[i];
    const offset = at - this.starts[i];

    const bt = barTicks(sig);
    // `offset` is non-negative (indexAt returns the last signature starting at
    // or before `at`), so Go's truncating `/` and `%` agree with trunc/`%` here.
    const bar = sig.bar + Math.trunc(offset / bt);
    const inBar = offset % bt;

    const beatLen = beatTicks(sig);
    return {
      bar,
      beat: Math.trunc(inBar / beatLen) + 1,
      tick: inBar % beatLen,
    };
  }

  /** The inverse of {@link positionAt}. */
  tickAtPosition(p: Position): number {
    const bar = p.bar < 1 ? 1 : p.bar;
    // Find the signature governing this bar.
    let i = 0;
    for (let k = 0; k < this.sigs.length; k++) {
      if (this.sigs[k].bar <= bar) {
        i = k;
      }
    }
    const sig = this.sigs[i];
    let tick = this.starts[i] + (bar - sig.bar) * barTicks(sig);
    tick += (p.beat - 1) * beatTicks(sig);
    return tick + p.tick;
  }

  /** The tick at which a bar begins. */
  barStartTick(bar: number): number {
    return this.tickAtPosition({ bar, beat: 1, tick: 0 });
  }

  private indexAt(tick: number): number {
    const i = search(this.starts.length, (k) => this.starts[k] > tick) - 1;
    return i < 0 ? 0 : i;
  }
}

/**
 * Renders a position as "bar.beat.tick" with the tick zero-padded to three
 * digits, the convention transports use so the field width does not jump as the
 * value changes.
 */
export function formatPosition(p: Position): string {
  return `${p.bar}.${p.beat}.${String(p.tick).padStart(3, "0")}`;
}

/**
 * Parses "bar", "bar.beat" or "bar.beat.tick". Missing components default to
 * the start of their parent, so "5" means bar 5, beat 1, tick 0 — which is what
 * a user typing a bar number into a transport means.
 *
 * Throws on malformed input, mirroring the Go function's error return.
 */
export function parsePosition(s: string): Position {
  const parts = s.trim().split(".");
  if (parts.length === 0 || parts.length > 3 || parts[0] === "") {
    throw new Error(`invalid position ${JSON.stringify(s)}`);
  }
  const out: Position = { bar: 1, beat: 1, tick: 0 };
  for (let i = 0; i < parts.length; i++) {
    const text = parts[i].trim();
    // Mirror strconv.Atoi: an optional sign then digits, nothing else.
    if (!/^[+-]?\d+$/.test(text)) {
      throw new Error(
        `invalid position ${JSON.stringify(s)}: invalid syntax ${JSON.stringify(text)}`,
      );
    }
    const v = Number.parseInt(text, 10);
    if (i === 0) {
      if (v < 1) {
        throw new Error(
          `invalid position ${JSON.stringify(s)}: bar must be >= 1`,
        );
      }
      out.bar = v;
    } else if (i === 1) {
      if (v < 1) {
        throw new Error(
          `invalid position ${JSON.stringify(s)}: beat must be >= 1`,
        );
      }
      out.beat = v;
    } else {
      if (v < 0) {
        throw new Error(
          `invalid position ${JSON.stringify(s)}: tick must be >= 0`,
        );
      }
      out.tick = v;
    }
  }
  return out;
}
