import { MidiSourceBase, type MidiInputSource } from "./io";

/**
 * The computer keyboard as an instrument.
 *
 * This is not a convenience. WKWebView has no Web MIDI — measured in Phase 0 —
 * so until the native bridge lands this and the on-screen keyboard are the only
 * way to play a note on the desktop app at all, and they stay the only way on a
 * machine with no controller plugged in.
 *
 * The layout is the one every tracker and DAW uses: the home row is a white-key
 * octave and the row above holds the black keys where they fall on a piano. It
 * is worth matching exactly, because anyone who has used another DAW already
 * knows it and anyone who has not will learn it once.
 */

/** Physical keys, so the layout survives a non-QWERTY keyboard mapping. */
const LOWER_WHITE = [
  "KeyZ",
  "KeyX",
  "KeyC",
  "KeyV",
  "KeyB",
  "KeyN",
  "KeyM",
  "Comma",
  "Period",
  "Slash",
];
const LOWER_BLACK: Record<string, number> = {
  KeyS: 1,
  KeyD: 3,
  KeyG: 6,
  KeyH: 8,
  KeyJ: 10,
  KeyL: 13,
  Semicolon: 15,
};
const UPPER_WHITE = [
  "KeyQ",
  "KeyW",
  "KeyE",
  "KeyR",
  "KeyT",
  "KeyY",
  "KeyU",
  "KeyI",
  "KeyO",
  "KeyP",
];
const UPPER_BLACK: Record<string, number> = {
  Digit2: 1,
  Digit3: 3,
  Digit5: 6,
  Digit6: 8,
  Digit7: 10,
  Digit9: 13,
  Digit0: 15,
};

/** Semitone offsets of the white keys within two octaves. */
const WHITE_STEPS = [0, 2, 4, 5, 7, 9, 11, 12, 14, 16];

export interface QwertyOptions {
  /** MIDI note the lower row's leftmost key plays. Defaults to C3. */
  baseNote?: number;
  channel?: number;
  /** Injected in tests. */
  now?: () => number;
}

export class QwertyMidiSource
  extends MidiSourceBase
  implements MidiInputSource
{
  readonly kind = "qwerty" as const;

  private baseNote: number;
  private readonly channel: number;
  private readonly now: () => number;
  private velocity = 100;
  private held = new Map<string, number>();
  private opened = false;

  constructor(options: QwertyOptions = {}) {
    super();
    this.baseNote = options.baseNote ?? 60;
    this.channel = options.channel ?? 0;
    this.now = options.now ?? (() => performance.now());
  }

  async open(): Promise<boolean> {
    this.opened = true;
    return true;
  }

  close(): void {
    this.allNotesOff();
    this.opened = false;
    this.clearListeners();
  }

  get octaveBase(): number {
    return this.baseNote;
  }

  get currentVelocity(): number {
    return this.velocity;
  }

  /**
   * Handles a key press. Returns true when the key was consumed.
   *
   * The caller decides where keys come from and whether a text field has focus;
   * this only says whether the key meant something musical, so the same source
   * works behind a global listener or a focused element.
   */
  keyDown(code: string, repeat = false): boolean {
    // Auto-repeat would retrigger the note dozens of times a second while a key
    // is simply held, which is not what holding a key means.
    if (repeat) return true;

    switch (code) {
      case "ArrowLeft":
        this.shiftOctave(-1);
        return true;
      case "ArrowRight":
        this.shiftOctave(1);
        return true;
      case "ArrowDown":
        this.setVelocity(this.velocity - 16);
        return true;
      case "ArrowUp":
        this.setVelocity(this.velocity + 16);
        return true;
    }

    const note = this.noteFor(code);
    if (note === null) return false;
    // Already sounding: a key cannot be pressed twice without being released,
    // and trusting the host's event stream here means a dropped keyup leaks a
    // stuck note.
    if (this.held.has(code)) return true;

    this.held.set(code, note);
    this.emit({
      message: {
        type: "note_on",
        channel: this.channel,
        note,
        velocity: this.velocity,
      },
      time: this.now(),
      portId: "qwerty",
    });
    return true;
  }

  keyUp(code: string): boolean {
    const note = this.held.get(code);
    if (note === undefined) return false;
    this.held.delete(code);
    this.emit({
      message: { type: "note_off", channel: this.channel, note, velocity: 0 },
      time: this.now(),
      portId: "qwerty",
    });
    return true;
  }

  /**
   * Releases everything.
   *
   * Called when the window loses focus, because a browser stops delivering
   * keyup once it does — so a note held while switching applications would
   * sound forever.
   */
  allNotesOff(): void {
    for (const [code] of [...this.held]) this.keyUp(code);
  }

  setVelocity(value: number): void {
    // 1 is the floor: velocity 0 is a note-off in MIDI, so a "quietest" setting
    // of zero would silently stop notes instead of playing them softly.
    this.velocity = Math.max(1, Math.min(127, Math.round(value)));
  }

  shiftOctave(direction: number): void {
    const next = this.baseNote + direction * 12;
    // Clamped so the two rows stay inside the MIDI range: the upper row reaches
    // 16 semitones above the base.
    if (next < 0 || next + 16 > 127) return;
    this.allNotesOff();
    this.baseNote = next;
  }

  /** The note a physical key plays, or null. */
  noteFor(code: string): number | null {
    const lowerWhite = LOWER_WHITE.indexOf(code);
    if (lowerWhite >= 0) return this.baseNote + WHITE_STEPS[lowerWhite];
    if (code in LOWER_BLACK) return this.baseNote + LOWER_BLACK[code];

    const upperWhite = UPPER_WHITE.indexOf(code);
    if (upperWhite >= 0) return this.baseNote + 12 + WHITE_STEPS[upperWhite];
    if (code in UPPER_BLACK) return this.baseNote + 12 + UPPER_BLACK[code];

    return null;
  }

  get isOpen(): boolean {
    return this.opened;
  }
}
