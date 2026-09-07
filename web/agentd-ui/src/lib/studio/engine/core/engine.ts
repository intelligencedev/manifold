import { AudioBus } from "./bus";
import { EventQueue } from "./events";
import type { Program } from "./compile";
import type { RenderContext } from "./node";

/**
 * Runs a compiled program.
 *
 * The engine owns the sample clock and renders blocks. It allocates nothing per
 * block: every buffer belongs to the program, and the render context is a
 * single mutable object reused across calls, because allocating one per block
 * at 375 blocks a second would give the collector steady work in the one place
 * a pause is audible.
 */
export class Engine {
  private program: Program | null = null;
  private pendingProgram: Program | null = null;

  private sampleClock = 0;
  private readonly sampleRate: number;
  private readonly blockSize: number;

  /** Per-node event queues, keyed by node id. */
  private readonly queues = new Map<string, EventQueue>();
  private readonly emptyQueue = new EventQueue();

  /** Reused across blocks; see the class comment. */
  private readonly context: {
    sampleRate: number;
    blockSize: number;
    sampleClock: number;
    tick: number;
    playing: boolean;
  };

  constructor(sampleRate: number, blockSize: number) {
    this.sampleRate = sampleRate;
    this.blockSize = blockSize;
    this.context = {
      sampleRate,
      blockSize,
      sampleClock: 0,
      tick: 0,
      playing: false,
    };
  }

  /**
   * Swaps in a new program at the next block boundary.
   *
   * Never mid-block: half a block rendered by one graph and half by another is
   * a discontinuity, which is a click.
   */
  setProgram(program: Program): void {
    if (this.program === null) {
      this.program = program;
      return;
    }
    this.pendingProgram = program;
  }

  currentProgram(): Program | null {
    return this.program;
  }

  /** Queues an event for a node, to be delivered on the next block. */
  queueFor(nodeId: string): EventQueue {
    let queue = this.queues.get(nodeId);
    if (!queue) {
      queue = new EventQueue();
      this.queues.set(nodeId, queue);
    }
    return queue;
  }

  /** Resets the clock and every node, for a seek or a stop. */
  reset(): void {
    this.sampleClock = 0;
    for (const queue of this.queues.values()) queue.clear();
    for (const step of this.program?.steps ?? []) step.node.reset?.();
  }

  get clock(): number {
    return this.sampleClock;
  }

  /**
   * Renders one block into `output`.
   *
   * Blocks are split at event boundaries so a node's inner loop never tests for
   * events per sample, and so a note lands on the sample the tempo map asked
   * for rather than at the next block boundary — 2.7 ms of jitter at 128 frames
   * and 48 kHz, which is audible as loose timing.
   */
  process(output: AudioBus, tick = 0, playing = true): void {
    if (this.pendingProgram) {
      this.program = this.pendingProgram;
      this.pendingProgram = null;
    }
    const program = this.program;
    output.clear();
    if (!program) {
      this.sampleClock += this.blockSize;
      return;
    }

    for (const buffer of program.buffers) buffer.clear();

    // Events travel before anything renders.
    //
    // In topological order, so a chain — a track's input into a transposer into
    // an instrument — delivers a note through the whole chain within one block.
    // Forwarding during the render loop instead would move a note one node per
    // block, which is a growing delay nobody asked for and which depends on how
    // many effects happen to be in the way.
    for (const step of program.steps) {
      if (step.eventSources.length === 0) continue;
      const target = this.queueFor(step.id);
      for (const source of step.eventSources) {
        const from = this.queues.get(source);
        if (!from) continue;
        for (const event of from.midi) target.pushMidi({ ...event });
      }
    }

    // Split points are the union across every node's queue, so all nodes see
    // the same slice boundaries and stay sample-aligned with each other.
    const splits = new Set<number>();
    for (const queue of this.queues.values()) {
      queue.sort();
      for (const point of queue.splitPoints(this.blockSize)) splits.add(point);
    }
    const boundaries = [
      0,
      ...[...splits].sort((a, b) => a - b),
      this.blockSize,
    ];

    for (let i = 0; i < boundaries.length - 1; i++) {
      const from = boundaries[i];
      const to = boundaries[i + 1];
      if (to <= from) continue;
      this.renderSlice(program, from, to, tick, playing);
    }

    // The final node's first output is the program's result.
    const last = program.steps.at(-1);
    if (last && last.outputBuffers[0] >= 0) {
      output.copyFrom(program.buffers[last.outputBuffers[0]]);
    }

    for (const queue of this.queues.values()) queue.clear();
    this.sampleClock += this.blockSize;
  }

