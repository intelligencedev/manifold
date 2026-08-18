import { scalarKernel } from "./scalar";
import type { Kernel } from "./types";
import { KERNEL_WASM_BASE64 } from "./wasmBinary";

/**
 * The WASM SIMD kernel.
 *
 * Two things make this safe to drop in beside the scalar kernel.
 *
 * **Buffers must live in WASM memory.** The module addresses its own linear
 * memory and nothing else, so `alloc` hands out views into an arena carved from
 * it. Anything allocated elsewhere is unreachable, so every operation checks
 * `buffer === memory.buffer` and runs the scalar path when the check fails.
 * That turns "the caller must remember to allocate correctly" — which someone
 * eventually will not — into a local, cheap, always-correct decision.
 *
 * **The arena never grows.** `memory.grow` detaches every existing view, and a
 * detached `Float32Array` throws on access. Growing while a program is mid-block
 * would therefore be an audible crash rather than a slow path, so the arena is
 * reserved once at load and exhaustion is reported by returning null instead.
 *
 * **The arena is split in two halves that alternate per program.** A bump
 * allocator with no free would otherwise leak a program's worth of buffers on
 * every graph edit, and a long session would quietly slide onto the scalar path
 * once it ran out. Two halves are enough because at most two programs are ever
 * live at once: the engine swaps at a block boundary, so the outgoing program
 * is still rendering while its replacement is being built.
 */

/**
 * Arena size.
 *
 * A block buffer is 128 frames × 4 B = 512 B per channel, and a large project's
 * program is a few hundred of them, so this is roughly two orders of magnitude
 * more than a session needs. It is reserved address space, not resident memory:
 * the pages are committed by the host as they are touched.
 */
const ARENA_BYTES = 4 * 1024 * 1024;

/** Alternating halves, so a compile never reuses the running program's memory. */
const HALF_BYTES = ARENA_BYTES / 2;

/** WASM allocates in 64 KiB pages. */
const PAGE_BYTES = 65536;

interface KernelExports {
  memory: WebAssembly.Memory;
  arenaBase(): number;
  add(dst: number, src: number, count: number): void;
  addScaled(dst: number, src: number, gain: number, count: number): void;
  scale(dst: number, gain: number, count: number): void;
  scaleInto(dst: number, src: number, gain: number, count: number): void;
  peak(src: number, count: number): number;
}

/**
 * A WASM module compiled from a base64 string.
 *
 * Synchronous instantiation, which `WebAssembly.Instance` allows only for small
 * modules — this one is under a kilobyte, well inside the limit that applies on
 * the main thread. Being synchronous matters: the audio worklet builds its
 * program inside a message handler and cannot await anything, so an async kernel
 * would have to be threaded through the whole compile path or would silently
 * miss the first program.
 */
