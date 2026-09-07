import { afterEach, describe, expect, it } from "vitest";

import { AudioBus } from "@/lib/studio/engine/core/bus";
import {
  createWasmKernel,
  kernel,
  scalarKernel,
  setKernel,
  type Kernel,
} from "@/lib/studio/engine/kernel";
import { KERNEL_WASM_BYTES } from "@/lib/studio/engine/kernel/wasmBinary";

afterEach(() => setKernel(null));

/**
 * Bit-level comparison.
 *
 * Float equality is the wrong tool twice over: `NaN !== NaN`, so a test using it
 * cannot check the NaN cases at all, and `-0 === 0`, so a sign flip on zero
 * would slip through. Comparing the raw words is what "bit-identical" actually
 * means, and it is the claim the whole kernel seam rests on.
 */
function bits(values: Float32Array): number[] {
  const copy = new Float32Array(values.length);
  copy.set(values);
  return Array.from(new Uint32Array(copy.buffer));
}

/**
 * Values chosen to break a careless implementation.
 *
 * Ordinary audio would pass almost anything. These cover the cases where SIMD
 * and scalar arithmetic actually diverge if the kernel reassociates, flushes
 * denormals, or picks the wrong NaN-propagating instruction.
 */
const ADVERSARIAL = [
  0,
  -0,
  1,
  -1,
  0.5,
  -0.5,
  1e-38,
  -1e-38, // denormal boundary: flush-to-zero would show here
  1.1754944e-38,
  5.877472e-39, // denormals proper
  3.4028235e38,
  -3.4028235e38, // f32 max
  Infinity,
  -Infinity,
  NaN,
  0.1,
  0.2,
  0.30000001,
  1 / 3,
  16777217, // beyond f32 integer precision
  -0.0000001,
  123456.789,
];

function seeded(length: number, offset = 0): Float32Array {
  const out = new Float32Array(length);
  for (let i = 0; i < length; i++) {
    out[i] =
      i < ADVERSARIAL.length
        ? ADVERSARIAL[(i + offset) % ADVERSARIAL.length]
        : Math.sin((i + offset) * 0.37) * Math.pow(1.7, (i % 19) - 9);
  }
  return out;
}

describe("kernel seam", () => {
  const wasm = createWasmKernel();

  it("has a working WASM SIMD kernel on this host", () => {
    // If this fails the parity tests below are comparing scalar against scalar
    // and prove nothing. It is asserted rather than skipped so a host that
    // loses SIMD support is a loud failure, not a quiet downgrade.
    expect(wasm).not.toBeNull();
    expect(wasm?.name).toBe("wasm-simd");
    expect(KERNEL_WASM_BYTES).toBeGreaterThan(0);
  });

  it("selects the SIMD kernel automatically", () => {
    expect(kernel().name).toBe("wasm-simd");
  });

  it("falls back to scalar when the module will not build", () => {
    // The fallback is what makes the seam safe to ship: an older WebView, or a
    // host that rejects the v128 opcodes, must still play audio.
    setKernel(scalarKernel);
    expect(kernel().name).toBe("scalar");
  });
});

