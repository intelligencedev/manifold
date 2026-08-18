import { describe, expect, it } from "vitest";

import {
  OnScreenMidiSource,
  isBlackKey,
  keyAt,
  layoutKeys,
  type MidiMessage,
} from "@/lib/studio/midi";

function harness() {
  const source = new OnScreenMidiSource({ now: () => 0 });
  const seen: MidiMessage[] = [];
  source.subscribe((event) => seen.push(event.message));
  return { source, seen };
}

describe("the on-screen keyboard", () => {
  it("plays and releases a key", () => {
    const { source, seen } = harness();
    source.press(1, 60);
    source.release(1);
    expect(seen).toEqual([
      { type: "note_on", channel: 0, note: 60, velocity: 100 },
      { type: "note_off", channel: 0, note: 60, velocity: 0 },
    ]);
  });

  it("plays several fingers at once", () => {
    const { source } = harness();
    source.press(1, 60);
    source.press(2, 64);
    source.press(3, 67);
    // Note per pointer, so a chord on a touch screen works.
    expect(source.soundingNotes()).toEqual([60, 64, 67]);
  });

  it("releases the old note when a pointer slides to a new key", () => {
    const { source, seen } = harness();
    source.press(1, 60);
    source.press(1, 62);

    // Without this a glide across the keyboard leaves every key it touched
    // sounding.
    expect(seen.map((m) => m.type)).toEqual(["note_on", "note_off", "note_on"]);
    expect(source.soundingNotes()).toEqual([62]);
  });

  it("does nothing when a pointer is re-pressed on the same key", () => {
    const { source, seen } = harness();
    source.press(1, 60);
    source.press(1, 60);
    // A pointermove within a key fires repeatedly; retriggering would machine-gun
    // the note.
    expect(seen).toHaveLength(1);
  });

  it("ignores the release of a pointer it never saw", () => {
    const { source, seen } = harness();
    source.release(9);
    expect(seen).toEqual([]);
  });

  it("releases everything when the pointer is lost", () => {
    const { source, seen } = harness();
    source.press(1, 60);
    source.press(2, 64);
    seen.length = 0;

    // Dragging out of the window, a touch cancelled by a system gesture, or
    // being unmounted mid-press all end without a pointerup.
    source.allNotesOff();
    expect(seen.map((m) => m.type)).toEqual(["note_off", "note_off"]);
    expect(source.soundingNotes()).toEqual([]);
  });

  it("never sends velocity zero as a note-on", () => {
    const { source, seen } = harness();
    source.press(1, 60, 0);
    // Velocity 0 is a note-off; a soft touch must still be a note.
    expect(seen[0]).toMatchObject({ type: "note_on", velocity: 1 });
  });

  it("needs no host API", async () => {
    expect(await new OnScreenMidiSource().open()).toBe(true);
  });
});

describe("keyboard layout", () => {
  it("knows which notes are black", () => {
    expect(isBlackKey(60)).toBe(false);
    expect(isBlackKey(61)).toBe(true);
    expect(isBlackKey(64)).toBe(false);
    expect(isBlackKey(66)).toBe(true);
  });

  it("tiles the white keys across the full width", () => {
    const keys = layoutKeys(60, 71);
    const whites = keys.filter((key) => !key.black);
    expect(whites).toHaveLength(7);
    expect(whites[0].x).toBe(0);
    expect(whites.at(-1)!.x + whites.at(-1)!.width).toBeCloseTo(1, 10);
  });

  it("puts black keys between their neighbours", () => {
    const keys = layoutKeys(60, 71);
    const c = keys.find((key) => key.note === 60)!;
    const cSharp = keys.find((key) => key.note === 61)!;
    const d = keys.find((key) => key.note === 62)!;

    // Straddling the boundary between the two white keys.
    expect(cSharp.x).toBeGreaterThan(c.x);
    expect(cSharp.x).toBeLessThan(d.x);
    expect(cSharp.width).toBeLessThan(c.width);
  });

  it("draws black keys after whites, so they sit on top", () => {
    const keys = layoutKeys(60, 71);
    const lastWhite = keys.findLastIndex((key) => !key.black);
    const firstBlack = keys.findIndex((key) => key.black);
    expect(firstBlack).toBeGreaterThan(lastWhite);
  });

  it("skips a black key with no white key to anchor to", () => {
    // Starting the range on C# leaves it nothing to sit between; drawing it
    // would put it off the left edge.
    const keys = layoutKeys(61, 71);
    expect(keys.some((key) => key.note === 61)).toBe(false);
  });

  it("hits the black key where it overlaps a white one", () => {
    const keys = layoutKeys(60, 71);
    const cSharp = keys.find((key) => key.note === 61)!;

    // What looks pressed has to be what sounds, so hit-testing reads the same
    // layout the drawing does.
    expect(keyAt(keys, cSharp.x + cSharp.width / 2)).toBe(61);
    expect(keyAt(keys, 0.01)).toBe(60);
  });

  it("returns nothing outside the keyboard", () => {
    const keys = layoutKeys(60, 71);
    expect(keyAt(keys, -0.1)).toBeNull();
    expect(keyAt(keys, 1.5)).toBeNull();
  });

  it("handles a single-key range", () => {
    const keys = layoutKeys(60, 60);
    expect(keys).toHaveLength(1);
    expect(keys[0].width).toBe(1);
  });

  it("returns nothing for a range with no white keys", () => {
    expect(layoutKeys(61, 61)).toEqual([]);
  });
});