export function createWasmKernel(): Kernel | null {
  let exports: KernelExports;
  let memory: WebAssembly.Memory;

  try {
    const bytes = decodeBase64(KERNEL_WASM_BASE64);
    const module = new WebAssembly.Module(bytes);
    const instance = new WebAssembly.Instance(module, {});
    exports = instance.exports as unknown as KernelExports;
    memory = exports.memory;

    // The module starts at zero pages and the host owns every page after that.
    const needed = Math.ceil((exports.arenaBase() + ARENA_BYTES) / PAGE_BYTES);
    const have = memory.buffer.byteLength / PAGE_BYTES;
    if (needed > have) memory.grow(needed - have);
  } catch {
    // A host without SIMD rejects the module at compile time, which is the
    // feature detection: there is no need to probe separately for a capability
    // the real module either accepts or does not.
    return null;
  }

  // 16-byte aligned so the first allocation in each half is aligned too.
  const base = (exports.arenaBase() + 15) & ~15;
  let half = 0;
  let next = base;
  let limit = base + HALF_BYTES;

  /** True when a view is reachable from WASM. */
  const resident = (buffer: Float32Array) => buffer.buffer === memory.buffer;

  const kernel: Kernel = {
    name: "wasm-simd",

    beginProgram(): void {
      half ^= 1;
      next = base + half * HALF_BYTES;
      limit = next + HALF_BYTES;
    },

    alloc(length: number): Float32Array | null {
      // 16-byte alignment, so every vector load in the module is aligned and the
      // first four samples of a buffer sit in one register.
      const start = (next + 15) & ~15;
      const end = start + length * 4;
      // Exhaustion is not an error. The caller allocates an ordinary array and
      // every operation below then takes the scalar path, which is slower and
      // exactly as correct.
      if (end > limit) return null;
      next = end;
      return new Float32Array(memory.buffer, start, length);
    },

    add(dst, src, from, to) {
      if (!resident(dst) || !resident(src)) {
        scalarKernel.add(dst, src, from, to);
        return;
      }
      exports.add(
        dst.byteOffset + from * 4,
        src.byteOffset + from * 4,
        to - from,
      );
    },

    addScaled(dst, src, gain, from, to) {
      if (!resident(dst) || !resident(src)) {
        scalarKernel.addScaled(dst, src, gain, from, to);
        return;
      }
      exports.addScaled(
        dst.byteOffset + from * 4,
        src.byteOffset + from * 4,
        gain,
        to - from,
      );
    },

    scale(dst, gain, from, to) {
      if (!resident(dst)) {
        scalarKernel.scale(dst, gain, from, to);
        return;
      }
      exports.scale(dst.byteOffset + from * 4, gain, to - from);
    },

    scaleInto(dst, src, gain, from, to) {
      if (!resident(dst) || !resident(src)) {
        scalarKernel.scaleInto(dst, src, gain, from, to);
        return;
      }
      exports.scaleInto(
        dst.byteOffset + from * 4,
        src.byteOffset + from * 4,
        gain,
        to - from,
      );
    },

    peak(src, from, to) {
      if (!resident(src)) return scalarKernel.peak(src, from, to);
      return exports.peak(src.byteOffset + from * 4, to - from);
    },
  };

  return kernel;
}

const BASE64_ALPHABET =
  "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

/**
 * base64 to bytes, without `atob`.
 *
 * Decoded by hand because of where this runs. **`atob` is `undefined` inside
 * `AudioWorkletGlobalScope`** — measured in WKWebView on 2026-08-17, where the
 * scope reports `atob=undefined`, `Buffer=undefined`, `TextDecoder=function`.
 * The worklet is the realtime path, the one the SIMD kernel exists for, so an
 * `atob` here is not a portability nicety: it is the difference between SIMD
 * audio and scalar audio on the flagship host.
 *
 * And it would not have failed loudly. `createWasmKernel` catches, returns null,
 * and the engine runs scalar forever while every test on the main thread —
 * where `atob` does exist — reports SIMD working perfectly. The worklet now
 * reports its resolved kernel in the `loaded` message so this stays visible.
 */
function decodeBase64(text: string): Uint8Array<ArrayBuffer> {
  const clean = text.endsWith("==")
    ? text.slice(0, -2)
    : text.endsWith("=")
      ? text.slice(0, -1)
      : text;
  const length = Math.floor((clean.length * 3) / 4);

  // Backed by an explicit ArrayBuffer rather than `new Uint8Array(length)`:
  // TypeScript 5.9 parameterises typed arrays by their buffer type, and the
  // default is the wider ArrayBufferLike, which WebAssembly.Module rejects.
  const bytes = new Uint8Array(new ArrayBuffer(length));

  let accumulator = 0;
  let bitsHeld = 0;
  let at = 0;
  for (let i = 0; i < clean.length; i++) {
    const value = BASE64_ALPHABET.indexOf(clean[i]);
    if (value < 0) continue;
    accumulator = (accumulator << 6) | value;
    bitsHeld += 6;
    if (bitsHeld >= 8) {
      bitsHeld -= 8;
      bytes[at++] = (accumulator >> bitsHeld) & 0xff;
    }
  }
  return bytes;
}
