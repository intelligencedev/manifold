import type { StudioClip, StudioProject } from "@/types/studio";

/**
 * A note flattened onto the song's timeline.
 *
 * Clip-relative ticks are resolved to absolute ones here, once, rather than on
 * every block: the sequencer runs 375 times a second and should be doing lookups,
 * not arithmetic over the whole arrangement.
 */
export interface ScheduledNote {
  /** Absolute position on the timeline. */
  startTick: number;
  endTick: number;
  pitch: number;
  velocity: number;
  channel: number;
  /** The node the note is delivered to — the track's instrument. */
  targetNodeId: string;
  /** Kept so a muted or deleted clip's notes can be identified. */
  clipId: string;
}

/** Everything the sequencer needs, precomputed. */
export interface Playlist {
  /** Sorted by startTick; ties keep document order for determinism. */
  notes: ScheduledNote[];
  /** Last tick at which anything sounds, for bounding an offline render. */
  endTick: number;
}

/**
 * Flattens a document's MIDI clips into scheduled notes.
 *
 * Three things happen here that are easy to get wrong later:
 *
 *   - A clip's notes are offset by its start and trimmed to its length, so a
 *     note extending past the clip edge is cut rather than sounding on past it.
 *   - `offset_tick` skips into the clip's content, which is what trimming a
 *     clip from the left means.
 *   - Loops repeat the content within the clip's length, so a two-bar phrase in
 *     an eight-bar clip sounds four times rather than once.
 *
 * Muted clips and muted tracks are dropped rather than scheduled and silenced
 * downstream, because a muted track should cost nothing.
 */
export function compilePlaylist(doc: StudioProject): Playlist {
  const notes: ScheduledNote[] = [];
  let endTick = 0;

  // Notes are delivered to the track's *input* node where there is one, and to
  // the instrument directly where there is not.
  //
  // The input node is the point a MIDI effect can be inserted at: sending notes
  // straight to the instrument would mean a transposer on the track had nothing
  // to transpose. Falling back keeps a track that was built before the spine
  // existed — or by hand, or by an agent — playing rather than silent.
  const targetByTrack = new Map<string, string>();
  const nodeIds = new Set((doc.graph?.nodes ?? []).map((node) => node.id));
  for (const track of doc.tracks ?? []) {
    const input = track.nodes?.input;
    const instrument = track.nodes?.instrument;
    const target = input && nodeIds.has(input) ? input : instrument;
    if (target) targetByTrack.set(track.id, target);
  }
  const instrumentByTrack = targetByTrack;

  for (const clip of doc.arrangement?.clips ?? []) {
    if (clip.kind !== "midi" || clip.muted || !clip.midi) continue;

    const target = instrumentByTrack.get(clip.track_id);
    // A clip on a track with no instrument has nowhere to sound. Dropping it
    // silently is correct: the arrangement still shows it, and adding an
    // instrument makes it play without touching the clip.
    if (!target) continue;

    for (const repeat of repeatsOf(clip)) {
      for (const note of clip.midi.notes ?? []) {
        // Position within the clip's content, after the left trim.
        const local = note.tick - (clip.offset_tick ?? 0);
        if (local < 0) continue;

        const start = clip.start_tick + repeat + local;
        // A repeat starting past the clip's end contributes nothing.
        if (start >= clip.start_tick + clip.length_tick) continue;

        const rawEnd = start + note.length_tick;
        const clipEnd = clip.start_tick + clip.length_tick;
        const end = Math.min(rawEnd, clipEnd);
        if (end <= start) continue;

        notes.push({
          startTick: start,
          endTick: end,
          pitch: note.pitch,
          velocity: note.velocity,
          channel: note.channel ?? 0,
          targetNodeId: target,
          clipId: clip.id,
        });
        if (end > endTick) endTick = end;
      }
    }
  }

  // Sorted by start, with ties broken by pitch then by insertion order. Two
  // notes on the same tick must always be delivered in the same order, because
  // a voice allocator stealing under pressure produces a different result
  // otherwise — and goldens would not reproduce.
  notes.sort((a, b) => a.startTick - b.startTick || a.pitch - b.pitch);

  return { notes, endTick };
}

/** Tick offsets at which a clip's content restarts. */
function repeatsOf(clip: StudioClip): number[] {
  const loop = clip.loop;
  if (!loop?.enabled || loop.length_tick <= 0) return [0];

  const offsets: number[] = [];
  // Bounded: a loop length of one tick in a long clip would otherwise produce
  // millions of repeats and hang the compile.
  const maxRepeats = 4096;
  for (
    let offset = 0;
    offset < clip.length_tick && offsets.length < maxRepeats;
    offset += loop.length_tick
  ) {
    offsets.push(offset);
  }
  return offsets;
}

/**
 * The notes overlapping a tick range.
 *
 * Linear for now. The sequencer calls this per block, so it becomes a binary
 * search over the sorted array once arrangements are large enough to notice —
 * deliberately left simple until there is something to measure.
 */
export function notesInRange(
  playlist: Playlist,
  startTick: number,
  endTick: number,
): { starting: ScheduledNote[]; ending: ScheduledNote[] } {
  const starting: ScheduledNote[] = [];
  const ending: ScheduledNote[] = [];

  for (const note of playlist.notes) {
    if (note.startTick >= startTick && note.startTick < endTick) {
      starting.push(note);
    }
    if (note.endTick >= startTick && note.endTick < endTick) {
      ending.push(note);
    }
  }
  return { starting, ending };
}
