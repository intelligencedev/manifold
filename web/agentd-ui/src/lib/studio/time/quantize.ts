/**
 * Grid, snapping and quantization helpers.
 *
 * A direct port of `internal/studio/timing/quantize.go`, pinned to the Go
 * implementation by `internal/studio/timing/testdata/quantize.json`.
 */

import { PPQ, roundHalfAwayFromZero } from "./tempo";

/**
 * Tick length of a grid division.
 *
 * `division` is the note denominator (4 = quarter, 8 = eighth, 16 = sixteenth).
 * Triplets divide the beat into three, dotted lengthen it by half.
 */
export function gridTicks(
  division: number,
  triplet = false,
  dotted = false,
): number {
  let div = division;
  if (div <= 0) {
    div = 4;
  }
  // Go integer division throughout; every operand here is positive, so trunc
  // and floor agree and trunc states the Go semantics directly.
  let ticks = Math.trunc((PPQ * 4) / div);
  if (triplet) {
    ticks = Math.trunc((ticks * 2) / 3);
  }
  if (dotted) {
    ticks = Math.trunc((ticks * 3) / 2);
  }
  if (ticks < 1) {
    return 1;
  }
  return ticks;
}

/** Rounds a tick to the nearest grid line. */
export function snapTick(tick: number, grid: number): number {
  if (grid <= 0) {
    return tick;
  }
  // Go's math.Round rounds halves away from zero, unlike Math.round.
  return roundHalfAwayFromZero(tick / grid) * grid;
}

/**
 * Rounds a tick down to the grid line at or before it. Drawing a clip or note
 * uses this rather than nearest, because a user clicking inside a grid cell
 * means that cell, not the nearer boundary.
 */
export function snapTickDown(tick: number, grid: number): number {
  if (grid <= 0) {
    return tick;
  }
  // Go's `/` truncates toward zero, so Math.trunc — not Math.floor — is the
  // faithful port. The explicit decrement below is what turns truncation into
  // flooring for negative ticks, exactly as the Go code does; using
  // Math.floor here would double-apply that correction.
  let q = Math.trunc(tick / grid);
  if (tick < 0 && tick % grid !== 0) {
    q--;
  }
  return q * grid;
}

function clampRange(v: number, lo: number, hi: number): number {
  if (v < lo) {
    return lo;
  }
  if (v > hi) {
    return hi;
  }
  return v;
}

function clamp01(v: number): number {
  return clampRange(v, 0, 1);
}

/**
 * Moves a tick toward the grid by `strength` (0 = unchanged, 1 = fully
 * snapped), then applies `swing`.
 *
 * Partial strength exists because fully quantized MIDI sounds mechanical; 0.5
 * halves the timing error while keeping the performance's feel. Swing delays
 * every second grid position, which is what turns straight eighths into a
 * shuffle.
 *
 * `swing` is -1..1: 0 is straight, positive delays the off-beat, negative
 * pushes it early. At 1.0 the off-beat lands two-thirds of the way through the
 * pair, the conventional triplet feel.
 */
export function quantize(
  tick: number,
  grid: number,
  strength: number,
  swing: number,
): number {
  if (grid <= 0) {
    return tick;
  }
  const str = clamp01(strength);
  const sw = clampRange(swing, -1, 1);

  let snapped = snapTick(tick, grid);
  if (sw !== 0) {
    // Offset only the odd grid positions: those are the off-beats of each pair,
    // and swinging the down-beats too would just shift the whole part.
    // `snapped` is an exact multiple of `grid`, and Go's `/` and `%` both
    // truncate toward zero, matching Math.trunc and JS `%` for negatives.
    const index = Math.trunc(snapped / grid);
    if (index % 2 !== 0) {
      snapped += roundHalfAwayFromZero((grid * sw) / 3.0);
    }
  }

  const moved = tick + (snapped - tick) * str;
  return roundHalfAwayFromZero(moved);
}

/**
 * A deterministic timing offset in ticks for a note, given a seeded random
 * source. It is deliberately not driven by a global RNG: the engine's golden
 * renders require the same document and seed to produce the same output, so
 * randomness must be injected rather than ambient.
 */
export function humanize(rng: () => number, amountTicks: number): number {
  if (amountTicks <= 0) {
    return 0;
  }
  // rng returns [0,1); map to [-1,1].
  return roundHalfAwayFromZero((rng() * 2 - 1) * amountTicks);
}
