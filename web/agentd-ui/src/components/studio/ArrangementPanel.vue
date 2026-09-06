<template>
  <section
    class="flex h-full min-h-0 flex-col bg-surface"
    aria-labelledby="arrangement-heading"
  >
    <header
      class="flex flex-wrap items-center justify-between gap-3 border-b border-border px-3 py-2"
    >
      <div>
        <h2
          id="arrangement-heading"
          class="text-sm font-semibold text-foreground"
        >
          Arrange
        </h2>
        <p class="text-[11px] text-subtle-foreground">Clips and MIDI notes</p>
      </div>
      <div class="flex items-center gap-2">
        <label class="sr-only" for="midi-clip-track">Instrument track</label>
        <select
          id="midi-clip-track"
          v-model="selectedTrackId"
          class="max-w-40 rounded-[var(--r-control)] border border-border bg-input px-2 py-1 text-xs text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
          :disabled="instrumentTracks.length === 0"
        >
          <option
            v-for="track in instrumentTracks"
            :key="track.id"
            :value="track.id"
          >
            {{ track.name }}
          </option>
        </select>
        <AppButton
          size="xs"
          variant="accent"
          :disabled="!selectedTrackId"
          @click="addMidiClip"
        >
          Add MIDI clip
        </AppButton>
        <span
          class="font-mono text-[10px] uppercase tracking-wide text-faint-foreground"
        >
          {{ clipCount }} clips
        </span>
      </div>
    </header>

    <p v-if="!doc" class="p-3 text-xs text-subtle-foreground">
      Open a song to view its arrangement.
    </p>
    <p
      v-else-if="instrumentTracks.length === 0 && clipCount === 0"
      class="p-3 text-xs text-subtle-foreground"
    >
      Add an instrument track before creating a MIDI clip.
    </p>
    <p v-else-if="clipCount === 0" class="p-3 text-xs text-subtle-foreground">
      No clips in this arrangement. Add a MIDI clip to start composing.
    </p>

    <div v-else class="min-h-0 flex-1 overflow-auto">
      <div class="min-w-[760px]">
        <div
          class="grid grid-cols-[10rem_1fr] border-b border-border bg-surface-muted text-[10px] font-medium uppercase tracking-wide text-faint-foreground"
        >
          <div class="px-3 py-1.5">Track</div>
          <div class="flex justify-between px-2 py-1.5">
            <span>0</span><span>{{ timelineEnd }} ticks</span>
          </div>
        </div>
        <div
          v-for="track in doc.tracks"
          :key="track.id"
          class="grid grid-cols-[10rem_1fr] border-b border-border/70 last:border-b-0"
        >
          <div
            class="truncate border-r border-border px-3 py-2 text-xs font-medium text-foreground"
          >
            {{ track.name }}
          </div>
          <div
            class="relative h-10 overflow-hidden bg-[linear-gradient(90deg,rgb(var(--color-border)_/_0.35)_1px,transparent_1px)] bg-[length:60px_100%]"
          >
            <button
              v-for="clip in clipsForTrack(track.id)"
              :key="clip.id"
              type="button"
              class="absolute top-1 h-8 min-w-4 truncate rounded border px-2 text-left text-[11px] font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
              :class="
                clip.id === selectedClipId
                  ? 'border-accent bg-accent/20'
                  : 'border-border bg-surface-muted hover:bg-input'
              "
              :style="clipStyle(clip.start_tick, clip.length_tick)"
              :aria-pressed="clip.id === selectedClipId"
              :title="`${clip.name || clip.kind} — start ${clip.start_tick}, length ${clip.length_tick}`"
              @click="selectClip(clip.id)"
            >
              {{ clip.name || clip.kind }}
            </button>
          </div>
        </div>
      </div>

      <div v-if="selectedClip" class="border-t border-border p-3">
        <div class="flex flex-wrap items-baseline justify-between gap-2">
          <h3 class="text-sm font-semibold text-foreground">
            {{ selectedClip.name || selectedClip.kind }} clip
          </h3>
          <span class="font-mono text-[10px] text-faint-foreground">{{
            selectedClip.id
          }}</span>
        </div>

        <div class="mt-2 grid gap-2 sm:grid-cols-2">
          <label class="text-xs text-subtle-foreground"
            >Start tick
            <input
              :value="selectedClip.start_tick"
              inputmode="numeric"
              type="number"
              min="0"
              step="1"
              class="mt-1 w-full rounded-[var(--r-control)] border border-border bg-input px-2 py-1 text-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
              @change="updateClipStart"
            />
          </label>
          <label class="text-xs text-subtle-foreground"
            >Length ticks
            <input
              :value="selectedClip.length_tick"
              inputmode="numeric"
              type="number"
              min="1"
              step="1"
              class="mt-1 w-full rounded-[var(--r-control)] border border-border bg-input px-2 py-1 text-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
              @change="updateClipLength"
            />
          </label>
        </div>

        <div v-if="selectedClip.kind === 'midi'" class="mt-4">
          <div class="mb-2 flex items-baseline justify-between gap-2">
            <h4
              class="text-xs font-semibold uppercase tracking-wide text-subtle-foreground"
            >
              MIDI notes
            </h4>
            <div class="flex items-center gap-2">
              <span class="font-mono text-[10px] text-faint-foreground"
                >{{ midiNotes.length }} notes</span
              >
              <AppButton size="xs" variant="neutral" @click="addNote"
                >Add note</AppButton
              >
            </div>
          </div>
          <div class="overflow-x-auto rounded-2 border border-border">
            <table class="w-full min-w-[560px] text-left text-xs">
              <thead
                class="bg-surface-muted text-[10px] uppercase tracking-wide text-faint-foreground"
              >
                <tr>
                  <th class="px-2 py-1.5">Pitch</th>
                  <th class="px-2 py-1.5">Time</th>
                  <th class="px-2 py-1.5">Duration</th>
                  <th class="px-2 py-1.5">Velocity</th>
                  <th class="w-px px-2 py-1.5">
                    <span class="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="note in midiNotes"
                  :key="note.id"
                  class="border-t border-border"
                >
                  <td class="px-2 py-1">
                    <input
                      :aria-label="`Pitch for note ${note.id}`"
                      :value="note.pitch"
                      type="number"
                      min="0"
                      max="127"
                      step="1"
                      class="w-16 rounded border border-border bg-input px-1 py-0.5 text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      @change="updateNote(note.id, 'pitch', $event)"
                    />
                  </td>
                  <td class="px-2 py-1">
                    <input
                      :aria-label="`Time for note ${note.id}`"
                      :value="note.tick"
                      type="number"
                      min="0"
                      step="1"
                      class="w-20 rounded border border-border bg-input px-1 py-0.5 text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      @change="updateNote(note.id, 'tick', $event)"
                    />
                  </td>
                  <td class="px-2 py-1">
                    <input
                      :aria-label="`Duration for note ${note.id}`"
                      :value="note.length_tick"
                      type="number"
                      min="1"
                      step="1"
                      class="w-20 rounded border border-border bg-input px-1 py-0.5 text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      @change="updateNote(note.id, 'length_tick', $event)"
                    />
                  </td>
                  <td class="px-2 py-1">
                    <input
                      :aria-label="`Velocity for note ${note.id}`"
                      :value="note.velocity"
                      type="number"
                      min="1"
                      max="127"
                      step="1"
                      class="w-20 rounded border border-border bg-input px-1 py-0.5 text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      @change="updateNote(note.id, 'velocity', $event)"
                    />
                  </td>
                  <td class="px-2 py-1">
                    <AppButton
                      size="xs"
                      variant="ghost"
                      :aria-label="`Delete note ${note.id}`"
                      @click="deleteNote(note.id)"
                      >Delete</AppButton
                    >
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </div>
    <p
      v-if="error"
      role="alert"
      class="border-t border-danger/50 bg-danger/10 px-3 py-2 text-xs text-danger"
    >
      {{ error }}
    </p>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";