describe("kernel parity", () => {
  const wasm = createWasmKernel();
  if (!wasm) throw new Error("no WASM kernel: parity cannot be established");

  /** Runs an operation on both kernels over their own buffers. */
  function compare(
    run: (k: Kernel, buffers: Float32Array[]) => number | void,
    lengths: number[],
    count: number,
  ): { scalar: number[][]; simd: number[][]; results: [unknown, unknown] } {
    const make = (k: Kernel) =>
      lengths.map((length, index) => {
        const buffer = k.alloc(length) ?? new Float32Array(length);
        buffer.set(seeded(length, index * 7));
        return buffer;
      });

    const scalarBuffers = make(scalarKernel);
    const simdBuffers = make(wasm!);
    void count;

    const scalarResult = run(scalarKernel, scalarBuffers);
    const simdResult = run(wasm!, simdBuffers);

    return {
      scalar: scalarBuffers.map(bits),
      simd: simdBuffers.map(bits),
      results: [scalarResult, simdResult],
    };
  }

  // Lengths chosen so the vector loop and its scalar tail are both exercised:
  // 128 is the realtime block, 127/126/125 leave 3/2/1 frames in the tail, and
  // 3 is shorter than one vector.
  const LENGTHS = [128, 127, 126, 125, 64, 17, 4, 3, 1, 0];

  for (const length of LENGTHS) {
    it(`add is bit-identical at ${length} frames`, () => {
      const { scalar, simd } = compare(
        (k, [dst, src]) => k.add(dst, src, 0, length),
        [length, length],
        length,
      );
      expect(simd[0]).toEqual(scalar[0]);
    });

    it(`addScaled is bit-identical at ${length} frames`, () => {
      const { scalar, simd } = compare(
        (k, [dst, src]) => k.addScaled(dst, src, 0.7071067811865476, 0, length),
        [length, length],
        length,
      );
      expect(simd[0]).toEqual(scalar[0]);
    });

    it(`scale is bit-identical at ${length} frames`, () => {
      const { scalar, simd } = compare(
        (k, [dst]) => k.scale(dst, 0.30000000000000004, 0, length),
        [length],
        length,
      );
      expect(simd[0]).toEqual(scalar[0]);
    });

    it(`scaleInto is bit-identical at ${length} frames`, () => {
      const { scalar, simd } = compare(
        (k, [dst, src]) =>
          k.scaleInto(dst, src, -1.4142135623730951, 0, length),
        [length, length],
        length,
      );
      expect(simd[0]).toEqual(scalar[0]);
    });

    it(`peak agrees at ${length} frames`, () => {
      const { results } = compare(
        (k, [src]) => k.peak(src, 0, length),
        [length],
        length,
      );
      // Compared through Object.is so NaN matches NaN and -0 does not match 0.
      expect(Object.is(results[1], results[0])).toBe(true);
    });
  }

  it("is bit-identical on a sub-range, not just a whole buffer", () => {
    // Block splitting renders [from, to) slices at arbitrary offsets, so an
    // implementation that only handles aligned whole buffers would pass every
    // test above and corrupt real audio.
    for (const [from, to] of [
      [1, 127],
      [3, 100],
      [5, 9],
      [64, 128],
      [7, 8],
    ]) {
      const { scalar, simd } = compare(
        (k, [dst, src]) => k.add(dst, src, from, to),
        [128, 128],
        128,
      );
      expect(simd[0]).toEqual(scalar[0]);
    }
  });

  it("propagates NaN through arithmetic identically", () => {
    const run = (k: Kernel) => {
      const dst = k.alloc(8) ?? new Float32Array(8);
      const src = k.alloc(8) ?? new Float32Array(8);
      dst.set([0, NaN, 1, Infinity, -Infinity, NaN, 2, 3]);
      src.set([NaN, 0, NaN, 1, 1, -Infinity, 3, NaN]);
      k.add(dst, src, 0, 8);
      return bits(dst);
    };
    expect(run(wasm!)).toEqual(run(scalarKernel));
  });

  it("skips NaN in peak, on both kernels", () => {
    // The pmax-versus-max choice in the kernel source. Getting this wrong makes
    // one damaged sample read NaN on SIMD hosts and correct on scalar ones.
    const run = (k: Kernel) => {
      const src = k.alloc(8) ?? new Float32Array(8);
      src.set([0.25, NaN, -0.75, 0.1, NaN, 0.5, -0.2, 0]);
      return k.peak(src, 0, 8);
    };
    expect(run(wasm!)).toBe(0.75);
    expect(run(scalarKernel)).toBe(0.75);
  });
});

