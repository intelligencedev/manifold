import type { BitDepth } from "../codec/wav";
import type {
  FromRenderWorker,
  RenderRequest,
  ToRenderWorker,
} from "./renderWorker";
import type { OfflineProgress } from "./OfflineRenderer";
import type { StudioDocument } from "@/types/studio";

/**
 * Main-thread handle on a render running in a Worker.
 *
 * Owns exactly one worker for one render. Reusing a worker across renders would
 * save a few milliseconds of startup and cost the guarantee that matters: a
 * render begins with a fresh engine, so it cannot inherit filter state or a
 * half-released envelope from the render before it. That is the difference
 * between "the export sounds different the second time" and determinism.
 */

export interface RenderJobOptions {
  doc: StudioDocument;
  sampleRate?: number;
  blockSize?: number;
  startTick?: number;
  endTick?: number;
  tailSeconds?: number;
  /** Omit for raw planar floats. */
  bitDepth?: BitDepth;
  onProgress?: (progress: OfflineProgress) => void;
  /** Injected in tests, where Worker and import.meta.url are unavailable. */
  createWorker?: () => Worker;
}

export interface RenderJobResult {
  wav?: ArrayBuffer;
  channels?: Float32Array[];
  sampleRate: number;
  frames: number;
  unknownTypes: string[];
  /** Non-empty means the engine reported a problem while rendering. */
  errors: string[];
}

export class RenderCancelled extends Error {
  constructor() {
    super("render cancelled");
    this.name = "RenderCancelled";
  }
}

export interface RenderJob {
  /** Resolves with the render, or rejects with `RenderCancelled`. */
  result: Promise<RenderJobResult>;
  /** Kills the worker. Immediate; see renderWorker.ts for why not a message. */
  cancel: () => void;
}

export function startRenderJob(options: RenderJobOptions): RenderJob {
  const worker = options.createWorker
    ? options.createWorker()
    : new Worker(new URL("./renderWorker.ts", import.meta.url), {
        type: "module",
      });

  let settled = false;
  let cancel = () => {};

  const result = new Promise<RenderJobResult>((resolve, reject) => {
    const finish = (action: () => void) => {
      if (settled) return;
      settled = true;
      worker.terminate();
      action();
    };

    cancel = () => finish(() => reject(new RenderCancelled()));

    worker.onmessage = (event: MessageEvent<FromRenderWorker>) => {
      const message = event.data;
      switch (message.type) {
        case "progress":
          options.onProgress?.({
            frames: message.frames,
            totalFrames: message.totalFrames,
            fraction: message.fraction,
          });
          break;
        case "done":
          finish(() =>
            resolve({
              wav: message.wav,
              channels: message.channels,
              sampleRate: message.sampleRate,
              frames: message.frames,
              unknownTypes: message.unknownTypes,
              errors: message.errors,
            }),
          );
          break;
        case "error":
          finish(() => reject(new Error(message.message)));
          break;
      }
    };

    // A worker that fails to load reports here rather than through onmessage,
    // and without this the promise would never settle — an export dialog stuck
    // at nought per cent with nothing in the console.
    worker.onerror = (event) => {
      finish(() =>
        reject(new Error(event.message || "render worker failed to start")),
      );
    };

    const request: RenderRequest = {
      type: "render",
      doc: options.doc,
      sampleRate: options.sampleRate,
      blockSize: options.blockSize,
      startTick: options.startTick,
      endTick: options.endTick,
      tailSeconds: options.tailSeconds,
      bitDepth: options.bitDepth,
    };
    worker.postMessage(request satisfies ToRenderWorker);
  });

  return { result, cancel: () => cancel() };
}