  private renderSlice(
    program: Program,
    from: number,
    to: number,
    tick: number,
    playing: boolean,
  ): void {
    const frames = to - from;

    this.context.blockSize = frames;
    this.context.sampleClock = this.sampleClock + from;
    this.context.tick = tick;
    this.context.playing = playing;
    const ctx = this.context as RenderContext;

    for (const step of program.steps) {
      // Sum this node's fan-in now: its producers ran earlier in the
      // topological order, so their buffers are valid, which would not be true
      // if every summing step ran up front.
      for (const summing of step.summing) {
        const target = program.buffers[summing.target];
        target.clearRange(from, to);
        for (const source of summing.sources) {
          if (source >= 0) target.addFrom(program.buffers[source], from, to);
        }
      }

      // Modulation, before the node reads its parameters.
      //
      // Sampled once per slice rather than per sample. Slices are split at
      // event boundaries, so a modulated parameter still moves with the music
      // rather than only at block edges, and the cost stays one read per source
      // instead of one per frame. Audio-rate modulation — a parameter that
      // needs the source's every sample — is what `ParamSet.valueAt` is for,
      // and no node asks for it yet.
      for (const modulation of step.modulation) {
        const source = program.buffers[modulation.source];
        const spec = step.node.params?.spec(modulation.param);
        if (!spec) continue;
        const value = source.channels[0][from] ?? 0;
        // Half the range, so an amount of 1 with a full-scale bipolar source
        // sweeps the parameter end to end. That is what a modular patcher
        // expects "full depth" to mean.
        step.node.params?.setModulation(
          modulation.param,
          value * modulation.amount * ((spec.max - spec.min) / 2),
        );
      }

      const queue = this.queues.get(step.id);
      const events = queue ? queue.slice(from, to) : this.emptyQueue;

      // Views onto the slice rather than copies: a node writes into the same
      // memory the next node reads, and copying per slice would undo the point
      // of splitting.
      const io = {
        inputs: step.inputBuffers.map((index) =>
          index >= 0
            ? sliceOf(program.buffers[index], from, to)
            : silence(frames),
        ),
        outputs: step.outputBuffers.map((index) =>
          sliceOf(program.buffers[index], from, to),
        ),
      };

      step.node.process(ctx, io, events);

      // Write the slice back into the program's buffers.
      step.outputBuffers.forEach((index, port) => {
        if (index < 0) return;
        const target = program.buffers[index];
        const source = io.outputs[port];
        for (let c = 0; c < target.channelCount; c++) {
          target.channels[c].set(source.channels[c], from);
        }
      });
    }
  }
}

/**
 * A bus over one span of another bus.
 *
 * `subarray` shares memory rather than copying, so a node writing into the
 * slice writes into the parent buffer. The copy-back in renderSlice exists for
 * nodes that replace their output wholesale.
 */
function sliceOf(bus: AudioBus, from: number, to: number): AudioBus {
  const view = new AudioBus(bus.channelCount, to - from);
  for (let c = 0; c < bus.channelCount; c++) {
    view.channels[c].set(bus.channels[c].subarray(from, to));
  }
  return view;
}

const silenceCache = new Map<number, AudioBus>();

/**
 * A shared zero bus for unconnected inputs.
 *
 * Cached by length because an unconnected input is common and allocating one
 * per node per slice would allocate in the audio path. Nodes must not write to
 * their inputs, which the engine relies on here.
 */
function silence(frames: number): AudioBus {
  let bus = silenceCache.get(frames);
  if (!bus) {
    bus = new AudioBus(2, frames);
    silenceCache.set(frames, bus);
  }
  bus.clear();
  return bus;
}
