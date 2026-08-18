import { describe, expect, it, vi } from "vitest";

import { QwertyMidiSource, type MidiMessage } from "@/lib/studio/midi";

function harness(baseNote = 60) {
  const source = new QwertyMidiSource({ baseNote, now: () => 0 });
  const seen: MidiMessage[] = [];
  source.subscribe((event) => seen.push(event.message));
  return { source, seen };
}

describe("the computer keyboard as an instrument", () => {
  it("plays the home row as a white-key octave", () => {
    const { source } = harness(60);
    // The layout every tracker and DAW uses; matching it exactly means anyone
    // who has used another one already knows it.
    expect(source.noteFor("KeyZ")).toBe(60);
    expect(source.noteFor("KeyX")).toBe(62);
    expect(source.noteFor("KeyC")).toBe(64);
    expect(source.noteFor("KeyV")).toBe(65);
  });

  it("puts the black keys where a piano puts them", () => {
    const { source } = harness(60);
    expect(source.noteFor("KeyS")).toBe(61);
    expect(source.noteFor("KeyD")).toBe(63);
    // No key between E and F, so KeyF is not a black key.
    expect(source.noteFor("KeyF")).toBeNull();
    expect(source.noteFor("KeyG")).toBe(66);
  });

  it("offers a second octave on the upper rows", () => {
    const { source } = harness(60);
    expect(source.noteFor("KeyQ")).toBe(72);
    expect(source.noteFor("Digit2")).toBe(73);
  });

  it("sends a note on press and off on release", () => {
    const { source, seen } = harness();
    source.keyDown("KeyZ");
    source.keyUp("KeyZ");
    expect(seen).toEqual([
      { type: "note_on", channel: 0, note: 60, velocity: 100 },
      { type: "note_off", channel: 0, note: 60, velocity: 0 },
    ]);
  });

  it("ignores auto-repeat", () => {
    const { source, seen } = harness();
    source.keyDown("KeyZ");
    source.keyDown("KeyZ", true);
    source.keyDown("KeyZ", true);
    // Holding a key means holding a note, not retriggering it sixty times a
    // second.
    expect(seen).toHaveLength(1);
  });

  it("ignores a repeat the host did not flag", () => {
    const { source, seen } = harness();
    source.keyDown("KeyZ");
    source.keyDown("KeyZ");
    // A key cannot be pressed twice without being released; trusting the event
    // stream here means a dropped keyup leaks a stuck note.
    expect(seen).toHaveLength(1);
  });

  it("does not consume a key that means nothing musical", () => {
    const { source } = harness();
    expect(source.keyDown("KeyF")).toBe(false);
    expect(source.keyUp("KeyF")).toBe(false);
  });

  it("releases everything when focus is lost", () => {
    const { source, seen } = harness();
    source.keyDown("KeyZ");
    source.keyDown("KeyX");
    seen.length = 0;

    // A browser stops delivering keyup once the window loses focus, so a note
    // held while switching applications would sound forever.
    source.allNotesOff();
    expect(seen.map((m) => m.type)).toEqual(["note_off", "note_off"]);
  });

  it("shifts octave and releases what was held", () => {
    const { source, seen } = harness(60);
    source.keyDown("KeyZ");
    seen.length = 0;

    source.keyDown("ArrowRight");
    expect(source.octaveBase).toBe(72);
    // The held note belonged to the old octave; leaving it sounding would give
    // a note whose key no longer releases it.
    expect(seen.map((m) => m.type)).toEqual(["note_off"]);
    expect(source.noteFor("KeyZ")).toBe(72);
  });

  it("refuses an octave shift that would leave the MIDI range", () => {
    const { source } = harness(120);
    source.keyDown("ArrowRight");
    // The upper row reaches 16 semitones above the base, so 120 is already the
    // top. Wrapping or clamping mid-layout would scatter the keys.
    expect(source.octaveBase).toBe(120);

    const low = harness(0).source;
    low.keyDown("ArrowLeft");
    expect(low.octaveBase).toBe(0);
  });

  it("adjusts velocity with the arrow keys", () => {
    const { source, seen } = harness();
    source.keyDown("ArrowUp");
    source.keyDown("KeyZ");
    expect(seen[0]).toMatchObject({ velocity: 116 });
  });

  it("never lets velocity reach zero", () => {
    const { source, seen } = harness();
    for (let i = 0; i < 20; i++) source.keyDown("ArrowDown");
    source.keyDown("KeyZ");
    // Velocity 0 is a note-off in MIDI, so a "quietest" setting of zero would
    // silently stop notes rather than play them softly.
    expect(source.currentVelocity).toBe(1);
    expect(seen[0]).toMatchObject({ type: "note_on", velocity: 1 });
  });

  it("stops everything when closed", () => {
    const { source, seen } = harness();
    source.keyDown("KeyZ");
    seen.length = 0;
    source.close();
    expect(seen.map((m) => m.type)).toEqual(["note_off"]);
  });

  it("reports itself available without any host support", async () => {
    // This is the only way to play a note on the desktop app until the native
    // bridge lands, so it must never depend on a host API.
    expect(await new QwertyMidiSource().open()).toBe(true);
  });
});
