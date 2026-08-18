<template>
  <div
    class="flex shrink-0 items-center gap-4 border-b border-border bg-surface-muted px-3 py-2"
    role="toolbar"
    aria-label="Transport"
  >
    <div class="flex items-center gap-1">
      <MIconButton
        :aria-label="studio.playing ? 'Stop' : 'Play'"
        :aria-pressed="studio.playing"
        @click="togglePlay"
      >
        <span aria-hidden="true" class="font-mono text-xs">{{
          studio.playing ? "■" : "▶"
        }}</span>
      </MIconButton>
      <MIconButton aria-label="Return to start" @click="returnToStart">
        <span aria-hidden="true" class="font-mono text-xs">⏮</span>
      </MIconButton>
      <MIconButton
        aria-label="Toggle loop"
        :aria-pressed="loopEnabled"
        @click="toggleLoop"
      >
        <span
          aria-hidden="true"
          class="font-mono text-xs"
          :class="loopEnabled ? 'text-live' : ''"
          >⟲</span
        >
      </MIconButton>
    </div>

    <!-- Musicians read bar.beat.tick; seconds is for lining up against
         imported audio. Both mono and tabular so the layout does not shift as
         the playhead moves. -->
    <div class="flex items-baseline gap-3">
      <span
        class="data tnum font-mono text-sm text-foreground"
        aria-label="Position in bars, beats and ticks"
        >{{ positionLabel }}</span
      >
      <span
        class="data tnum font-mono text-xs text-muted-foreground"
        aria-label="Position in seconds"
        >{{ secondsLabel }}</span
      >
    </div>

    <div class="flex items-center gap-3">
      <label class="flex items-center gap-1.5 text-xs text-muted-foreground">
        <span>Tempo</span>
        <input
          v-model.number="bpm"
          type="number"
          min="20"
          max="300"
          step="0.01"
          class="data tnum w-20 rounded-2 border border-input bg-surface px-1.5 py-0.5 text-right font-mono text-xs text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
          aria-label="Tempo in beats per minute"
        />
        <span class="unit">BPM</span>
      </label>

      <label class="flex items-center gap-1.5 text-xs text-muted-foreground">
        <span>Grid</span>
        <select
          v-model="gridKey"
          class="data rounded-2 border border-input bg-surface px-1 py-0.5 font-mono text-xs text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
          aria-label="Snap grid"
        >
          <option
            v-for="option in gridOptions"
            :key="option.key"
            :value="option.key"
          >
            {{ option.label }}
          </option>
        </select>
        <span
          data-testid="grid-ticks"
          class="data tnum text-[10px] text-faint-foreground"
          >{{ gridTickCount }}t</span
        >
      </label>
    </div>

    <!-- The master meter is the fastest confirmation that audio is flowing, and
         the first surface drawn through the renderer seam. -->
    <div class="h-5 w-32 overflow-hidden rounded-1 border border-border">
      <StudioMeterCanvas :peak="studio.masterPeak" :bar-phase="barPhase" />
    </div>

    <div class="ml-auto flex items-center gap-2">
      <!-- Rendering runs in a Worker, so the button stays live and cancels. -->
      <MIconButton
        :aria-label="studio.rendering ? 'Cancel render' : 'Render to WAV'"
        :title="
          studio.rendering
            ? `Rendering ${Math.round(studio.renderProgress * 100)}% — click to cancel`
            : 'Render to WAV'
        "
        @click="toggleRender"
      >
        <span aria-hidden="true" class="font-mono text-xs">{{
          studio.rendering ? "✕" : "⭳"
        }}</span>
      </MIconButton>
      <span
        v-if="studio.rendering"
        class="data tnum text-[10px] text-muted-foreground"
        role="status"
        :aria-label="`Render ${Math.round(studio.renderProgress * 100)} percent`"
        >{{ Math.round(studio.renderProgress * 100) }}%</span
      >
      <span
        v-if="studio.engineOverruns > 0"
        class="data tnum text-[10px] text-warning"
        :title="`${studio.engineOverruns} blocks missed their deadline`"
        >{{ studio.engineOverruns }} xrun</span
      >
      <span
        v-if="studio.engineRunning"
        class="data tnum text-[10px] text-faint-foreground"
        :title="'Fraction of the audio deadline used'"
        >{{ Math.round(studio.engineLoad * 100) }}%</span
      >
      <MStatus :state="engineState.state" :label="engineState.label" />
    </div>
  </div>
</template>

<script setup lang="ts">
// The transport drives real audio. Position comes from the worklet rather than
// a clock here: a main-thread clock drifts against the audio device, and the
// playhead would slide out of step with what is being heard.
import { computed, ref, watch } from "vue";

