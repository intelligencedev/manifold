// Entry point for the WKWebView kernel probe, bundled by
// scripts/studio/build-kernel-probe.mjs and driven by wkkernel.swift.
//
// It imports the real kernel modules rather than reimplementing them, so what
// runs in WebKit is the code the app ships, not a lookalike.
import {
  createWasmKernel,
  scalarKernel,
  type Kernel,
} from "../src/lib/studio/engine/kernel";

const LENGTHS = [128, 127, 126, 125, 64, 17, 4, 3, 1];

const ADVERSARIAL = [
  0,
  -0,
  1,
  -1,
  0.5,
  -0.5,
  1e-38,
  -1e-38,
  1.1754944e-38,
  5.877472e-39,
  3.4028235e38,
  -3.4028235e38,
  Infinity,
  -Infinity,
  NaN,
  0.1,
  0.2,
  1 / 3,
  16777217,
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

function bits(values: Float32Array): string {
  const copy = new Float32Array(values.length);
  copy.set(values);
  return Array.from(new Uint32Array(copy.buffer)).join(",");
}

function run(k: Kernel, op: string, length: number): string {
  const dst = k.alloc(length) ?? new Float32Array(length);
  const src = k.alloc(length) ?? new Float32Array(length);
  dst.set(seeded(length, 0));
  src.set(seeded(length, 7));

  if (op === "add") k.add(dst, src, 0, length);
  if (op === "addScaled") k.addScaled(dst, src, 0.7071067811865476, 0, length);
  if (op === "scale") k.scale(dst, 0.30000000000000004, 0, length);
  if (op === "scaleInto") k.scaleInto(dst, src, -1.4142135623730951, 0, length);
  if (op === "peak") return String(k.peak(src, 0, length));
  return bits(dst);
}

export function probe(): unknown {
  const simd = createWasmKernel();
  const out: Record<string, unknown> = {
    simdAvailable: simd !== null,
    kernelName: simd?.name ?? scalarKernel.name,
  };
  if (!simd) return out;

  const mismatches: string[] = [];
  let compared = 0;
  for (const op of ["add", "addScaled", "scale", "scaleInto", "peak"]) {
    for (const length of LENGTHS) {
      compared++;
      if (run(simd, op, length) !== run(scalarKernel, op, length)) {
        mismatches.push(`${op}@${length}`);
      }
    }
  }
  out.compared = compared;
  out.mismatches = mismatches;
  out.bitIdentical = mismatches.length === 0;

  // A buffer view into WASM memory proves the arena reached this host, not just
  // that the module validated.
  const arena = simd.alloc(128);
  out.arenaBytes = arena ? arena.buffer.byteLength : 0;

  const bench = (k: Kernel, frames: number) => {
    const dst = k.alloc(frames) ?? new Float32Array(frames);
    const src = k.alloc(frames) ?? new Float32Array(frames);
    src.set(seeded(frames));
    for (let i = 0; i < 2000; i++) k.add(dst, src, 0, frames);
    const started = performance.now();
    for (let i = 0; i < 100000; i++) k.add(dst, src, 0, frames);
    return performance.now() - started;
  };
  const scalarMs = bench(scalarKernel, 128);
  const simdMs = bench(simd, 128);
  out.scalarMs = Number(scalarMs.toFixed(1));
  out.simdMs = Number(simdMs.toFixed(1));
  out.speedup = Number((scalarMs / simdMs).toFixed(2));

  return out;
}

(
  globalThis as unknown as { studioKernelProbe: () => unknown }
).studioKernelProbe = probe;
