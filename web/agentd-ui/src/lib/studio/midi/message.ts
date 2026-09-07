/**
 * MIDI messages, as the rest of Studio wants them.
 *
 * Decoded into named fields rather than passed around as raw bytes. A status
 * byte with the channel packed into its low nibble is the wire format's problem,
 * and leaving it decoded at every call site is how a router ends up masking
 * `0xf0` in five places and getting it wrong in one.
 *
 * Running status is deliberately not supported. It is a serial-cable
 * optimisation, and every source Studio reads from — Web MIDI, CoreMIDI, an
 * on-screen key — delivers complete messages already.
 */

export type MidiMessage =
  | { type: "note_on"; channel: number; note: number; velocity: number }
  | { type: "note_off"; channel: number; note: number; velocity: number }
  | {
      type: "control_change";
      channel: number;
      controller: number;
      value: number;
    }
  | { type: "program_change"; channel: number; program: number }
  | { type: "pitch_bend"; channel: number; value: number }
  | { type: "channel_pressure"; channel: number; value: number }
  | { type: "aftertouch"; channel: number; note: number; value: number }
  | { type: "clock" }
  | { type: "start" }
  | { type: "stop" }
  | { type: "continue" };

/** Controller numbers Studio treats specially. */
export const CC_MODULATION = 1;
export const CC_SUSTAIN = 64;
export const CC_ALL_SOUND_OFF = 120;
export const CC_ALL_NOTES_OFF = 123;

/**
 * Decodes one message, or null.
 *
 * Null rather than throwing: a hardware port can deliver a truncated or
 * unrecognised message at any time, and a controller that emits one SysEx byte
 * should not take the audio thread's input path down with it.
 */
export function decodeMidi(data: ArrayLike<number>): MidiMessage | null {
  if (data.length === 0) return null;
  const status = data[0];

  // System realtime, which carries no channel.
  switch (status) {
    case 0xf8:
      return { type: "clock" };
    case 0xfa:
      return { type: "start" };
    case 0xfb:
      return { type: "continue" };
    case 0xfc:
      return { type: "stop" };
  }

  if (status < 0x80) return null;

  const kind = status & 0xf0;
  const channel = status & 0x0f;
  const first = data.length > 1 ? data[1] & 0x7f : 0;
  const second = data.length > 2 ? data[2] & 0x7f : 0;

  switch (kind) {
    case 0x80:
      return { type: "note_off", channel, note: first, velocity: second };
    case 0x90:
      // Velocity zero is a note-off. Controllers send it constantly — it lets
      // them use running status — and an instrument that took it literally
      // would start a silent voice that never ends, so every note held down
      // would leak one until the voice pool ran dry.
      return second === 0
        ? { type: "note_off", channel, note: first, velocity: 0 }
        : { type: "note_on", channel, note: first, velocity: second };
    case 0xa0:
      return { type: "aftertouch", channel, note: first, value: second };
    case 0xb0:
      return {
        type: "control_change",
        channel,
        controller: first,
        value: second,
      };
    case 0xc0:
      return { type: "program_change", channel, program: first };
    case 0xd0:
      return { type: "channel_pressure", channel, value: first };
    case 0xe0:
      // 14 bits, little end first. Centred at 8192, so it is reported as
      // -1..1 with 0 meaning no bend — every consumer wants that rather than
      // the raw number and the centre constant.
      return {
        type: "pitch_bend",
        channel,
        value: (first | (second << 7) | 0) / 8192 - 1,
      };
    default:
      return null;
  }
}

/** Encodes a message for a hardware port. */
export function encodeMidi(message: MidiMessage): number[] {
  switch (message.type) {
    case "note_on":
      return [0x90 | message.channel, message.note, message.velocity];
    case "note_off":
      return [0x80 | message.channel, message.note, message.velocity];
    case "control_change":
      return [0xb0 | message.channel, message.controller, message.value];
    case "program_change":
      return [0xc0 | message.channel, message.program];
    case "channel_pressure":
      return [0xd0 | message.channel, message.value];
    case "aftertouch":
      return [0xa0 | message.channel, message.note, message.value];
    case "pitch_bend": {
      const raw = Math.max(
        0,
        Math.min(16383, Math.round((message.value + 1) * 8192)),
      );
      return [0xe0 | message.channel, raw & 0x7f, (raw >> 7) & 0x7f];
    }
    case "clock":
      return [0xf8];
    case "start":
      return [0xfa];
    case "stop":
      return [0xfc];
    case "continue":
      return [0xfb];
  }
}

/** Middle C is MIDI 60, and every octave label in the UI counts from there. */
export function noteName(note: number): string {
  const names = [
    "C",
    "C#",
    "D",
    "D#",
    "E",
    "F",
    "F#",
    "G",
    "G#",
    "A",
    "A#",
    "B",
  ];
  // Octave numbering follows Yamaha's convention, where MIDI 60 is C3. Which
  // convention hardly matters; being consistent with the piano roll's ruler
  // does, so both read this.
  return `${names[note % 12]}${Math.floor(note / 12) - 2}`;
}