import AppButton from "@/components/ui/AppButton.vue";
import {
  CLIP_ADD,
  CLIP_MOVE,
  CLIP_UPDATE,
  NOTES_ADD,
  NOTES_REMOVE,
  NOTES_UPDATE,
  newOp,
  type NoteChange,
  type Op,
} from "@/lib/studio/model";
import type { StudioProject } from "@/types/studio";
import { createId } from "@/utils/uuid";

const props = defineProps<{
  /** Canonical document from the Studio store; this panel keeps no editable copy. */
  doc: StudioProject | null;
  /** The store's operation path, preserving validation, history and sync. */
  edit: (ops: Op[], meta: { label: string; coalesceKey?: string }) => void;
}>();

const selectedClipId = ref<string | null>(null);
const selectedTrackId = ref<string | null>(null);
const error = ref("");
const clips = computed(() => props.doc?.arrangement.clips ?? []);
const clipCount = computed(() => clips.value.length);
const instrumentTracks = computed(
  () => props.doc?.tracks.filter((track) => track.kind === "instrument") ?? [],
);
const timelineEnd = computed(() =>
  Math.max(
    960,
    ...clips.value.map((clip) => clip.start_tick + clip.length_tick),
  ),
);
const selectedClip = computed(
  () => clips.value.find((clip) => clip.id === selectedClipId.value) ?? null,
);
const midiNotes = computed(() =>
  [...(selectedClip.value?.midi?.notes ?? [])].sort(
    (a, b) => a.tick - b.tick || a.pitch - b.pitch || a.id.localeCompare(b.id),
  ),
);

watch(
  instrumentTracks,
  (tracks) => {
    if (!tracks.some((track) => track.id === selectedTrackId.value))
      selectedTrackId.value = tracks[0]?.id ?? null;
  },
  { immediate: true },
);

watch(clips, (next) => {
  if (
    selectedClipId.value &&
    !next.some((clip) => clip.id === selectedClipId.value)
  )
    selectedClipId.value = null;
});

