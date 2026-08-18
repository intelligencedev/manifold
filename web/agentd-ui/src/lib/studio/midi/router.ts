import type { MidiInputSource, TimedMessage } from "./io";
import {
  CC_ALL_NOTES_OFF,
  CC_ALL_SOUND_OFF,
  type MidiMessage,
} from "./message";

/**
 * Where a message goes once it arrives.
 *
 * Several sources feed one router, and it decides which instrument hears them.
 * Keeping that decision here rather than in each source means the QWERTY
 * keyboard and a hardware controller behave identically, which is the whole
 * point of the source abstraction.
 *
 * **Notes reach instruments through the same queue the sequencer uses.** Live
 * input is timestamped into the next block rather than played the instant it
 * arrives. That costs one block of latency — 2.7 ms at 128 frames — and buys
 * the thing the engine is built around: an instrument responds identically to a
 * key press and to the same note in a clip, so a golden render covers both.
 */

export interface RoutedNote {
  /** The instrument node the message is for. */
  nodeId: string;
  message: MidiMessage;
  time: number;
}

export interface RouterTarget {
  /** Track that receives live input, or null when none is armed. */
  armedNodeId: string | null;
  /** Ports to ignore, by id. */
  mutedPorts?: ReadonlySet<string>;
  /** Only accept this MIDI channel. Omit for all channels. */
  channelFilter?: number | null;
}

export type RouteSink = (note: RoutedNote) => void;

/**
 * Routes messages from every attached source to the armed instrument.
 *
 * Tracks which notes it has sent so it can release them: switching the armed
 * track, or disarming, while a key is down would otherwise leave that note
 * sounding forever on an instrument nothing is pointing at any more.
 */
export class MidiRouter {
  private sources = new Map<MidiInputSource, () => void>();
  private target: RouterTarget = { armedNodeId: null };
  private sounding = new Map<string, Set<number>>();

  constructor(private readonly sink: RouteSink) {}

  attach(source: MidiInputSource): void {
    if (this.sources.has(source)) return;
    this.sources.set(
      source,
      source.subscribe((event) => this.handle(event)),
    );
  }

  detach(source: MidiInputSource): void {
    this.sources.get(source)?.();
    this.sources.delete(source);
  }

  /**
   * Points live input at a different instrument.
   *
   * Everything currently sounding is released first, on the instrument that was
   * playing it. Sending the note-offs to the *new* target instead would silence
   * a note that instrument never played and leave the old one ringing.
   */
  setTarget(target: RouterTarget): void {
    if (target.armedNodeId !== this.target.armedNodeId) this.releaseAll();
    this.target = target;
  }

  /** Releases every note this router has started. */
  releaseAll(time = 0): void {
    for (const [nodeId, notes] of this.sounding) {
      for (const note of notes) {
        this.sink({
          nodeId,
          message: { type: "note_off", channel: 0, note, velocity: 0 },
          time,
        });
      }
    }
    this.sounding.clear();
  }

  private handle(event: TimedMessage): void {
    if (this.target.mutedPorts?.has(event.portId)) return;

    const message = event.message;
    const nodeId = this.target.armedNodeId;
    if (!nodeId) return;

    if ("channel" in message) {
      const filter = this.target.channelFilter;
      if (
        filter !== null &&
        filter !== undefined &&
        message.channel !== filter
      ) {
        return;
      }
    }

    // A panic message clears this router's own bookkeeping too, or it would go
    // on believing notes are sounding that the instrument has already dropped.
    if (
      message.type === "control_change" &&
      (message.controller === CC_ALL_NOTES_OFF ||
        message.controller === CC_ALL_SOUND_OFF)
    ) {
      this.releaseAll(event.time);
      this.sink({ nodeId, message, time: event.time });
      return;
    }

    if (message.type === "note_on") {
      let notes = this.sounding.get(nodeId);
      if (!notes) {
        notes = new Set();
        this.sounding.set(nodeId, notes);
      }
      notes.add(message.note);
    } else if (message.type === "note_off") {
      this.sounding.get(nodeId)?.delete(message.note);
    }

    this.sink({ nodeId, message, time: event.time });
  }

  /** Notes this router believes are sounding, for tests and diagnostics. */
  soundingNotes(nodeId: string): number[] {
    return [...(this.sounding.get(nodeId) ?? [])].sort((a, b) => a - b);
  }
}
