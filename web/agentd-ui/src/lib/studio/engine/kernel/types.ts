/**
 * The kernel seam.
 *
 * Two implementations of the same small set of loops: scalar TypeScript, which
 * is the reference and always available, and WASM SIMD, which is faster where
 * the host supports it. Everything hot in the mixer eventually goes through
 * here.
 *
 * **This exists in Phase 2 rather than Phase 12 on purpose.** A kernel boundary
 * is architectural, not a tuning knob, and the reason is visible in `alloc`
 * below: the SIMD path can only operate on memory the WASM module owns, so the
 * decision reaches all the way back to how the compiler allocates program
 * buffers. Retrofitting that after ten phases of assuming `new Float32Array` is
 * how this kind of plan fails.
 *
 * Every operation here is bit-identical between the two implementations, and
 * the parity test enforces it. That is a constraint on what may be added, not a
 * happy accident — see the header of `wasm/studio-kernel.ts` for which loops
 * qualify and why a horizontal sum does not.
 */
export interface Kernel {
  readonly name: KernelName;

  /**
   * Allocates a buffer this kernel can work on directly.
   *
   * The scalar kernel returns an ordinary `Float32Array`. The SIMD kernel
   * returns a view into its own linear memory, because WASM cannot address
   * anything else.
   *
   * Returns null when it cannot serve the request — an exhausted arena, most
   * likely. Callers fall back to a plain array, which stays correct: every
   * operation below checks whether its buffers are reachable and quietly runs
   * the scalar path when they are not.
   */
  alloc(length: number): Float32Array | null;

  /**
   * Starts a new allocation generation, releasing the one before last.
   *
   * The arena is a bump allocator with no per-buffer free, because tracking
   * individual lifetimes in the audio path is not worth it. Programs are the
   * natural unit instead: the compiler calls this before allocating, and the
   * kernel hands out a region distinct from the one the currently-playing
   * program is using.
   *
   * Two generations stay live because that is exactly how many programs can
   * exist at once — the engine swaps at a block boundary, so the outgoing
   * program is still rendering while the incoming one is being built. Releasing
   * on every compile would hand the running program's buffers to its
   * replacement, mid-block.
   */
  beginProgram(): void;

  /** dst[i] += src[i], over [from, to). The fan-in summing loop. */
  add(dst: Float32Array, src: Float32Array, from: number, to: number): void;

  /** dst[i] += src[i] * gain. Voice-mix accumulate. */
  addScaled(
    dst: Float32Array,
    src: Float32Array,
    gain: number,
    from: number,
    to: number,
  ): void;

  /** dst[i] *= gain. */
  scale(dst: Float32Array, gain: number, from: number, to: number): void;

  /** dst[i] = src[i] * gain. */
  scaleInto(
    dst: Float32Array,
    src: Float32Array,
    gain: number,
    from: number,
    to: number,
  ): void;

  /** Largest |src[i]|. A reduction, but `max` is exact, so parity holds. */
  peak(src: Float32Array, from: number, to: number): number;
}

export type KernelName = "scalar" | "wasm-simd";
