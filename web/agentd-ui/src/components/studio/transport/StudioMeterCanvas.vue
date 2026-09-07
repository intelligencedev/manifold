<template>
  <canvas
    ref="canvasElement"
    class="block h-full w-full"
    role="img"
    :aria-label="label"
    :data-renderer="rendererKind"
  />
</template>

<script setup lang="ts">
// The first surface drawn through the renderer seam.
//
// Small on purpose: a stereo meter is a couple of dozen rectangles, which
// Canvas2D handles without breathing hard. The point is not that this surface
// needs a GPU — it is that the seam is proven on something visible and cheap
// before the arrangement canvas and the spectrogram depend on it.
//
// This component owns the things that are genuinely per-surface: the animation
// loop, the backing-store size, peak-hold state and the theme palette. It owns
// no geometry — that is `layout.ts`, which is pure and tested without a canvas.
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";

import {
  createRenderer,
  decayHold,
  layoutMeter,
  parseColor,
  type Color,
  type MeterPalette,
  type Renderer,
  type RendererPreference,
} from "@/lib/studio/render";

const props = withDefaults(
  defineProps<{
    /** Linear peak per channel, as the engine reports it. */
    peak: number[];
    /** Position within the current bar, 0..1. Negative hides the playhead. */
    barPhase?: number;
    /** Forces a renderer; defaults to the stored preference. */
    preference?: RendererPreference;
  }>(),
  { barPhase: -1, preference: undefined },
);

const canvasElement = ref<HTMLCanvasElement | null>(null);
const rendererKind = ref<string>("pending");

let renderer: Renderer | null = null;
let frame = 0;
let observer: ResizeObserver | null = null;
let lastFrameTime = 0;
let disposed = false;

const hold = ref<number[]>([]);
const clipped = ref<boolean[]>([]);

const label = computed(() => {
  const loudest = Math.max(0, ...props.peak);
  const db = loudest > 0 ? 20 * Math.log10(loudest) : -Infinity;
  return `Master level ${db === -Infinity ? "silent" : `${db.toFixed(1)} decibels`}`;
});

/**
 * Reads the palette from CSS custom properties.
 *
 * The canvas cannot inherit a theme, so the theme is sampled from the element
 * and handed to layout as data. Re-read whenever the document's theme attribute
 * changes, which is what keeps the meter in step with a light/dark toggle
 * instead of staying on last session's colours until a reload.
 */
function readPalette(element: HTMLElement): MeterPalette {
  const style = getComputedStyle(element);
  const token = (name: string, fallback: Color): Color =>
    parseColor(style.getPropertyValue(name), fallback);

  const dim = (color: Color, alpha: number): Color => [
    color[0],
    color[1],
    color[2],
    alpha,
  ];

  const live = token("--color-live", [0.32, 0.84, 0.64, 1]);
  const warning = token("--color-warning", [0.89, 0.71, 0.35, 1]);
  const danger = token("--color-danger", [0.87, 0.4, 0.45, 1]);
  const border = token("--color-border", [0.15, 0.21, 0.26, 1]);
  const surface = token("--color-surface", [0.07, 0.1, 0.13, 1]);

  return {
    background: surface,
    level: live,
    warn: warning,
    danger,
    // The hold tick is the same hue as the signal but brighter, so it reads as
    // "where this just was" rather than as a separate quantity.
    hold: [
      Math.min(1, live[0] + 0.35),
      Math.min(1, live[1] + 0.35),
      Math.min(1, live[2] + 0.35),
      1,
    ],
    grid: dim(border, 0.85),
    playhead: dim(live, 0.7),
  };
}

let palette: MeterPalette | null = null;

async function build(): Promise<void> {
  const canvas = canvasElement.value;
  if (!canvas || disposed) return;

  renderer?.destroy();
  renderer = await createRenderer({ canvas, preference: props.preference });
  if (disposed) {
    renderer.destroy();
    renderer = null;
    return;
  }
  rendererKind.value = renderer.kind;
  palette = readPalette(canvas);
  applySize();
}

function applySize(): void {
  const canvas = canvasElement.value;
  if (!canvas || !renderer) return;
  const rect = canvas.getBoundingClientRect();
  // A zero-size rect happens while the element is still being laid out; sizing
  // a backing store to zero and then drawing throws in WebGPU.
  if (rect.width < 1 || rect.height < 1) return;
  renderer.resize(rect.width, rect.height, window.devicePixelRatio || 1);
}

function tick(now: number): void {
  frame = requestAnimationFrame(tick);
  const canvas = canvasElement.value;
  if (!renderer || !canvas || !palette) return;

  // A lost device freezes the last frame on screen and looks like a hang, so
  // rebuild instead. `build` is async; the guard stops it being re-entered on
  // every frame until it finishes.
  if (renderer.lost && rendererKind.value !== "rebuilding") {
    rendererKind.value = "rebuilding";
    void build();
    return;
  }

  const delta = lastFrameTime
    ? Math.min(0.25, (now - lastFrameTime) / 1000)
    : 0;
  lastFrameTime = now;

  const channels = props.peak.length || 2;
  if (hold.value.length !== channels) {
    hold.value = new Array(channels).fill(0);
    clipped.value = new Array(channels).fill(false);
  }
  for (let channel = 0; channel < channels; channel++) {
    const current = props.peak[channel] ?? 0;
    hold.value[channel] = decayHold(hold.value[channel], current, delta);
    if (current >= 1) clipped.value[channel] = true;
  }

  const rect = canvas.getBoundingClientRect();
  if (rect.width < 1 || rect.height < 1) return;

  renderer.draw(
    layoutMeter(
      {
        peak: props.peak,
        hold: hold.value,
        clipped: clipped.value,
        barPhase: props.barPhase,
      },
      { width: rect.width, height: rect.height, palette },
    ),
  );
}

/** Clears the latched clip indicators. */
function resetClip(): void {
  clipped.value = clipped.value.map(() => false);
}
defineExpose({ resetClip, rendererKind });

onMounted(async () => {
  await build();
  observer = new ResizeObserver(() => applySize());
  if (canvasElement.value) observer.observe(canvasElement.value);
  frame = requestAnimationFrame(tick);
});

onBeforeUnmount(() => {
  disposed = true;
  cancelAnimationFrame(frame);
  observer?.disconnect();
  renderer?.destroy();
  renderer = null;
});

// Forcing a renderer rebuilds rather than restyles: the two implementations
// hold different resources and there is nothing to reuse between them.
watch(
  () => props.preference,
  () => void build(),
);
</script>
