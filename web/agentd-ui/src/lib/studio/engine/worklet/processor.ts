/**
 * Studio audio engine worklet — Phase 0 stub.
 *
 * This file is the entry point of a separate Vite build (vite.worklet.config.ts)
 * that emits a self-contained IIFE into src/generated/. It runs inside an
 * AudioWorkletGlobalScope, which is far more restricted than a Worker: no
 * module loader in every engine Manifold targets, no fetch, no navigator.gpu.
 *
 * Phase 2 replaces this stub with the real engine host: the compiled Program,
 * the MessagePort protocol, and the SharedArrayBuffer meter ring with a
 * MessagePort fallback. For now it exists so the build plumbing, the ?url
 * import and the embed path are proven before anything depends on them.
 *
 * Deliberately dependency-free: anything imported here is inlined into the
 * worklet bundle, and the audio thread must not carry incidental code.
 */

/** Protocol version, bumped when the message contract changes. */
const PROTOCOL_VERSION = 1;

declare const sampleRate: number;
declare function registerProcessor(
  name: string,
  ctor: typeof AudioWorkletProcessor,
): void;
declare abstract class AudioWorkletProcessor {
  readonly port: MessagePort;
  constructor();
  abstract process(
    inputs: Float32Array[][],
    outputs: Float32Array[][],
    parameters: Record<string, Float32Array>,
  ): boolean;
}

export const STUDIO_WORKLET_PROCESSOR = "manifold-studio-engine";

class StudioEngineProcessor extends AudioWorkletProcessor {
  constructor() {
    super();
    // Announce readiness so the host can distinguish "worklet loaded" from
    // "module fetched", which are different failures under the wails:// scheme.
    this.port.postMessage({
      type: "ready",
      protocol: PROTOCOL_VERSION,
      sampleRate,
    });
  }

  process(_inputs: Float32Array[][], outputs: Float32Array[][]): boolean {
    // Silence, not noise: an unimplemented engine must be inaudible rather than
    // emit whatever was left in the output buffer.
    for (const channels of outputs) {
      for (const channel of channels) {
        channel.fill(0);
      }
    }
    return true;
  }
}

registerProcessor(STUDIO_WORKLET_PROCESSOR, StudioEngineProcessor);
