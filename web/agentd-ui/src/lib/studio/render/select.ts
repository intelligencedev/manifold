import { Canvas2DRenderer } from "./canvas2d";
import { createWebGPURenderer } from "./webgpu";
import type { Renderer, RendererKind } from "./types";

/**
 * Choosing a renderer.
 *
 * WebGPU where a device can be acquired, Canvas2D otherwise. The override
 * exists for two reasons that are worth stating: a user on a machine with a
 * flaky driver needs a way out that does not involve a new build, and support
 * needs "does this reproduce on Canvas2D" to be answerable in one step. It is
 * read from `localStorage` so it survives the reload that usually follows.
 */

export type RendererPreference = "auto" | RendererKind;

export const RENDERER_OVERRIDE_KEY = "studio.renderer";

export function readPreference(): RendererPreference {
  try {
    const stored = globalThis.localStorage?.getItem(RENDERER_OVERRIDE_KEY);
    if (stored === "webgpu" || stored === "canvas2d") return stored;
  } catch {
    // Private browsing and some embedded webviews throw on access rather than
    // returning null. A missing preference is not worth failing a render over.
  }
  return "auto";
}

export function writePreference(preference: RendererPreference): void {
  try {
    if (preference === "auto") {
      globalThis.localStorage?.removeItem(RENDERER_OVERRIDE_KEY);
    } else {
      globalThis.localStorage?.setItem(RENDERER_OVERRIDE_KEY, preference);
    }
  } catch {
    // Same reasoning as above; the preference simply does not persist.
  }
}

export interface CreateRendererOptions {
  canvas: HTMLCanvasElement | OffscreenCanvas;
  /** Defaults to the stored preference. */
  preference?: RendererPreference;
  gpu?: GPU;
}

/**
 * Builds the best available renderer.
 *
 * Never returns null: Canvas2D is the floor, and a host with neither a GPU
 * device nor a 2D context is a host that cannot draw anything at all — the
 * returned renderer reports `lost` in that case and the caller can say so.
 */
export async function createRenderer(
  options: CreateRendererOptions,
): Promise<Renderer> {
  const preference = options.preference ?? readPreference();

  if (preference !== "canvas2d") {
    const gpu = await createWebGPURenderer({
      canvas: options.canvas,
      gpu: options.gpu,
    });
    if (gpu) return gpu;

    // An explicit "webgpu" that cannot be honoured still falls back rather than
    // failing. Forcing it is a debugging aid, not a promise the hardware made.
  }

  return new Canvas2DRenderer(options.canvas);
}
