import type { Color, Renderer, Scene } from "./types";

/**
 * The reference renderer.
 *
 * Works on every host Studio ships to, needs no device, and is what the WebGPU
 * path is compared against. It is also the honest answer for small surfaces: a
 * meter is a handful of rectangles, and the GPU only starts winning in the
 * thousands. The seam exists so the arrangement canvas and the spectrogram can
 * take the other path without either surface being rewritten.
 */
export class Canvas2DRenderer implements Renderer {
  readonly kind = "canvas2d" as const;

  private context: CanvasRenderingContext2D | null;
  private dpr = 1;
  private destroyed = false;

  constructor(private readonly canvas: HTMLCanvasElement | OffscreenCanvas) {
    this.context = canvas.getContext("2d") as CanvasRenderingContext2D | null;
  }

  /** A 2D context can fail to allocate when too many canvases are live. */
  get available(): boolean {
    return this.context !== null;
  }

  get lost(): boolean {
    return this.destroyed || this.context === null;
  }

  resize(width: number, height: number, dpr: number): void {
    this.dpr = dpr;
    // The backing store is in device pixels; everything drawn is in CSS pixels.
    // Rounding rather than truncating avoids losing the last row on fractional
    // ratios, which is where a one-pixel gap along an edge comes from.
    this.canvas.width = Math.max(1, Math.round(width * dpr));
    this.canvas.height = Math.max(1, Math.round(height * dpr));
  }

  draw(scene: Scene): void {
    const context = this.context;
    if (!context || this.destroyed) return;

    // setTransform rather than scale: scale compounds across frames, so the
    // second frame would be drawn at dpr² and nothing would be visible.
    context.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    context.clearRect(0, 0, scene.width, scene.height);

    if (scene.background) {
      context.fillStyle = css(scene.background);
      context.fillRect(0, 0, scene.width, scene.height);
    }

    for (const quad of scene.quads) {
      context.fillStyle = css(quad.color);
      context.fillRect(quad.x, quad.y, quad.width, quad.height);
    }
  }

  destroy(): void {
    this.destroyed = true;
    this.context = null;
  }
}

function css(color: Color): string {
  const byte = (component: number) =>
    Math.max(0, Math.min(255, Math.round(component * 255)));
  return `rgba(${byte(color[0])}, ${byte(color[1])}, ${byte(color[2])}, ${color[3]})`;
}
