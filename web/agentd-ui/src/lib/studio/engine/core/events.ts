/**
 * Sample-accurate event scheduling.
 *
 * Events carry an offset in samples from the start of the block rather than a
 * timestamp. That is what makes a note land on the sample the tempo map says it
 * should, instead of being quantised to the 128-sample block boundary — which
 * at 48 kHz is 2.7 ms of jitter, audible as sloppy timing on fast material.
 */

export type MidiEventKind =
  | "note_on"
  | "note_off"
  | "control_change"
  | "pitch_bend"
  | "aftertouch"
  | "all_notes_off";

export interface MidiEvent {
  /** Samples from the start of the current block. */
  frame: number;
  kind: MidiEventKind;
  channel: number;
  /** Note number, controller number, or unused depending on kind. */
  a: number;
  /** Velocity, controller value, or unused depending on kind. */
  b: number;
}

/** A parameter change scheduled within a block. */
export interface ParamEvent {
  frame: number;
  param: string;
  value: number;
}

/**
 * The events delivered to one node for one block.
 *
 * Ordering is by frame, and ties keep insertion order. Determinism requires
 * that two events on the same sample always resolve the same way: a note-off
 * and a note-on at the same frame produce a different sound depending on which
 * runs first, so the order cannot be left to chance.
 */
export class EventQueue {
  private midiEvents: MidiEvent[] = [];
  private paramEvents: ParamEvent[] = [];

  get midi(): readonly MidiEvent[] {
    return this.midiEvents;
  }

  get params(): readonly ParamEvent[] {
    return this.paramEvents;
  }

  get length(): number {
    return this.midiEvents.length + this.paramEvents.length;
  }

  pushMidi(event: MidiEvent): void {
    this.midiEvents.push(event);
  }

  pushParam(event: ParamEvent): void {
    this.paramEvents.push(event);
  }

  clear(): void {
    this.midiEvents.length = 0;
    this.paramEvents.length = 0;
  }

  /**
   * Sorts by frame, preserving insertion order among equal frames.
   *
   * Array.prototype.sort is required to be stable, so this is a stable sort by
   * construction — which is the property the ordering guarantee rests on.
   */
  sort(): void {
    this.midiEvents.sort((a, b) => a.frame - b.frame);
    this.paramEvents.sort((a, b) => a.frame - b.frame);
  }

  /**
   * The frames at which something happens inside `(0, blockSize)`.
   *
   * The engine renders a block in pieces split at these points, so a node's
   * inner loop never has to check for events per sample. Frame 0 is excluded
   * because the block already starts there, and anything at or beyond
   * blockSize belongs to a later block.
   */
  splitPoints(blockSize: number): number[] {
    const points = new Set<number>();
    for (const event of this.midiEvents) {
      if (event.frame > 0 && event.frame < blockSize) points.add(event.frame);
    }
    for (const event of this.paramEvents) {
      if (event.frame > 0 && event.frame < blockSize) points.add(event.frame);
    }
    return [...points].sort((a, b) => a - b);
  }

  /** The events landing in `[from, to)`, with frames rebased onto the slice. */
  slice(from: number, to: number): EventQueue {
    const out = new EventQueue();
    for (const event of this.midiEvents) {
      if (event.frame >= from && event.frame < to) {
        out.pushMidi({ ...event, frame: event.frame - from });
      }
    }
    for (const event of this.paramEvents) {
      if (event.frame >= from && event.frame < to) {
        out.pushParam({ ...event, frame: event.frame - from });
      }
    }
    return out;
  }
}
