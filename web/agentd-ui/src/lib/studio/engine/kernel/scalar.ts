import type { Kernel } from "./types";

/**
 * The reference implementation.
 *
 * Plain loops, no cleverness. Two things depend on this staying dull: the
 * goldens are rendered with it, so its arithmetic defines what "correct" means
 * for the whole engine; and the parity test asserts the SIMD kernel matches it
 * bit for bit, which is only meaningful if this side is the obvious reading of
 * the operation.
 *
 * So resist optimising it. Unrolling these loops or reassociating them would
 * either change the goldens or break parity, and would buy nothing the SIMD
 * kernel does not already buy where it is available.
 *
 * **Gains are rounded to f32 before use.** A JavaScript number is a double, so
 * `src[i] * gain` multiplies an f32 sample by an f64 gain at f64 precision and
 * rounds once, on the store. The SIMD kernel cannot do that — `f32x4.mul` has no
 * f64 operand — so it rounds the gain first and multiplies at f32. The two
 * disagree in the last bit, which the parity test caught. `Math.fround` here
 * makes the reference model the arithmetic the buffers actually hold, and f32 is
 * the honest contract for a kernel operating on `Float32Array`.
 */
export const scalarKernel: Kernel = {
  name: "scalar",

  alloc(length: number): Float32Array {
    return new Float32Array(length);
  },

  // Nothing to do: the collector owns these buffers, and a program that is no
  // longer referenced is already reclaimable.
  beginProgram() {},

  add(dst, src, from, to) {
    for (let i = from; i < to; i++) dst[i] += src[i];
  },

  addScaled(dst, src, gain, from, to) {
    const g = Math.fround(gain);
    for (let i = from; i < to; i++) dst[i] += Math.fround(src[i] * g);
  },

  scale(dst, gain, from, to) {
    const g = Math.fround(gain);
    for (let i = from; i < to; i++) dst[i] = Math.fround(dst[i] * g);
  },

  scaleInto(dst, src, gain, from, to) {
    const g = Math.fround(gain);
    for (let i = from; i < to; i++) dst[i] = Math.fround(src[i] * g);
  },

  peak(src, from, to) {
    let peak = 0;
    for (let i = from; i < to; i++) {
      const magnitude = Math.abs(src[i]);
      if (magnitude > peak) peak = magnitude;
    }
    return peak;
  },
};
