<template>
  <section
    class="flex h-full min-h-0 flex-col bg-surface"
    aria-labelledby="tracks-heading"
  >
    <header
      class="flex items-center justify-between gap-2 border-b border-border px-3 py-2"
    >
      <div>
        <h2 id="tracks-heading" class="text-sm font-semibold text-foreground">
          Tracks
        </h2>
        <p class="text-[11px] text-subtle-foreground">
          {{ tracks.length }} {{ tracks.length === 1 ? "track" : "tracks" }}
        </p>
      </div>
      <AppButton
        size="xs"
        variant="accent"
        :disabled="!doc"
        @click="addPolysynthTrack"
      >
        Add polysynth
      </AppButton>
    </header>

    <p v-if="!doc" class="p-3 text-xs text-subtle-foreground">
      Open a song to view its tracks.
    </p>
    <p
      v-else-if="tracks.length === 0"
      class="p-3 text-xs text-subtle-foreground"
    >
      No tracks yet. Add a polysynth to create a playable instrument track.
    </p>

    <ul v-else class="min-h-0 overflow-y-auto p-1" aria-label="Project tracks">
      <li v-for="track in tracks" :key="track.id">
        <div
          class="group flex items-center gap-1 rounded-2 border px-2 py-2 transition-colors"
          :class="
            track.id === selectedTrackId
              ? 'border-accent/50 bg-accent/10'
              : 'border-transparent hover:bg-surface-muted'
          "
        >
          <button
            type="button"
            class="min-w-0 flex-1 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
            :aria-current="track.id === selectedTrackId ? 'true' : undefined"
            @click="selectTrack(track.id)"
          >
            <span class="flex items-center gap-2">
              <span
                class="h-2.5 w-2.5 shrink-0 rounded-full bg-accent"
                :style="
                  track.color ? { backgroundColor: track.color } : undefined
                "
                aria-hidden="true"
              />
              <span class="truncate text-sm font-medium text-foreground">{{
                track.name
              }}</span>
            </span>
            <span
              class="mt-0.5 block font-mono text-[10px] uppercase tracking-wide text-faint-foreground"
            >
              {{ track.kind }}
            </span>
          </button>

          <div class="flex shrink-0 items-center gap-1" @click.stop>
            <button
              type="button"
              class="rounded px-1.5 py-1 font-mono text-[11px] focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
              :class="
                isMuted(track)
                  ? 'bg-danger/15 text-danger'
                  : 'text-subtle-foreground hover:bg-surface-muted hover:text-foreground'
              "
              :aria-label="`${isMuted(track) ? 'Unmute' : 'Mute'} ${track.name}`"
              :aria-pressed="isMuted(track)"
              @click="muteTrack(track)"
            >
              M
            </button>
            <button
              type="button"
              class="rounded px-1.5 py-1 font-mono text-[11px] focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring"
              :class="
                track.solo
                  ? 'bg-warning/15 text-warning'
                  : 'text-subtle-foreground hover:bg-surface-muted hover:text-foreground'
              "
              :aria-label="`${track.solo ? 'Disable solo for' : 'Solo'} ${track.name}`"
              :aria-pressed="track.solo || undefined"
              @click="toggleSolo(track)"
            >
              S
            </button>
          </div>
        </div>
      </li>
    </ul>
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
import { computed, ref } from "vue";

import AppButton from "@/components/ui/AppButton.vue";
import type { StudioGraphView } from "@/stores/studio/studioGraphView";
import type { StudioProject, StudioTrack } from "@/types/studio";

const props = withDefaults(
  defineProps<{
    /** Canonical document supplied by the Studio store; never copied locally. */
    doc: StudioProject | null;
    /** Existing graph view supplies the canonical track operations. */
    view: StudioGraphView;
    selectedTrackId?: string | null;
  }>(),
  { selectedTrackId: null },
);

const emit = defineEmits<{
  (event: "select-track", trackId: string): void;
}>();

const error = ref("");
const tracks = computed(() => props.doc?.tracks ?? []);

function run(label: string, action: () => void): boolean {
  try {
    action();
    error.value = "";
    return true;
  } catch (cause) {
    error.value = `Could not ${label.toLowerCase()}: ${cause instanceof Error ? cause.message : String(cause)}`;
    return false;
  }
}

function selectTrack(trackId: string): void {
  const track = tracks.value.find((entry) => entry.id === trackId);
  if (!track) return;
  run("select track", () => {
    emit("select-track", trackId);
    // A selected track should immediately make its useful graph node inspectable.
    props.view.reveal({ nodeId: track.nodes.instrument ?? track.nodes.input });
  });
}

function isMuted(track: StudioTrack): boolean {
  const channel = props.doc?.graph.nodes.find(
    (node) => node.id === track.nodes.channel,
  );
  return Number(channel?.params?.mute ?? 0) > 0;
}

function muteTrack(track: StudioTrack): void {
  run(isMuted(track) ? "unmute track" : "mute track", () => {
    props.view.muteTrack(track.id, !isMuted(track));
  });
}

function toggleSolo(track: StudioTrack): void {
  run(track.solo ? "disable solo" : "solo track", () => {
    props.view.updateTrack(track.id, { solo: !track.solo });
  });
}

function addPolysynthTrack(): void {
  run("add polysynth track", () => {
    const number =
      tracks.value.filter((track) => track.kind === "instrument").length + 1;
    const trackId = props.view.addTrack({
      name: `Polysynth ${number}`,
      instrument: "inst.polysynth",
    });
    if (trackId) emit("select-track", trackId);
  });
}
</script>
