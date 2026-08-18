import { kernel } from "../kernel";

/**
 * Planar audio buffers.
 *
 * Planar rather than interleaved because every DSP kernel wants a contiguous
 * run of one channel's samples: interleaving would make each kernel stride, and
 * would defeat SIMD in the WASM path where four consecutive samples must sit
 * together.
 *
 * A bus can be **arena-backed**, meaning its channels are views into the SIMD
 * kernel's linear memory — the only memory that kernel can address. That is
 * opt-in rather than the default, and the reason is lifetime: the arena is a
 * bump allocator with no free, so it suits the program buffers, which are
 * allocated once per compile and live until the next one, and not the transient
 * per-slice views the engine builds inside `process`, which would exhaust it in
 * milliseconds.
 *
 * Nothing breaks when a bus is not arena-backed. Every kernel operation checks
 * whether its buffers are reachable and takes the scalar path when they are
 * not, so this is a performance decision, never a correctness one.
 */
export class AudioBus {
  readonly channels: Float32Array[];
  readonly channelCount: number;
  readonly blockSize: number;

  constructor(channelCount: number, blockSize: number, arena = false) {
    this.channelCount = channelCount;
    this.blockSize = blockSize;
    const active = kernel();
    this.channels = Array.from({ length: channelCount }, () =>
      arena
        ? (active.alloc(blockSize) ?? new Float32Array(blockSize))
        : new Float32Array(blockSize),
    );
  }

  /** Zeroes every channel. */
  clear(): void {
    for (const channel of this.channels) channel.fill(0);
  }

  /**
   * Zeroes one span of every channel.
   *
   * Block splitting renders a block in pieces, and a node that writes nothing
   * for a piece must not leave the previous block's samples there.
   */
  clearRange(from: number, to: number): void {
    for (const channel of this.channels) channel.fill(0, from, to);
  }

  /** Adds another bus into this one, which is how fan-in sums. */
  addFrom(other: AudioBus, from = 0, to = this.blockSize): void {
    const active = kernel();
    const count = Math.min(this.channelCount, other.channelCount);
    for (let c = 0; c < count; c++) {
      active.add(this.channels[c], other.channels[c], from, to);
    }
    // A mono source feeding a stereo bus contributes to both sides, otherwise
    // it would silently pan hard left.
    if (other.channelCount === 1 && this.channelCount > 1) {
      const src = other.channels[0];
      for (let c = 1; c < this.channelCount; c++) {
        active.add(this.channels[c], src, from, to);
      }
    }
  }

  /** Copies another bus over this one. */
  copyFrom(other: AudioBus, from = 0, to = this.blockSize): void {
    for (let c = 0; c < this.channelCount; c++) {
      const dst = this.channels[c];
      const src = other.channels[Math.min(c, other.channelCount - 1)];
      for (let i = from; i < to; i++) dst[i] = src[i];
    }
  }

  /** Peak absolute sample in a channel, for meters and tests. */
  peak(channel = 0): number {
    const data = this.channels[channel];
    return kernel().peak(data, 0, data.length);
  }

  /** Root-mean-square of a channel, for meters and tests. */
  rms(channel = 0): number {
    const data = this.channels[channel];
    let sum = 0;
    for (let i = 0; i < data.length; i++) sum += data[i] * data[i];
    return Math.sqrt(sum / data.length);
  }
}

/** What a node is handed each block. */
export interface NodeIO {
  /** Summed inputs, one bus per declared audio input port. */
  inputs: AudioBus[];
  /** Buffers to write, one per declared audio output port. */
  outputs: AudioBus[];
}
