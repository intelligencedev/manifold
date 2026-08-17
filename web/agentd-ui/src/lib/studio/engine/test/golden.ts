import { AudioBus } from "../core/bus";
import { Engine } from "../core/engine";
import type { Program } from "../core/compile";

/**
 * Headless rendering, for golden tests.
 *
 * The same `Engine` the worklet and the offline worker run, driven from a plain
 * loop. That is the point: a golden file is only meaningful if the thing that
 * produced it is the thing that ships.
 */
export function renderBlocks(
  program: Program,
  blocks: number,
  options: { sampleRate?: number; channel?: number } = {},
): Float32Array {
  const sampleRate = options.sampleRate ?? 48000;
  const channel = options.channel ?? 0;

  const engine = new Engine(sampleRate, program.blockSize);
  engine.setProgram(program);

  const output = new AudioBus(2, program.blockSize);
  const result = new Float32Array(blocks * program.blockSize);

  for (let block = 0; block < blocks; block++) {
    engine.process(output);
    result.set(output.channels[channel], block * program.blockSize);
  }
  return result;
}

/**
 * A compact, comparable summary of a rendering.
 *
 * Committing raw float arrays would make every golden a large binary blob whose
 * diffs say nothing. This summary is small enough to read in a pull request and
 * still fails on any real change: the hash catches sample-level differences, and
 * the statistics say *how* a failing render differs — a level change, a phase
 * change, or silence — which turns a red test into a diagnosis.
 */
export interface GoldenSummary {
  /** Number of samples summarised. */
  length: number;
  /** Order-dependent hash over quantised samples. */
  hash: string;
  peak: number;
  rms: number;
  /** Mean, which catches an unwanted DC offset. */
  dc: number;
  /** Upward zero crossings, a cheap proxy for pitch. */
  crossings: number;
  /** The first few samples, so a diff shows something human-readable. */
  head: number[];
}

/**
 * Quantisation used before hashing.
 *
 * 1e-6 is well below the audible floor and far above the drift a different
 * summation order would produce, so the hash is stable across platforms while
 * still failing on any change a listener could hear. Hashing raw doubles would
 * make the goldens fail on a JIT difference rather than on a real regression.
 */
const QUANTUM = 1e-6;

export function summarize(samples: Float32Array): GoldenSummary {
  let peak = 0;
  let sumSquares = 0;
  let sum = 0;
  let crossings = 0;

  // FNV-1a over the quantised samples.
  let hash = 0x811c9dc5;

  for (let i = 0; i < samples.length; i++) {
    const value = samples[i];
    const magnitude = Math.abs(value);
    if (magnitude > peak) peak = magnitude;
    sumSquares += value * value;
    sum += value;
    if (i > 0 && samples[i - 1] < 0 && value >= 0) crossings++;

    const quantised = Math.round(value / QUANTUM);
    hash ^= quantised & 0xff;
    hash = Math.imul(hash, 0x01000193) >>> 0;
    hash ^= (quantised >>> 8) & 0xff;
    hash = Math.imul(hash, 0x01000193) >>> 0;
    hash ^= (quantised >>> 16) & 0xff;
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }

  return {
    length: samples.length,
    hash: hash.toString(16).padStart(8, "0"),
    peak: round(peak),
    rms: round(Math.sqrt(sumSquares / Math.max(1, samples.length))),
    dc: round(sum / Math.max(1, samples.length)),
    crossings,
    head: Array.from(samples.subarray(0, 8), round),
  };
}

function round(value: number): number {
  return Number(value.toFixed(6));
}
