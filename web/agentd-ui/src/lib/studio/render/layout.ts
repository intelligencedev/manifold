import type { Color, Quad, Scene } from "./types";

/**
 * Turning transport state into rectangles.
 *
 * Pure functions, no canvas, no device. That is deliberate: this is where the
 * decisions a user can see are made — where 0 dB sits on the scale, how long a
 * peak is held, when the clip indicator latches — and none of it should be
 * reachable only through a GPU. Every number below is checkable in jsdom.
 */

/** Colours pulled from the theme, so the canvas follows light/dark like the DOM. */
export interface MeterPalette {
  background: Color;
  /** Normal signal. */
  level: Color;
  /** Above `WARN_DB`, approaching clipping. */
  warn: Color;
  /** At or over full scale. */
  danger: Color;
  /** The held-peak tick. */
  hold: Color;
  /** Gridline at each labelled dB step. */
  grid: Color;
  /** The beat-phase playhead. */
  playhead: Color;
}

export interface MeterState {
  /** Linear peak per channel, 0..1+, as reported by the engine. */
  peak: number[];
  /** Held peak per channel, decayed by the caller. */
  hold: number[];
  /** Latched once a channel has gone over full scale. */
  clipped: boolean[];
  /** Position within the current bar, 0..1. Negative hides the playhead. */
  barPhase: number;
}

/**
 * Bottom of the meter scale.
 *
 * -60 dB rather than -inf: below this a signal is inaudible against any room,
 * and spending half the meter on it wastes the part a user actually reads. The
 * top is +6 so an over is visible as headroom consumed rather than as a bar that
 * simply stops moving.
 */
export const FLOOR_DB = -60;
export const CEILING_DB = 6;
export const WARN_DB = -6;

/** dB marks that get a gridline. */
export const GRID_DB = [0, -6, -12, -24, -36, -48];

/** Linear amplitude to a 0..1 position on the meter scale. */
export function meterPosition(linear: number): number {
  if (!(linear > 0)) return 0;
  const db = 20 * Math.log10(linear);
  const clamped = Math.max(FLOOR_DB, Math.min(CEILING_DB, db));
  return (clamped - FLOOR_DB) / (CEILING_DB - FLOOR_DB);
}

/**
 * Decays a held peak toward the current level.
 *
 * Peak hold exists because a transient can be shorter than a frame at 60 Hz:
 * without it, the loudest moment in a mix is the one most likely to be missed.
 * The decay is exponential in dB — a constant rate in decibels per second — so
 * it looks the same wherever it falls on the scale.
 */
export function decayHold(
  hold: number,
  current: number,
  deltaSeconds: number,
  dbPerSecond = 20,
): number {
  if (current >= hold) return current;
  const decayed = hold * Math.pow(10, (-dbPerSecond * deltaSeconds) / 20);
  return Math.max(current, decayed);
}

export interface MeterLayoutOptions {
  width: number;
  height: number;
  palette: MeterPalette;
  /** Gap between channel bars, in CSS pixels. */
  gap?: number;
  /** Height of the beat-phase strip along the top. */
  playheadHeight?: number;
}

/**
 * Builds the scene for the transport's master meter.
 *
 * Horizontal bars, one per channel, filling left to right, with the level split
 * into normal/warn/danger bands so the eye reads headroom without reading a
 * number. A held-peak tick sits on top, and a latched clip indicator caps the
 * right edge — latched rather than momentary, because a clip that shows for two
 * frames is a clip nobody sees.
 */