function clipsForTrack(trackId: string) {
  return clips.value.filter((clip) => clip.track_id === trackId);
}

function clipStyle(start: number, length: number): Record<string, string> {
  return {
    left: `${(start / timelineEnd.value) * 100}%`,
    width: `${Math.max((length / timelineEnd.value) * 100, 2)}%`,
  };
}

function selectClip(id: string): void {
  selectedClipId.value = id;
  error.value = "";
}

function applyEdit(
  ops: Op[],
  meta: { label: string; coalesceKey?: string },
): boolean {
  try {
    props.edit(ops, meta);
    error.value = "";
    return true;
  } catch (cause) {
    error.value = `Could not ${meta.label.toLowerCase()}: ${cause instanceof Error ? cause.message : String(cause)}`;
    return false;
  }
}

function readInteger(
  event: Event,
  label: string,
  min: number,
  max = Number.MAX_SAFE_INTEGER,
): number | null {
  const raw = (event.target as HTMLInputElement).value.trim();
  if (raw === "") {
    error.value = `${label} is required.`;
    return null;
  }
  const value = Number(raw);
  if (!Number.isInteger(value) || value < min || value > max) {
    error.value = `${label} must be a whole number from ${min}${max === Number.MAX_SAFE_INTEGER ? "" : ` to ${max}`}.`;
    return null;
  }
  error.value = "";
  return value;
}

function addMidiClip(): void {
  if (!selectedTrackId.value) return;
  const start_tick = Math.max(
    0,
    ...clipsForTrack(selectedTrackId.value).map(
      (clip) => clip.start_tick + clip.length_tick,
    ),
  );
  const clip = {
    id: createId(),
    track_id: selectedTrackId.value,
    kind: "midi" as const,
    name: "MIDI clip",
    start_tick,
    length_tick: 960,
    midi: { notes: [] },
  };
  if (applyEdit([newOp(CLIP_ADD, { clip })], { label: "Add MIDI clip" }))
    selectedClipId.value = clip.id;
}

function updateClipStart(event: Event): void {
  if (!selectedClip.value) return;
  const start_tick = readInteger(event, "Clip start", 0);
  if (start_tick === null || start_tick === selectedClip.value.start_tick)
    return;
  applyEdit([newOp(CLIP_MOVE, { id: selectedClip.value.id, start_tick })], {
    label: "Move clip",
  });
}

function updateClipLength(event: Event): void {
  if (!selectedClip.value) return;
  const length_tick = readInteger(event, "Clip length", 1);
  if (length_tick === null || length_tick === selectedClip.value.length_tick)
    return;
  applyEdit([newOp(CLIP_UPDATE, { id: selectedClip.value.id, length_tick })], {
    label: "Resize clip",
  });
}

function addNote(): void {
  if (!selectedClip.value?.midi) return;
  const tick = Math.max(
    0,
    ...selectedClip.value.midi.notes.map(
      (note) => note.tick + note.length_tick,
    ),
  );
  applyEdit(
    [
      // A new note beyond the old clip edge must be audible, not silently
      // trimmed away by the playlist compiler.
      ...(tick + 240 > selectedClip.value.length_tick
        ? [
            newOp(CLIP_UPDATE, {
              id: selectedClip.value.id,
              length_tick: tick + 240,
            }),
          ]
        : []),
      newOp(NOTES_ADD, {
        clip_id: selectedClip.value.id,
        notes: [
          { id: createId(), tick, length_tick: 240, pitch: 60, velocity: 96 },
        ],
      }),
    ],
    { label: "Add MIDI note" },
  );
}

function deleteNote(id: string): void {
  if (!selectedClip.value) return;
  applyEdit(
    [newOp(NOTES_REMOVE, { clip_id: selectedClip.value.id, ids: [id] })],
    {
      label: "Delete MIDI note",
    },
  );
}

function updateNote(
  id: string,
  field: keyof Pick<NoteChange, "pitch" | "tick" | "length_tick" | "velocity">,
  event: Event,
): void {
  if (!selectedClip.value) return;
  const bounds =
    field === "pitch"
      ? [0, 127]
      : field === "velocity"
        ? [1, 127]
        : field === "length_tick"
          ? [1, Number.MAX_SAFE_INTEGER]
          : [0, Number.MAX_SAFE_INTEGER];
  const value = readInteger(
    event,
    field === "tick"
      ? "Note time"
      : field === "length_tick"
        ? "Note duration"
        : `Note ${field}`,
    bounds[0],
    bounds[1],
  );
  if (value === null) return;
  const note = selectedClip.value.midi?.notes.find((entry) => entry.id === id);
  if (!note || note[field] === value) return;
  applyEdit(
    [
      newOp(NOTES_UPDATE, {
        clip_id: selectedClip.value.id,
        notes: [{ id, [field]: value }],
      }),
    ],
    {
      label: "Edit MIDI note",
      coalesceKey: `note-${selectedClip.value.id}-${id}-${field}`,
    },
  );
}
</script>