import StudioMeterCanvas from "@/components/studio/transport/StudioMeterCanvas.vue";
import MIconButton from "@/components/ui/MIconButton.vue";
import MStatus from "@/components/ui/MStatus.vue";
import {
  formatPosition,
  gridTicks,
  MeterMap,
  TempoMap,
} from "@/lib/studio/time";
import { useStudioStore } from "@/stores/studio/studioStore";

const studio = useStudioStore();

const bpm = ref(120);
const loopEnabled = ref(false);

const gridOptions = [
  { key: "1/4", division: 4, triplet: false, dotted: false, label: "1/4" },
  { key: "1/8", division: 8, triplet: false, dotted: false, label: "1/8" },
  { key: "1/8T", division: 8, triplet: true, dotted: false, label: "1/8T" },
  { key: "1/16", division: 16, triplet: false, dotted: false, label: "1/16" },
  { key: "1/16T", division: 16, triplet: true, dotted: false, label: "1/16T" },
] as const;
const gridKey = ref<(typeof gridOptions)[number]["key"]>("1/16");

const grid = computed(
  () => gridOptions.find((o) => o.key === gridKey.value) ?? gridOptions[3],
);
const gridTickCount = computed(() =>
  gridTicks(grid.value.division, grid.value.triplet, grid.value.dotted),
);

// Read from the document when one is open, so the readout matches the song
// rather than a local default.
watch(
  () => studio.doc?.tempo_map?.[0]?.bpm,
  (documentBpm) => {
    if (typeof documentBpm === "number" && documentBpm > 0)
      bpm.value = documentBpm;
  },
  { immediate: true },
);

// Clamped before reaching the maps: a half-typed number input yields an empty
// value, and the readout must stay a number rather than showing NaN.
const tempoMap = computed(
  () =>
    new TempoMap([
      { tick: 0, bpm: Math.max(1, bpm.value || 120), curve: "step" },
    ]),
);

const meterMap = computed(
  () => new MeterMap(studio.doc?.time_signatures ?? []),
);

const positionLabel = computed(() =>
  formatPosition(meterMap.value.positionAt(Math.round(studio.positionTick))),
);

const secondsLabel = computed(() => {
  const seconds = tempoMap.value.secondsAt(Math.round(studio.positionTick));
  const minutes = Math.floor(seconds / 60);
  const rest = seconds - minutes * 60;
  return `${minutes}:${rest.toFixed(3).padStart(6, "0")}`;
});

/**
 * Position within the current bar, 0..1, for the meter's playhead strip.
 *
 * Negative while stopped, which the layout reads as "draw nothing" — a
 * playhead frozen mid-bar looks like a stuck UI rather than a stopped one.
 */
const barPhase = computed(() => {
  if (!studio.playing) return -1;
  const tick = Math.round(studio.positionTick);
  const map = meterMap.value;
  const bar = map.positionAt(tick).bar;
  // Measured from the bar's own start and length rather than a fixed ticks-per-
  // bar, so the phase stays right across a time-signature change.
  const start = map.barStartTick(bar);
  const length = map.barStartTick(bar + 1) - start;
  if (!(length > 0)) return -1;
  return (tick - start) / length;
});

const engineState = computed(() => {
  switch (studio.engineStatus) {
    case "running":
      return studio.playing
        ? { state: "run" as const, label: "PLAYING" }
        : { state: "ok" as const, label: "READY" };
    case "starting":
      return { state: "run" as const, label: "STARTING" };
    case "error":
      return { state: "danger" as const, label: "AUDIO ERROR" };
    case "suspended":
      return { state: "warn" as const, label: "SUSPENDED" };
    default:
      // Browsers refuse to start audio without a gesture, so the honest state
      // is "click play", not "broken".
      return { state: "idle" as const, label: "CLICK PLAY" };
  }
});

async function togglePlay() {
  // The first click both unlocks the AudioContext and starts playback: a
  // separate "enable audio" step would be a hurdle with no purpose.
  if (!studio.engineRunning) await studio.startAudio();
  if (studio.playing) studio.pause();
  else studio.play();
}

function returnToStart() {
  studio.seek(0);
}

function toggleLoop() {
  loopEnabled.value = !loopEnabled.value;
}

/**
 * Renders the song to a WAV and hands it to the browser.
 *
 * The object URL is revoked on the next frame rather than immediately: the
 * click has to be dispatched before the blob is released, and revoking in the
 * same tick gives a download that silently produces nothing.
 */
async function toggleRender() {
  if (studio.rendering) {
    studio.cancelRender();
    return;
  }

  if (!(await studio.render())) return;
  const rendered = studio.renderResult;
  if (!rendered) return;

  const url = URL.createObjectURL(rendered.blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = rendered.name;
  link.click();
  requestAnimationFrame(() => URL.revokeObjectURL(url));
}

watch(bpm, (value) => {
  if (typeof value === "number" && value > 0) studio.setTempoBpm(value);
});
</script>
