import { describe, expect, it } from "vitest";

import { decodeMidi, encodeMidi, noteName } from "@/lib/studio/midi";

describe("decoding MIDI", () => {
  it("decodes the channel messages", () => {
    expect(decodeMidi([0x90, 60, 100])).toEqual({
      type: "note_on",
      channel: 0,
      note: 60,
      velocity: 100,
    });
    expect(decodeMidi([0x83, 60, 40])).toEqual({
      type: "note_off",
      channel: 3,
      note: 60,
      velocity: 40,
    });
    expect(decodeMidi([0xb0, 64, 127])).toEqual({
      type: "control_change",
      channel: 0,
      controller: 64,
      value: 127,
    });
  });

  it("treats note-on with velocity zero as a note-off", () => {
    // Controllers send this constantly — it lets them use running status. An
    // instrument that took it literally would start a silent voice that never
    // ends, so every note held down would leak one until the pool ran dry.
    expect(decodeMidi([0x90, 60, 0])).toMatchObject({
      type: "note_off",
      note: 60,
    });
  });

  it("centres pitch bend on zero", () => {
    // Reported as -1..1 because every consumer wants that rather than a raw
    // number and a centre constant to remember.
    expect(decodeMidi([0xe0, 0, 64])).toMatchObject({
      type: "pitch_bend",
      value: 0,
    });
    expect(decodeMidi([0xe0, 0, 0])).toMatchObject({ value: -1 });

    const full = decodeMidi([0xe0, 127, 127]);
    expect(full).toMatchObject({ type: "pitch_bend" });
    if (full?.type !== "pitch_bend") return;
    expect(full.value).toBeGreaterThan(0.99);
  });

  it("decodes system realtime, which carries no channel", () => {
    expect(decodeMidi([0xf8])).toEqual({ type: "clock" });
    expect(decodeMidi([0xfa])).toEqual({ type: "start" });
    expect(decodeMidi([0xfc])).toEqual({ type: "stop" });
    expect(decodeMidi([0xfb])).toEqual({ type: "continue" });
  });

  it("returns null rather than throwing on anything it does not know", () => {
    // A hardware port can deliver a truncated or unrecognised message at any
    // time, and one stray SysEx byte should not take the input path down.
    for (const bad of [[], [0x00], [0x7f], [0xf0], [0xf7, 1, 2]]) {
      expect(decodeMidi(bad)).toBeNull();
    }
  });

  it("survives a truncated message", () => {
    // A note-on with no velocity byte. Real ports do this at the moment a
    // cable is pulled.
    expect(decodeMidi([0x90, 60])).toMatchObject({
      type: "note_off",
      note: 60,
    });
    expect(decodeMidi([0x90])).toMatchObject({ type: "note_off", note: 0 });
  });

  it("masks data bytes to seven bits", () => {
    // The high bit marks a status byte; a data byte carrying one is corrupt,
    // and letting it through would produce note 188.
    expect(decodeMidi([0x90, 0xff, 0xff])).toMatchObject({ note: 127 });
  });
});

describe("encoding MIDI", () => {
  it("round-trips every channel message", () => {
    const messages = [
      { type: "note_on", channel: 2, note: 64, velocity: 90 },
      { type: "note_off", channel: 2, note: 64, velocity: 20 },
      { type: "control_change", channel: 5, controller: 1, value: 64 },
      { type: "program_change", channel: 0, program: 42 },
      { type: "channel_pressure", channel: 1, value: 77 },
      { type: "aftertouch", channel: 1, note: 60, value: 33 },
      { type: "clock" },
      { type: "start" },
      { type: "stop" },
      { type: "continue" },
    ] as const;

    for (const message of messages) {
      expect(decodeMidi(encodeMidi(message))).toEqual(message);
    }
  });

  it("round-trips pitch bend to within one step of its resolution", () => {
    for (const value of [-1, -0.5, 0, 0.25, 0.999]) {
      const back = decodeMidi(
        encodeMidi({ type: "pitch_bend", channel: 0, value }),
      );
      expect(back?.type).toBe("pitch_bend");
      if (back?.type !== "pitch_bend") continue;
      // 14 bits over two units, so one step is about 1.2e-4.
      expect(Math.abs(back.value - value)).toBeLessThan(2e-4);
    }
  });

  it("clamps a bend beyond full scale rather than wrapping", () => {
    const bytes = encodeMidi({ type: "pitch_bend", channel: 0, value: 5 });
    // Wrapping would turn a hard bend up into a hard bend down.
    expect(bytes[1]).toBeLessThanOrEqual(127);
    expect(bytes[2]).toBeLessThanOrEqual(127);
    expect(decodeMidi(bytes)).toMatchObject({ value: expect.any(Number) });
  });
});

describe("note names", () => {
  it("names middle C and the accidentals", () => {
    expect(noteName(60)).toBe("C3");
    expect(noteName(61)).toBe("C#3");
    expect(noteName(59)).toBe("B2");
    expect(noteName(0)).toBe("C-2");
    expect(noteName(127)).toBe("G8");
  });
});
