import { encodeWav, type BitDepth } from "../codec/wav";
import { renderOffline, type OfflineRenderOptions } from "./OfflineRenderer";
import type { StudioDocument } from "@/types/studio";

/**
 * The render thread.
 *
 * Rendering a four-minute song runs for seconds, and on the main thread that is
 * seconds of frozen UI — no progress bar, no cancel button, and on desktop a
 * beachball. The work is pure computation over a structured-cloneable document,
 * which makes a Worker the obvious home for it.
 *
 * **Cancellation is `terminate()`, not a message.** The render loop is
 * synchronous, so the worker never drains its inbound queue while rendering: a
 * `postMessage({type:"cancel"})` would sit unread until the render it was meant
 * to stop had already finished, producing a cancel button that appears to work
 * and does nothing. The usual fix is a `SharedArrayBuffer` flag the loop polls,
 * which is unavailable on the desktop host — WebKit does not grant cross-origin
 * isolation to Wails' custom-scheme origin (measured, docs/studio.md). So the
 * host kills the worker, which is immediate and needs no cooperation.
 *
 * Progress travels fine in the meantime: worker-to-main `postMessage` queues on
 * the *main* thread's loop and does not need this thread to yield.
 *
 * `renderOffline`'s `shouldCancel` seam still exists and is still honoured — it
 * serves callers driving the renderer synchronously, and the tests.
 */

export interface RenderRequest {
  type: "render";
  doc: StudioDocument;
  sampleRate?: number;
  blockSize?: number;
  startTick?: number;
  endTick?: number;
  tailSeconds?: number;
  /** Omit to receive raw planar floats instead of an encoded file. */
  bitDepth?: BitDepth;
}

export type ToRenderWorker = RenderRequest;

export type FromRenderWorker =
  | { type: "progress"; frames: number; totalFrames: number; fraction: number }
  | {
      type: "done";
      /** Encoded WAV when `bitDepth` was given, planar floats otherwise. */
      wav?: ArrayBuffer;
      channels?: Float32Array[];
      sampleRate: number;
      frames: number;
      unknownTypes: string[];
      errors: string[];
    }
  | { type: "error"; message: string };

/**
 * The message handler, exported so it can be tested without a Worker.
 *
 * Worker files are awkward to unit test — the runner has to be bundled, and the
 * failure mode of "the worker never replied" gives nothing to debug. Keeping
 * the logic in a plain function and leaving `self.onmessage` as a one-line
 * adapter follows the same split as `EngineRunner` and the processor.
 */
export function handleRenderMessage(
  message: ToRenderWorker,
  post: (message: FromRenderWorker, transfer?: Transferable[]) => void,
): void {
  try {
    const options: OfflineRenderOptions = {
      sampleRate: message.sampleRate,
      blockSize: message.blockSize,
      startTick: message.startTick,
      endTick: message.endTick,
      tailSeconds: message.tailSeconds,
      onProgress: (progress) => post({ type: "progress", ...progress }),
    };

    const result = renderOffline(message.doc, options);

    if (message.bitDepth === undefined) {
      // Transferred rather than cloned: a four-minute stereo render is ~90 MB,
      // and copying it across the thread boundary would cost more than a
      // second of the rendering it just finished.
      const buffers = result.channels.map((channel) => channel.buffer);
      post(
        {
          type: "done",
          channels: result.channels,
          sampleRate: result.sampleRate,
          frames: result.frames,
          unknownTypes: result.unknownTypes,
          errors: result.errors,
        },
        buffers as Transferable[],
      );
      return;
    }

    const wav = encodeWav(
      { channels: result.channels, sampleRate: result.sampleRate },
      { bitDepth: message.bitDepth },
    );
    post(
      {
        type: "done",
        wav,
        sampleRate: result.sampleRate,
        frames: result.frames,
        unknownTypes: result.unknownTypes,
        errors: result.errors,
      },
      [wav],
    );
  } catch (error) {
    post({
      type: "error",
      message: error instanceof Error ? error.message : String(error),
    });
  }
}

/**
 * The worker global, typed narrowly on purpose.
 *
 * A `/// <reference lib="webworker" />` here would be the idiomatic way to type
 * `self`, and it breaks the app's typecheck: the webworker lib redeclares most
 * of the DOM lib, and TypeScript reports hundreds of conflicts in its own
 * `lib.d.ts` files rather than anything in this repo. The two shapes this file
 * actually uses are cheaper to write out than a second tsconfig.
 */
interface WorkerScope {
  postMessage(message: FromRenderWorker, transfer: Transferable[]): void;
  onmessage: ((event: MessageEvent<ToRenderWorker>) => void) | null;
}

// Guarded so importing this module from the unit suite — which wants
// `handleRenderMessage` and runs in a DOM environment — does not install a
// handler on `window`.
const scope = globalThis as unknown as WorkerScope & { window?: unknown };
if (
  typeof scope.postMessage === "function" &&
  typeof scope.window === "undefined"
) {
  scope.onmessage = (event) => {
    handleRenderMessage(event.data, (message, transfer) =>
      scope.postMessage(message, transfer ?? []),
    );
  };
}
