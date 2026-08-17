/**
 * Planar audio buffers.
 *
 * Planar rather than interleaved because every DSP kernel wants a contiguous
 * run of one channel's samples: interleaving would make each kernel stride, and
 * would defeat SIMD in the WASM path where four consecutive samples must sit
 * together.
 */
export class AudioBus {
  readonly channels: Float32Array[];
  readonly channelCount: number;
  readonly blockSize: number;

  constructor(channelCount: number, blockSize: number) {
    this.channelCount = channelCount;
    this.blockSize = blockSize;
    this.channels = Array.from(
      { length: channelCount },
      () => new Float32Array(blockSize),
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
    const count = Math.min(this.channelCount, other.channelCount);
    for (let c = 0; c < count; c++) {
      const dst = this.channels[c];
      const src = other.channels[c];
      for (let i = from; i < to; i++) dst[i] += src[i];
    }
    // A mono source feeding a stereo bus contributes to both sides, otherwise
    // it would silently pan hard left.
    if (other.channelCount === 1 && this.channelCount > 1) {
      const src = other.channels[0];
      for (let c = 1; c < this.channelCount; c++) {
        const dst = this.channels[c];
        for (let i = from; i < to; i++) dst[i] += src[i];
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
    let peak = 0;
    for (let i = 0; i < data.length; i++) {
      const value = Math.abs(data[i]);
      if (value > peak) peak = value;
    }
    return peak;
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