export function layoutMeter(
  state: MeterState,
  options: MeterLayoutOptions,
): Scene {
  const { width, height, palette } = options;
  const gap = options.gap ?? 2;
  const playheadHeight = options.playheadHeight ?? 2;
  const quads: Quad[] = [];

  const channels = Math.max(1, state.peak.length);
  const top = playheadHeight > 0 ? playheadHeight + gap : 0;
  const barArea = height - top;
  const barHeight = (barArea - gap * (channels - 1)) / channels;

  // Nothing worth drawing. A ResizeObserver fires with a zero rect while the
  // element is still being laid out, and emitting zero- or negative-height
  // quads for it would push degenerate geometry into both renderers rather
  // than simply skipping a frame.
  if (!(barHeight > 0) || !(width > 0)) {
    return { width, height, background: palette.background, quads: [] };
  }

  // Gridlines first, so level bars paint over them rather than being obscured.
  for (const db of GRID_DB) {
    const at = meterPosition(Math.pow(10, db / 20));
    quads.push({
      x: Math.round(at * width),
      y: top,
      width: 1,
      height: barArea,
      color: palette.grid,
    });
  }

  const warnAt = meterPosition(Math.pow(10, WARN_DB / 20));
  const fullAt = meterPosition(1);

  for (let channel = 0; channel < channels; channel++) {
    const y = top + channel * (barHeight + gap);
    const level = meterPosition(state.peak[channel] ?? 0);

    // Three bands drawn as three quads rather than one gradient: a gradient
    // would need a texture or a fragment shader branch, and the point of the
    // scene format is that everything is a flat rectangle.
    pushBand(
      quads,
      0,
      Math.min(level, warnAt),
      y,
      barHeight,
      width,
      palette.level,
    );
    if (level > warnAt) {
      pushBand(
        quads,
        warnAt,
        Math.min(level, fullAt),
        y,
        barHeight,
        width,
        palette.warn,
      );
    }
    if (level > fullAt) {
      pushBand(quads, fullAt, level, y, barHeight, width, palette.danger);
    }

    const hold = state.hold[channel] ?? 0;
    if (hold > 0) {
      const at = meterPosition(hold);
      quads.push({
        x: Math.min(width - 2, Math.round(at * width)),
        y,
        width: 2,
        height: barHeight,
        color: hold >= 1 ? palette.danger : palette.hold,
      });
    }

    if (state.clipped[channel]) {
      quads.push({
        x: width - 3,
        y,
        width: 3,
        height: barHeight,
        color: palette.danger,
      });
    }
  }

  // The beat-phase strip: a playhead for the bar currently being played, which
  // reads as a visual metronome. A playhead over a timeline arrives with the
  // arrangement in Phase 5; this is the same idea at the scale available now.
  if (playheadHeight > 0 && state.barPhase >= 0) {
    const phase = Math.max(0, Math.min(1, state.barPhase));
    quads.push({
      x: 0,
      y: 0,
      width: Math.max(1, phase * width),
      height: playheadHeight,
      color: palette.playhead,
    });
  }

  return { width, height, background: palette.background, quads };
}

function pushBand(
  quads: Quad[],
  from: number,
  to: number,
  y: number,
  height: number,
  width: number,
  color: Color,
): void {
  const left = from * width;
  const right = to * width;
  if (right <= left) return;
  quads.push({ x: left, y, width: right - left, height, color });
}

/**
 * Parses a CSS colour into the renderer's float RGBA.
 *
 * Handles the forms a theme token actually resolves to here. This repo's
 * palette is Tailwind-style **bare channel triples** — `--color-live: 82 214
 * 163` — designed to be composed as `rgb(var(--color-live) / <alpha>)`, so
 * `getComputedStyle` hands back `"82 214 163"` with no function around it. A
 * parser that only understood `rgb(...)` would silently return the fallback for
 * every colour in the app, and the meter would render in placeholder shades
 * that nobody would immediately recognise as a bug.
 *
 * Also accepts `#rgb`, `#rrggbb`, `#rrggbbaa` and `rgb()`/`rgba()` with either
 * comma or space separators and slash alpha. Anything unrecognised falls back
 * rather than throwing: a colour that cannot be parsed should cost a wrong
 * shade, not a blank canvas.
 */
export function parseColor(text: string, fallback: Color): Color {
  const value = text.trim();
  if (value.startsWith("#")) {
    const hex = value.slice(1);
    const expand = (part: string) => parseInt(part.repeat(2), 16) / 255;
    if (hex.length === 3 || hex.length === 4) {
      return [
        expand(hex[0]),
        expand(hex[1]),
        expand(hex[2]),
        hex.length === 4 ? expand(hex[3]) : 1,
      ];
    }
    if (hex.length === 6 || hex.length === 8) {
      const byte = (at: number) => parseInt(hex.slice(at, at + 2), 16) / 255;
      return [byte(0), byte(2), byte(4), hex.length === 8 ? byte(6) : 1];
    }
    return fallback;
  }

  const match = value.match(/^rgba?\(([^)]+)\)$/i);
  // A bare triple is the common case here, not an edge case: see above.
  const body = match ? match[1] : value;
  const parts = body.split(/[\s,/]+/).filter(Boolean);
  if (parts.length < 3) return fallback;

  const channel = (part: string) =>
    part.endsWith("%") ? parseFloat(part) / 100 : parseFloat(part) / 255;
  const alpha = parts[3]
    ? parts[3].endsWith("%")
      ? parseFloat(parts[3]) / 100
      : parseFloat(parts[3])
    : 1;

  const rgba: Color = [
    channel(parts[0]),
    channel(parts[1]),
    channel(parts[2]),
    alpha,
  ];
  return rgba.some((component) => Number.isNaN(component)) ? fallback : rgba;
}