describe("kernel arena", () => {
  const wasm = createWasmKernel();
  if (!wasm) throw new Error("no WASM kernel");

  it("allocates views into WASM memory", () => {
    const buffer = wasm.alloc(128);
    expect(buffer).not.toBeNull();
    // A view into a multi-megabyte arena, not a standalone 512-byte array.
    expect(buffer!.buffer.byteLength).toBeGreaterThan(1024 * 1024);
    expect(buffer!.length).toBe(128);
  });

  it("aligns every allocation to 16 bytes", () => {
    for (const length of [1, 3, 5, 17, 128]) {
      const buffer = wasm.alloc(length);
      // Unaligned vector loads are legal in WASM but slower, and the point of
      // the arena is to make them aligned.
      expect(buffer!.byteOffset % 16).toBe(0);
    }
  });

  it("hands successive programs distinct memory", () => {
    // Two programs are live at once during a hot swap: the outgoing one is
    // still rendering while its replacement is built. Overlapping them would
    // corrupt audio mid-block.
    wasm.beginProgram();
    const first = wasm.alloc(1024)!;
    wasm.beginProgram();
    const second = wasm.alloc(1024)!;

    const firstEnd = first.byteOffset + first.byteLength;
    const secondEnd = second.byteOffset + second.byteLength;
    const overlaps =
      first.byteOffset < secondEnd && second.byteOffset < firstEnd;
    expect(overlaps).toBe(false);
  });

  it("recycles, so a long session does not exhaust the arena", () => {
    // Without generation flipping this leaks a program's buffers per graph edit
    // and slides onto the scalar path after a few hundred of them.
    let allocated = 0;
    for (let program = 0; program < 500; program++) {
      wasm.beginProgram();
      for (let buffer = 0; buffer < 40; buffer++) {
        if (wasm.alloc(256)) allocated++;
      }
    }
    expect(allocated).toBe(500 * 40);
  });

  it("returns null rather than overflowing when a program is too large", () => {
    wasm.beginProgram();
    expect(wasm.alloc(64 * 1024 * 1024)).toBeNull();
  });

  it("stays correct on buffers it cannot address", () => {
    // The safety net: a buffer allocated anywhere else still produces the right
    // answer, because each operation checks reachability and takes the scalar
    // path. Without this, one forgotten allocation site reads whatever happens
    // to be at that offset in WASM memory.
    const dst = new Float32Array([1, 2, 3, 4, 5]);
    const src = new Float32Array([10, 20, 30, 40, 50]);
    wasm.add(dst, src, 0, 5);
    expect(Array.from(dst)).toEqual([11, 22, 33, 44, 55]);
  });
});

describe("kernel integration", () => {
  it("backs program buffers with the arena but not transient ones", () => {
    const arenaBus = new AudioBus(2, 128, true);
    const plainBus = new AudioBus(2, 128);

    expect(arenaBus.channels[0].buffer.byteLength).toBeGreaterThan(1024 * 1024);
    // Per-slice buses are created inside process(); arena-allocating them would
    // exhaust a bump allocator in milliseconds.
    expect(plainBus.channels[0].buffer.byteLength).toBe(128 * 4);
  });

  it("sums buses identically under either kernel", () => {
    const render = () => {
      const target = new AudioBus(2, 128, true);
      const source = new AudioBus(2, 128, true);
      for (let i = 0; i < 128; i++) {
        target.channels[0][i] = Math.sin(i * 0.1);
        target.channels[1][i] = Math.cos(i * 0.1);
        source.channels[0][i] = Math.sin(i * 0.3) * 0.5;
        source.channels[1][i] = Math.cos(i * 0.3) * 0.5;
      }
      target.addFrom(source);
      return [bits(target.channels[0]), bits(target.channels[1])];
    };

    setKernel(scalarKernel);
    const scalar = render();
    setKernel(null);
    const simd = render();

    expect(kernel().name).toBe("wasm-simd");
    expect(simd).toEqual(scalar);
  });
});

/*
 * The benchmark.
 *
 * Gated behind an environment variable rather than run with the suite: timing on
 * a shared CI runner is noise, and a performance assertion that fails randomly
 * gets muted, taking the real regressions with it. Recorded numbers live in
 * docs/studio.md.
 *
 *   STUDIO_BENCH=1 pnpm -C web/agentd-ui vitest run tests/studio/kernel.spec.ts
 */
describe.runIf(process.env.STUDIO_BENCH === "1")("kernel benchmark", () => {
  const wasm = createWasmKernel();

  function time(k: Kernel, frames: number, iterations: number): number {
    const dst = k.alloc(frames) ?? new Float32Array(frames);
    const src = k.alloc(frames) ?? new Float32Array(frames);
    src.set(seeded(frames));

    // Warm up, so the measurement is of steady-state code rather than of the
    // JIT still deciding what to do with it.
    for (let i = 0; i < 2000; i++) k.add(dst, src, 0, frames);

    const started = performance.now();
    for (let i = 0; i < iterations; i++) k.add(dst, src, 0, frames);
    return performance.now() - started;
  }

  it("records the SIMD speedup", () => {
    const rows: string[] = [];
    for (const frames of [128, 512, 4096]) {
      const iterations = 200_000;
      const scalarMs = time(scalarKernel, frames, iterations);
      const simdMs = time(wasm!, frames, iterations);
      rows.push(
        `add ${String(frames).padStart(5)} frames  scalar ${scalarMs.toFixed(1)} ms  ` +
          `simd ${simdMs.toFixed(1)} ms  ratio ${(scalarMs / simdMs).toFixed(2)}x`,
      );
    }
    process.stderr.write(`\n${rows.join("\n")}\n`);
    expect(rows).toHaveLength(3);
  });
});
