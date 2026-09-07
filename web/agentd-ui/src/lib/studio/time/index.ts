/**
 * Studio time model: musical time (ticks, bars, beats) to real time (seconds,
 * samples) and back.
 *
 * This is the TypeScript mirror of Go's `internal/studio/timing`. Both are
 * exercised by the shared fixtures in `internal/studio/timing/testdata/`; see
 * that directory's README before changing an algorithm here.
 */

export {
  PPQ,
  CURVE_LINEAR,
  CURVE_STEP,
  TempoMap,
  roundHalfAwayFromZero,
} from "./tempo";
export type { Curve, TempoEvent } from "./tempo";

export { MeterMap, formatPosition, parsePosition } from "./meter";
export type { Position, TimeSignature } from "./meter";

export {
  gridTicks,
  humanize,
  quantize,
  snapTick,
  snapTickDown,
} from "./quantize";
