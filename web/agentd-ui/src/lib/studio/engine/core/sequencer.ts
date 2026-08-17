import type { EventQueue } from "./events";
import { notesInRange, type Playlist, type ScheduledNote } from "./playlist";
import type { Transport, TransportSegment } from "./transport";

/**
 * Turns timeline positions into scheduled note events.
 *
 * The sequencer is the only thing that knows a block may cover several stretches
 * of timeline. Nodes see events with sample offsets and never learn that a loop
 * wrapped underneath them.
 */
export class Sequencer {
  private playlist: Playlist = { notes: [], endTick: 0 };

  /**
   * Notes currently sounding, so they can be stopped when playback stops, the
   * playhead moves, or a loop wraps.
   *
   * Without this, looping a region whose last note extends past the loop end
   * leaves that note on forever — the classic stuck note, and the reason a DAW
   * has a panic button.
   */
  private readonly sounding = new Map<string, ScheduledNote>();

  setPlaylist(playlist: Playlist): void {
    this.playlist = playlist;
  }

  /**
   * Emits the events for one block into per-node queues.
   *
   * `queueFor` is the engine's accessor, so this writes directly into the
   * queues the nodes will read.
   */
  render(
    transport: Transport,
    segments: TransportSegment[],
    queueFor: (nodeId: string) => EventQueue,
  ): void {
    for (const segment of segments) {
      // A wrap means the playhead jumped. Anything still sounding was started
      // before the jump and would otherwise hang.
      if (segment.wrapped) {
        this.allNotesOff(queueFor, segment.frameOffset);
      }

      if (segment.endTick <= segment.startTick) continue;

      const { starting, ending } = notesInRange(
        this.playlist,
        segment.startTick,
        segment.endTick,
      );

      // Emit in timeline order rather than all ends then all starts.
      //
      // A note that both starts and ends inside one block needs both events,
      // and processing ends first would skip its note-off because it was not
      // yet sounding. Ties put note-off before note-on so retriggering a pitch
      // stops the old voice before starting the new one, instead of leaving the
      // allocator holding two voices for one key.
      const pending: { tick: number; off: boolean; note: ScheduledNote }[] = [];
      for (const note of ending) {
        pending.push({ tick: note.endTick, off: true, note });
      }
      for (const note of starting) {
        pending.push({ tick: note.startTick, off: false, note });
      }
      pending.sort((a, b) => a.tick - b.tick || Number(b.off) - Number(a.off));

      for (const event of pending) {
        const key = voiceKey(event.note);
        const frame = transport.frameForTick(segment, event.tick);

        if (event.off) {
          // Only stop what is actually sounding: a stray note-off would
          // release a voice a live player is holding on the same pitch.
          if (!this.sounding.has(key)) continue;
          this.sounding.delete(key);
          queueFor(event.note.targetNodeId).pushMidi({
            frame,
            kind: "note_off",
            channel: event.note.channel,
            a: event.note.pitch,
            b: 0,
          });
          continue;
        }

        this.sounding.set(key, event.note);
        queueFor(event.note.targetNodeId).pushMidi({
          frame,
          kind: "note_on",
          channel: event.note.channel,
          a: event.note.pitch,
          b: event.note.velocity,
        });
      }
    }
  }

  /**
   * Stops everything sounding.
   *
   * Called on a loop wrap, a seek and a stop. Individual note-offs rather than
   * a single all-notes-off message, because a note-off carries the pitch and
   * lets an instrument release exactly the voices it started — an
   * all-notes-off would also silence voices a live player is holding.
   */
  allNotesOff(queueFor: (nodeId: string) => EventQueue, frame = 0): void {
    for (const note of this.sounding.values()) {
      queueFor(note.targetNodeId).pushMidi({
        frame,
        kind: "note_off",
        channel: note.channel,
        a: note.pitch,
        b: 0,
      });
    }
    this.sounding.clear();
  }

  /** Notes currently sounding, for tests and diagnostics. */
  soundingCount(): number {
    return this.sounding.size;
  }
}

/**
 * Identifies a voice.
 *
 * Keyed by target, channel and pitch rather than by note id: two clips playing
 * the same pitch on the same instrument collide on one voice, which is what
 * actually happens in a synth, and tracking them separately would leave one
 * note-off unmatched.
 */
function voiceKey(note: ScheduledNote): string {
  return `${note.targetNodeId}:${note.channel}:${note.pitch}`;
}
