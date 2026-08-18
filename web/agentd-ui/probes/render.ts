// Entry point for the renderer e2e probe, bundled by vite.renderprobe.config.ts
// and injected into a page by e2e/studio-renderer.spec.ts.
//
// It imports the real renderer modules rather than reimplementing them, so what
// the browser runs is the code the app ships. Injected as a script tag rather
// than served, so the probe never appears in a production build.
import { createRenderer, layoutMeter } from "../src/lib/studio/render";
import type {
  MeterPalette,
  RendererPreference,
} from "../src/lib/studio/render";

const palette: MeterPalette = {
  background: [0, 0, 0, 1],
  level: [0, 1, 0, 1],
  warn: [1, 1, 0, 1],
  danger: [1, 0, 0, 1],
  hold: [1, 1, 1, 1],
  grid: [0.2, 0.2, 0.2, 1],
  playhead: [0, 0.5, 1, 1],
};

export interface RenderProbeResult {
  kind: string;
  /** `navigator.gpu` exists. */
  gpuPresent: boolean;
  /**
   * An adapter was actually returned.
   *
   * Not the same question as `gpuPresent`, and the difference is not academic:
   * headless Chromium exposes `navigator.gpu` and then hands back no adapter,
   * because there is no GPU behind it. Anything deciding "should this host be
   * on the WebGPU path" has to ask this one.
   */
  adapterPresent: boolean;
  quads: number;
  /** Centre pixel of the first channel's bar, as RGBA bytes. */
  pixel: number[] | null;
  error?: string;
}

/**
 * Draws one frame through the seam and reads a pixel back.
 *
 * Reading a pixel is the point. Asserting only that a renderer was selected
 * would pass for a WebGPU path that acquires a device, builds a pipeline and
 * draws nothing at all — which is precisely the failure a GPU backend is prone
 * to, and precisely what a unit test with a stubbed device cannot see.
 */
async function probe(
  preference: RendererPreference,
): Promise<RenderProbeResult> {
  const width = 200;
  const height = 40;

  const canvas = document.createElement("canvas");
  canvas.style.width = `${width}px`;
  canvas.style.height = `${height}px`;
  document.body.appendChild(canvas);

  const gpu = (navigator as Navigator & { gpu?: GPU }).gpu;
  const gpuPresent = Boolean(gpu);
  let adapterPresent = false;
  try {
    adapterPresent = Boolean(await gpu?.requestAdapter());
  } catch {
    adapterPresent = false;
  }

  try {
    const renderer = await createRenderer({ canvas, preference });
    renderer.resize(width, height, 1);

    // A loud signal, so the first channel's bar certainly covers the sample
    // point and the expected colour is unambiguous.
    const scene = layoutMeter(
      {
        peak: [1, 1],
        hold: [1, 1],
        clipped: [false, false],
        barPhase: 0.5,
      },
      { width, height, palette },
    );
    renderer.draw(scene);

    // createImageBitmap works for both a 2D and a WebGPU canvas, which a
    // getImageData-based readback would not.
    const bitmap = await createImageBitmap(canvas);
    const readback = document.createElement("canvas");
    readback.width = bitmap.width;
    readback.height = bitmap.height;
    const context = readback.getContext("2d");
    let pixel: number[] | null = null;
    if (context) {
      context.drawImage(bitmap, 0, 0);
      // Left end of the first channel's bar: inside the level band for a
      // full-scale signal under any of the layout's sizing choices.
      const data = context.getImageData(
        4,
        Math.round(height * 0.45),
        1,
        1,
      ).data;
      pixel = [data[0], data[1], data[2], data[3]];
    }

    return {
      kind: renderer.kind,
      gpuPresent,
      adapterPresent,
      quads: scene.quads.length,
      pixel,
    };
  } catch (error) {
    return {
      kind: "error",
      gpuPresent,
      adapterPresent,
      quads: 0,
      pixel: null,
      error: error instanceof Error ? error.message : String(error),
    };
  }
}

(
  globalThis as unknown as { studioRenderProbe: typeof probe }
).studioRenderProbe = probe;
