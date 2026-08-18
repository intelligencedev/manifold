const scalarKernel = {
  name: "scalar",
  alloc(length) {
    return new Float32Array(length);
  },
  // Nothing to do: the collector owns these buffers, and a program that is no
  // longer referenced is already reclaimable.
  beginProgram() {
  },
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
  }
};
const CHUNKS = [
  "AGFzbQEAAAABIQZgBH9/fX8AYAAAYAN/fX8AYAJ/fwF9YAABf2ADf39/AAMIBwEAAgMEAAUFAwEAAAdMCAlhcmVuYUJhc2UA",
  "BANhZGQABglhZGRTY2FsZWQABQVzY2FsZQACCXNjYWxlSW50bwABBHBlYWsAAwZtZW1vcnkCAAZfc3RhcnQAAAqQBQcCAAtv",
  "AgN/AXsgA0F8cSEGIAL9EyEHA0AgBCAGSARAIARBAnQiBSAAaiABIAVq/QAEACAH/eYB/QsEACAEQQRqIQQMAQsLA0AgAyAE",
  "SgRAIARBAnQiBSAAaiABIAVqKgIAIAKUOAIAIARBAWohBAwBCwsLaQIDfwF7IAJBfHEhBSAB/RMhBgNAIAMgBUgEQCAAIANB",
  "AnRqIgQgBP0ABAAgBv3mAf0LBAAgA0EEaiEDDAELCwNAIAIgA0oEQCAAIANBAnRqIgQgBCoCACABlDgCACADQQFqIQMMAQsL",
  "C7MBAwR9An8BeyABQXxxIQYDQCAGIAdKBEAgCCAAIAdBAnRq/QAEAP0MAAAAgAAAAIAAAACAAAAAgP1P/esBIQggB0EEaiEH",
  "DAELCyAI/R8AIgUgCP0fASIEXUUEQCAFIQQLIAQgCP0fAiIDXUUEQCAEIQMLIAMgCP0fAyICXUUEQCADIQILA0AgASAHSgRA",
  "IAAgB0ECdGoqAgCLIgMgAl4EQCADIQILIAdBAWohBwwBCwsgAgsFAEGACAuCAQIEfwF7IANBfHEhBiAC/RMhCANAIAQgBkgE",
  "QCAEQQJ0IgcgAGoiBSAF/QAEACABIAdq/QAEACAI/eYB/eQB/QsEACAEQQRqIQQMAQsLA0AgAyAESgRAIARBAnQiBSAAaiIG",
  "IAYqAgAgASAFaioCACAClJI4AgAgBEEBaiEEDAELCwtyAQR/IAJBfHEhBQNAIAMgBUgEQCADQQJ0IgYgAGoiBCAE/QAEACAB",
  "IAZq/QAEAP3kAf0LBAAgA0EEaiEDDAELCwNAIAIgA0oEQCADQQJ0IgQgAGoiBSAFKgIAIAEgBGoqAgCSOAIAIANBAWohAwwB",
  "CwsL"
];
const KERNEL_WASM_BASE64 = CHUNKS.join("");
const ARENA_BYTES = 4 * 1024 * 1024;
const HALF_BYTES = ARENA_BYTES / 2;
const PAGE_BYTES = 65536;
function createWasmKernel() {
  let exports;
  let memory;
  try {
    const bytes = decodeBase64(KERNEL_WASM_BASE64);
    const module = new WebAssembly.Module(bytes);
    const instance = new WebAssembly.Instance(module, {});
    exports = instance.exports;
    memory = exports.memory;
    const needed = Math.ceil((exports.arenaBase() + ARENA_BYTES) / PAGE_BYTES);
    const have = memory.buffer.byteLength / PAGE_BYTES;
    if (needed > have) memory.grow(needed - have);
  } catch {
    return null;
  }
  const base = exports.arenaBase() + 15 & -16;
  let half = 0;
  let next = base;
  let limit = base + HALF_BYTES;
  const resident = (buffer) => buffer.buffer === memory.buffer;
  const kernel = {
    name: "wasm-simd",
    beginProgram() {
      half ^= 1;
      next = base + half * HALF_BYTES;
      limit = next + HALF_BYTES;
    },
    alloc(length) {
      const start = next + 15 & -16;
      const end = start + length * 4;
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
        to - from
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
        to - from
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
        to - from
      );
    },
    peak(src, from, to) {
      if (!resident(src)) return scalarKernel.peak(src, from, to);
      return exports.peak(src.byteOffset + from * 4, to - from);
    }
  };
  return kernel;
}
const BASE64_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
function decodeBase64(text) {
  const clean = text.endsWith("==") ? text.slice(0, -2) : text.endsWith("=") ? text.slice(0, -1) : text;
  const length = Math.floor(clean.length * 3 / 4);
  const bytes = new Uint8Array(new ArrayBuffer(length));
  let accumulator = 0;
  let bitsHeld = 0;
  let at = 0;
  for (let i = 0; i < clean.length; i++) {
    const value = BASE64_ALPHABET.indexOf(clean[i]);
    if (value < 0) continue;
    accumulator = accumulator << 6 | value;
    bitsHeld += 6;
    if (bitsHeld >= 8) {
      bitsHeld -= 8;
      bytes[at++] = accumulator >> bitsHeld & 255;
    }
  }
  return bytes;
}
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
  11754944e-45,
  5877472e-45,
  34028235e31,
  -34028235e31,
  Infinity,
  -Infinity,
  NaN,
  0.1,
  0.2,
  1 / 3,
  16777217,
  -1e-7,
  123456.789
];
function seeded(length, offset = 0) {
  const out = new Float32Array(length);
  for (let i = 0; i < length; i++) {
    out[i] = i < ADVERSARIAL.length ? ADVERSARIAL[(i + offset) % ADVERSARIAL.length] : Math.sin((i + offset) * 0.37) * Math.pow(1.7, i % 19 - 9);
  }
  return out;
}
function bits(values) {
  const copy = new Float32Array(values.length);
  copy.set(values);
  return Array.from(new Uint32Array(copy.buffer)).join(",");
}
function run(k, op, length) {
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
function probe() {
  const simd = createWasmKernel();
  const out = {
    simdAvailable: simd !== null,
    kernelName: (simd == null ? void 0 : simd.name) ?? scalarKernel.name
  };
  if (!simd) return out;
  const mismatches = [];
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
  const arena = simd.alloc(128);
  out.arenaBytes = arena ? arena.buffer.byteLength : 0;
  const bench = (k, frames) => {
    const dst = k.alloc(frames) ?? new Float32Array(frames);
    const src = k.alloc(frames) ?? new Float32Array(frames);
    src.set(seeded(frames));
    for (let i = 0; i < 2e3; i++) k.add(dst, src, 0, frames);
    const started = performance.now();
    for (let i = 0; i < 1e5; i++) k.add(dst, src, 0, frames);
    return performance.now() - started;
  };
  const scalarMs = bench(scalarKernel, 128);
  const simdMs = bench(simd, 128);
  out.scalarMs = Number(scalarMs.toFixed(1));
  out.simdMs = Number(simdMs.toFixed(1));
  out.speedup = Number((scalarMs / simdMs).toFixed(2));
  return out;
}
globalThis.studioKernelProbe = probe;
export {
  probe
};
