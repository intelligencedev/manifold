// The Studio audio kernels, in AssemblyScript, compiled to WASM SIMD.
//
// Built by scripts/studio/build-kernel.mjs into a base64 blob at
// src/lib/studio/engine/kernel/wasmBinary.ts. This file is NOT part of the app's
// TypeScript project: it is AssemblyScript, which shares TypeScript's syntax and
// almost none of its semantics.
//
// Every kernel here is **element-wise**, and that is a hard rule rather than a
// coincidence. Output element i depends only on input element i, so computing
// four lanes at once performs exactly the same IEEE-754 operations in exactly
// the same order as the scalar loop, and the results are bit-identical. A
// horizontal sum is not: vectorising `total += x[i]` reassociates the additions,
// float addition is not associative, and the answer changes in the last bits.
//
// That is why the fan-in summing loop is the first kernel and the meter's RMS is
// not. A kernel whose SIMD and scalar forms disagree cannot be checked by the
// parity test, and a kernel that cannot be checked has no business in the audio
// path. Reductions can come later, behind their own tolerance-based test and
// their own decision about which implementation the goldens use.
//
// No fused multiply-add anywhere. WASM's SIMD proposal has no FMA, but if a
// future toolchain offers one it must not be used here: FMA keeps more
// intermediate precision than a separate multiply and add, which is *better*
// arithmetic and would still break bit-parity with the scalar reference.

/** Start of the region the host may use. Everything below belongs to the module. */
export function arenaBase(): usize {
  return __heap_base;
}

/**
 * dst[i] += src[i]
 *
 * The fan-in summing loop: every node with more than one incoming edge runs
 * this, every block. With twenty tracks into a bus it is the single hottest
 * loop in the mixer, and it is memory-bound, so the win comes from moving 16
 * bytes per instruction rather than from the arithmetic.
 */
export function add(dst: usize, src: usize, count: i32): void {
  let i = 0;
  const wide = count & ~3;
  for (; i < wide; i += 4) {
    const offset = (<usize>i) << 2;
    v128.store(
      dst + offset,
      f32x4.add(v128.load(dst + offset), v128.load(src + offset)),
    );
  }
  // The tail: up to three frames the vector loop could not cover. Blocks are
  // powers of two so this is usually dead, but a slice split at an event
  // boundary is any length at all.
  for (; i < count; i++) {
    const offset = (<usize>i) << 2;
    store<f32>(dst + offset, load<f32>(dst + offset) + load<f32>(src + offset));
  }
}

/**
 * dst[i] += src[i] * gain
 *
 * Voice-mix accumulate: a send, or a voice summed into its channel with a
 * per-voice level. Written as multiply-then-add in that order, matching the
 * scalar reference operation for operation.
 */
export function addScaled(dst: usize, src: usize, gain: f32, count: i32): void {
  let i = 0;
  const wide = count & ~3;
  const g = f32x4.splat(gain);
  for (; i < wide; i += 4) {
    const offset = (<usize>i) << 2;
    v128.store(
      dst + offset,
      f32x4.add(v128.load(dst + offset), f32x4.mul(v128.load(src + offset), g)),
    );
  }
  for (; i < count; i++) {
    const offset = (<usize>i) << 2;
    store<f32>(
      dst + offset,
      load<f32>(dst + offset) + load<f32>(src + offset) * gain,
    );
  }
}

/**
 * dst[i] *= gain
 *
 * A block-constant gain. The per-sample smoothed fader in mix.channel does not
 * use this — its gain changes every sample by design, because a fader that
 * steps once per block clicks 375 times a second while being dragged.
 */
export function scale(dst: usize, gain: f32, count: i32): void {
  let i = 0;
  const wide = count & ~3;
  const g = f32x4.splat(gain);
  for (; i < wide; i += 4) {
    const offset = (<usize>i) << 2;
    v128.store(dst + offset, f32x4.mul(v128.load(dst + offset), g));
  }
  for (; i < count; i++) {
    const offset = (<usize>i) << 2;
    store<f32>(dst + offset, load<f32>(dst + offset) * gain);
  }
}

/** dst[i] = src[i] * gain */
export function scaleInto(dst: usize, src: usize, gain: f32, count: i32): void {
  let i = 0;
  const wide = count & ~3;
  const g = f32x4.splat(gain);
  for (; i < wide; i += 4) {
    const offset = (<usize>i) << 2;
    v128.store(dst + offset, f32x4.mul(v128.load(src + offset), g));
  }
  for (; i < count; i++) {
    const offset = (<usize>i) << 2;
    store<f32>(dst + offset, load<f32>(src + offset) * gain);
  }
}

/**
 * Largest |dst[i]|.
 *
 * A reduction, and included anyway because `max` is exact and associative:
 * reassociating it cannot change the answer, unlike a sum. The horizontal fold
 * at the end is therefore bit-identical to the scalar loop too.
 *
 * **pmax, not max.** They differ only on NaN, and that difference is the whole
 * problem: `f32x4.max` propagates NaN, while the scalar reference tests
 * `magnitude > peak`, which is false for NaN and therefore skips it. Using
 * `max` here would make a single NaN sample turn a meter reading into NaN on
 * SIMD hosts and leave it correct on scalar ones — a divergence that only
 * appears on damaged audio, which is exactly when a meter matters most.
 * `pmax(a, b)` is defined as `a < b ? b : a`, which is the same expression the
 * scalar loop evaluates, NaN included.
 *
 * The horizontal fold is written as explicit comparisons for the same reason:
 * AssemblyScript's `max<f32>` is fmax, which does not share this behaviour.
 */
export function peak(dst: usize, count: i32): f32 {
  let i = 0;
  const wide = count & ~3;
  let acc = f32x4.splat(0);
  const mask = f32x4.splat(-0.0);

  for (; i < wide; i += 4) {
    // andnot with -0.0 clears the sign bit, which is absolute value without a
    // branch or a comparison.
    acc = f32x4.pmax(
      acc,
      v128.andnot(v128.load(dst + ((<usize>i) << 2)), mask),
    );
  }

  let result = f32x4.extract_lane(acc, 0);
  const lane1 = f32x4.extract_lane(acc, 1);
  if (lane1 > result) result = lane1;
  const lane2 = f32x4.extract_lane(acc, 2);
  if (lane2 > result) result = lane2;
  const lane3 = f32x4.extract_lane(acc, 3);
  if (lane3 > result) result = lane3;

  for (; i < count; i++) {
    const magnitude = abs<f32>(load<f32>(dst + ((<usize>i) << 2)));
    if (magnitude > result) result = magnitude;
  }
  return result;
}
