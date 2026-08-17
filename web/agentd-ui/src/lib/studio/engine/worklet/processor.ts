import { EngineRunner } from "./runner";
import {
  STUDIO_PROCESSOR_NAME,
  type FromWorklet,
  type ToWorklet,
} from "./protocol";

/**
 * The AudioWorkletProcessor shell.
 *
 * Deliberately almost empty. `AudioWorkletProcessor` cannot be constructed
 * outside an `AudioWorkletGlobalScope`, so anything written here is untestable —
 * and the audio path is the last place to accept untested code. The logic lives
 * in EngineRunner, which is exercised by ordinary unit tests; this file only
 * forwards messages and buffers.
 *
 * Built by vite.worklet.config.ts into a self-contained IIFE: an
 * AudioWorkletGlobalScope has no module loader in the engines Manifold targets.
 */

// The scope's globals are not in the DOM lib.
declare const sampleRate: number;
declare const registerProcessor: (
  name: string,
  constructor: new (
    options?: AudioWorkletNodeOptions,
  ) => AudioWorkletProcessorLike,
) => void;

interface AudioWorkletProcessorLike {
  readonly port: MessagePort;
  process(
    inputs: Float32Array[][],
    outputs: Float32Array[][],
    parameters: Record<string, Float32Array>,
  ): boolean;
}

declare const AudioWorkletProcessor: {
  new (options?: AudioWorkletNodeOptions): AudioWorkletProcessorLike;
  prototype: AudioWorkletProcessorLike;
};

/** Frames per callback. Fixed by the Web Audio specification. */
const RENDER_QUANTUM = 128;

class StudioEngineProcessor extends AudioWorkletProcessor {
  private readonly runner: EngineRunner;

  constructor(options?: AudioWorkletNodeOptions) {
    super(options);

    const post = (message: FromWorklet) => this.port.postMessage(message);
    // currentTime would be the natural clock, but it advances in block
    // increments and so cannot measure how long a block took to compute.
    // performance.now exists in the worklet scope and is monotonic.
    const now =
      typeof performance !== "undefined"
        ? () => performance.now()
        : () => Date.now();

    this.runner = new EngineRunner(sampleRate, RENDER_QUANTUM, post, now);

    this.port.onmessage = (event: MessageEvent<ToWorklet>) => {
      try {
        this.runner.handle(event.data);
      } catch (error) {
        // A malformed message must not kill the audio thread.
        post({
          type: "error",
          message: error instanceof Error ? error.message : String(error),
        });
      }
    };
  }

  process(_inputs: Float32Array[][], outputs: Float32Array[][]): boolean {
    const output = outputs[0];
    if (!output || output.length === 0) return true;
    return this.runner.render(output);
  }
}

registerProcessor(STUDIO_PROCESSOR_NAME, StudioEngineProcessor);
