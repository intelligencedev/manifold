import { MidiSourceBase, type MidiInputSource } from "./io";

/**
 * A keyboard drawn on the screen.
 *
 * The other half of "playable with no hardware and no host API". It matters
 * more than it looks: it is the only input that works on a touch screen, and it
 * is how a new user finds out the instrument makes a sound at all.
 *
 * The source owns note tracking rather than the component, because the rules
 * that matter — a pointer sliding off a key, a pointer leaving the window
 * entirely — are about state rather than pixels, and are worth testing without
 * a DOM.
 */

export interface OnScreenOptions {
  channel?: number;
  now?: () => number;
}

export class OnScreenMidiSource
  extends MidiSourceBase
  implements MidiInputSource
{
  readonly kind = "onscreen" as const;

  private readonly channel: number;
  private readonly now: () => number;
  /** Note per active pointer, so several fingers can play at once. */
  private held = new Map<number, number>();

  constructor(options: OnScreenOptions = {}) {
    super();
    this.channel = options.channel ?? 0;
    this.now = options.now ?? (() => performance.now());
  }

  async open(): Promise<boolean> {
    return true;
  }

  close(): void {
    this.allNotesOff();
    this.clearListeners();
  }

  /** A pointer went down on a key. */
  press(pointerId: number, note: number, velocity = 100): void {
    const current = this.held.get(pointerId);
    if (current === note) return;
    // Sliding from one key to another releases the first. Without this a glide
    // across the keyboard leaves every key it touched sounding.
    if (current !== undefined) this.release(pointerId);

    this.held.set(pointerId, note);
    this.emit({
      message: {
        type: "note_on",
        channel: this.channel,
        note,
        velocity: Math.max(1, Math.min(127, Math.round(velocity))),
      },
      time: this.now(),
      portId: "onscreen",
    });
  }

  /** A pointer went up, or left the keyboard. */
  release(pointerId: number): void {
    const note = this.held.get(pointerId);
    if (note === undefined) return;
    this.held.delete(pointerId);
    this.emit({
      message: { type: "note_off", channel: this.channel, note, velocity: 0 },
      time: this.now(),
      portId: "onscreen",
    });
  }

  /**
   * Releases everything.
   *
   * Needed because a pointer can be lost rather than released: dragging out of
   * the window, a touch cancelled by a system gesture, or the component being
   * unmounted mid-press all end without a pointerup.
   */
  allNotesOff(): void {
    for (const pointerId of [...this.held.keys()]) this.release(pointerId);
  }

  /** Notes currently sounding, so the component can highlight them. */
  soundingNotes(): number[] {
    return [...new Set(this.held.values())].sort((a, b) => a - b);
  }
}

/** Semitones within an octave that are black keys. */
const BLACK = new Set([1, 3, 6, 8, 10]);

export function isBlackKey(note: number): boolean {
  return BLACK.has(((note % 12) + 12) % 12);
}

export interface KeyLayout {
  note: number;
  black: boolean;
  /** Left edge as a fraction of the keyboard's width. */
  x: number;
  width: number;
}

/**
 * Lays out a piano keyboard.
 *
 * White keys tile the width; black keys sit between them at roughly two thirds
 * width, overlapping. Pure, so the arithmetic is tested rather than eyeballed —
 * and hit-testing reads the same layout, so what looks pressed is what sounds.
 */
export function layoutKeys(from: number, to: number): KeyLayout[] {
  const notes: number[] = [];
  for (let note = from; note <= to; note++) notes.push(note);

  const whites = notes.filter((note) => !isBlackKey(note));
  if (whites.length === 0) return [];
  const whiteWidth = 1 / whites.length;

  const keys: KeyLayout[] = [];
  let whiteIndex = 0;

  for (const note of notes) {
    if (isBlackKey(note)) continue;
    keys.push({
      note,
      black: false,
      x: whiteIndex * whiteWidth,
      width: whiteWidth,
    });
    whiteIndex++;
  }

  // Black keys after the whites, so they are drawn on top in document order and
  // hit-testing finds them first when scanning backwards.
  const blackWidth = whiteWidth * 0.62;
  for (const note of notes) {
    if (!isBlackKey(note)) continue;
    const leftWhite = keys.find((key) => key.note === note - 1);
    // A black key at the very start of the range has no white key to its left
    // to anchor to; skipping it is better than drawing it off the edge.
    if (!leftWhite) continue;
    keys.push({
      note,
      black: true,
      x: leftWhite.x + whiteWidth - blackWidth / 2,
      width: blackWidth,
    });
  }

  return keys;
}

/** The key at a horizontal position, 0..1. Black keys win where they overlap. */
export function keyAt(keys: readonly KeyLayout[], x: number): number | null {
  for (let i = keys.length - 1; i >= 0; i--) {
    const key = keys[i];
    if (x >= key.x && x < key.x + key.width) return key.note;
  }
  return null;
}
