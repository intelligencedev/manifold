/**
 * The renderer seam.
 *
 * Two implementations of one interface: `Canvas2DRenderer`, which is the
 * reference and works everywhere, and `WebGPURenderer`, which is used wherever a
 * device can be acquired. Studio's dense surfaces — waveforms, spectrograms,
 * meters, the arrangement canvas — are all the same shape of problem: thousands
 * of axis-aligned rectangles, redrawn every frame.
 *
 * **A scene is plain data.** Renderers do not know what a meter is; they draw
 * quads. Layout math turns state into quads and lives in `layout.ts`, where it
 * is testable in jsdom without a canvas of any kind, and where hit-testing and
 * measurement stay reachable from ordinary code. That split is what keeps the
 * two implementations honestly comparable: given the same scene they must
 * produce the same picture, and there is no second copy of the geometry to
 * drift.
 *
 * Rectangles specifically, rather than a general drawing API. A `Renderer` that
 * exposed paths and text would be a re-implementation of Canvas2D that WebGPU
 * cannot honour without a tessellator and a glyph atlas — at which point the
 * GPU path would be slower, not faster. Quads map to one instanced draw call.
 * Text stays in the DOM, where it is selectable, translatable and accessible.
 */

/** Straight (non-premultiplied) RGBA, each channel 0..1. */
export type Color = readonly [number, number, number, number];

/**
 * One rectangle, in CSS pixels with the origin at the top left.
 *
 * CSS pixels rather than device pixels: layout should not need to know the
 * display's scale factor, and the renderer already has to handle it for the
 * backing store.
 */
export interface Quad {
  x: number;
  y: number;
  width: number;
  height: number;
  color: Color;
}

/** Everything needed to draw one frame. */
export interface Scene {
  /** Logical size in CSS pixels. */
  width: number;
  height: number;
  /** Painted before the quads. Omit for transparent. */
  background?: Color;
  quads: Quad[];
}

export type RendererKind = "webgpu" | "canvas2d";

export interface Renderer {
  readonly kind: RendererKind;

  /**
   * Resizes the backing store.
   *
   * `dpr` is separate from the CSS size because they change independently: a
   * window moved to a different display changes the ratio while the layout size
   * stays put. Ignoring it is the classic cause of a blurry canvas.
   */
  resize(width: number, height: number, dpr: number): void;

  /** Draws one frame. Cheap enough to call from requestAnimationFrame. */
  draw(scene: Scene): void;

  /**
   * True once the underlying device or context has gone away.
   *
   * A GPU device is not forever: a driver update, a sleep/wake cycle, or the
   * browser reclaiming resources from a background tab all destroy it. The host
   * polls this and rebuilds rather than silently freezing the last frame on
   * screen, which is what happens if nobody checks.
   */
  readonly lost: boolean;

  destroy(): void;
}
