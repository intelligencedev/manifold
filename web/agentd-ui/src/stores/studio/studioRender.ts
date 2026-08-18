import { computed, ref, type Ref } from "vue";

import type { BitDepth } from "@/lib/studio/engine/codec/wav";
import {
  RenderCancelled,
  startRenderJob,
  type RenderJob,
} from "@/lib/studio/engine/offline/renderJob";
import type { StudioDocument } from "@/types/studio";

/**
 * Offline rendering, as the store sees it.
 *
 * One render at a time. Concurrent renders would compete for cores with the
 * audio thread, and the second would finish into a UI that has already moved
 * on; starting a new one cancels the old, which is also what the button does
 * when a user changes their mind about the range.
 */

export interface StudioRenderOptions {
  doc: Ref<StudioDocument | null>;
  /** Injected in tests, where Worker does not exist. */
  createWorker?: () => Worker;
}

export interface RenderRangeOptions {
  startTick?: number;
  endTick?: number;
  tailSeconds?: number;
  bitDepth?: BitDepth;
  sampleRate?: number;
}

export function createStudioRender(options: StudioRenderOptions) {
  const rendering = ref(false);
  const progress = ref(0);
  const lastError = ref("");
  /** The finished render, held so the view can offer it for download. */
  const result = ref<{ blob: Blob; name: string; frames: number } | null>(null);

  let job: RenderJob | null = null;

  async function render(range: RenderRangeOptions = {}): Promise<boolean> {
    const doc = options.doc.value;
    if (!doc) return false;

    cancel();
    rendering.value = true;
    progress.value = 0;
    lastError.value = "";
    result.value = null;

    const bitDepth = range.bitDepth ?? 24;
    job = startRenderJob({
      doc,
      sampleRate: range.sampleRate,
      startTick: range.startTick,
      endTick: range.endTick,
      tailSeconds: range.tailSeconds ?? 2,
      bitDepth,
      onProgress: (update) => {
        progress.value = update.fraction;
      },
      createWorker: options.createWorker,
    });

    try {
      const rendered = await job.result;
      if (!rendered.wav) throw new Error("render produced no audio");
      result.value = {
        blob: new Blob([rendered.wav], { type: "audio/wav" }),
        name: `${doc.name || "render"}.wav`,
        frames: rendered.frames,
      };
      // Reported rather than thrown: the file is still usable, and a node the
      // engine could not build is worth saying out loud rather than leaving the
      // user to notice an instrument missing from the mix.
      if (rendered.unknownTypes.length > 0) {
        lastError.value = `rendered without unsupported nodes: ${rendered.unknownTypes.join(", ")}`;
      } else if (rendered.errors.length > 0) {
        lastError.value = rendered.errors[0];
      }
      return true;
    } catch (error) {
      // A cancelled render is a user action, not a failure to report.
      if (!(error instanceof RenderCancelled)) {
        lastError.value =
          error instanceof Error ? error.message : String(error);
      }
      return false;
    } finally {
      rendering.value = false;
      job = null;
    }
  }

  function cancel(): void {
    job?.cancel();
    job = null;
  }

  return {
    rendering: computed(() => rendering.value),
    progress: computed(() => progress.value),
    lastError,
    result: computed(() => result.value),
    render,
    cancel,
  };
}

export type StudioRender = ReturnType<typeof createStudioRender>;
