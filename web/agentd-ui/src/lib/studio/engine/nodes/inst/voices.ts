/**
 * Deciding which voice plays a note.
 *
 * Separate from the voices themselves, and pure, because voice stealing is the
 * one part of a synthesiser whose behaviour is *policy* rather than DSP — and
 * because it is where determinism is easiest to lose. A steal that depended on
 * iteration order, on a timestamp, or on which voice happened to be quietest by
 * a float comparison would make the same document render differently twice, and
 * every golden here would be a coin toss.
 *
 * So the order is total and explicit: free voices first, then released ones,
 * then the oldest still held — and ties broken by voice index, which never
 * changes.
 */

export type VoiceState = "free" | "held" | "released";

export interface VoiceSlot {
  /** Index in the pool. The tiebreak that makes stealing deterministic. */
  index: number;
  state: VoiceState;
  note: number;
  /**
   * When the note started, counted in notes rather than samples.
   *
   * A monotonic counter rather than the sample clock, so "oldest" means the
   * same thing regardless of block size and cannot tie: two notes in the same
   * block have different ages, where a sample-clock age would make them equal
   * and hand the decision back to iteration order.
   */
  age: number;
}

export function emptyPool(size: number): VoiceSlot[] {
  return Array.from({ length: size }, (_, index) => ({
    index,
    state: "free" as VoiceState,
    note: -1,
    age: 0,
  }));
}

/**
 * The voice a new note should use.
 *
 * Retriggering the same note reuses its voice. Two voices on one pitch beat
 * against each other and drift out of phase, which sounds like a broken
 * instrument rather than a thicker one — and on a sustained pad, a repeated
 * note would eat the whole pool.
 */
export function allocate(pool: readonly VoiceSlot[], note: number): VoiceSlot {
  const sameNote = pool.find(
    (slot) => slot.state !== "free" && slot.note === note,
  );
  if (sameNote) return sameNote;

  const free = pool.find((slot) => slot.state === "free");
  if (free) return free;

  // Released voices are still audible — they are in their release tail — but
  // they are on their way out, so taking one is far less noticeable than
  // cutting a key the player is still holding.
  const released = oldestOf(pool, "released");
  if (released) return released;

  return oldestOf(pool, "held") ?? pool[0];
}

function oldestOf(
  pool: readonly VoiceSlot[],
  state: VoiceState,
): VoiceSlot | null {
  let best: VoiceSlot | null = null;
  for (const slot of pool) {
    if (slot.state !== state) continue;
    // Strictly older, so an equal age keeps the earlier index — the tiebreak
    // that stops this depending on iteration order.
    if (!best || slot.age < best.age) best = slot;
  }
  return best;
}

/** Voices holding a given note, for note-off and for sustain release. */
export function findHeld(
  pool: readonly VoiceSlot[],
  note: number,
): VoiceSlot[] {
  return pool.filter((slot) => slot.state === "held" && slot.note === note);
}
