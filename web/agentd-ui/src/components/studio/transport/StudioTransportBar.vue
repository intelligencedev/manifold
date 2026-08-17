<template>
  <div
    class="flex shrink-0 items-center gap-4 border-b border-border bg-surface-muted px-3 py-2"
    role="toolbar"
    aria-label="Transport"
  >
    <div class="flex items-center gap-1">
      <MIconButton
        :aria-label="playing ? 'Stop' : 'Play'"
        :aria-pressed="playing"
        @click="togglePlay"
      >
        <span aria-hidden="true" class="font-mono text-xs">{{
          playing ? "■" : "▶"
        }}</span>
      </MIconButton>
      <MIconButton aria-label="Return to start" @click="returnToStart">
        <span aria-hidden="true" class="font-mono text-xs">⏮</span>
      </MIconButton>
      <MIconButton
        aria-label="Toggle metronome"
        :aria-pressed="metronome"
        @click="metronome = !metronome"
      >
        <span
          aria-hidden="true"
          class="font-mono text-xs"
          :class="metronome ? 'text-live' : ''"
          >◆</span
        >
      </MIconButton>
    </div>

    <!-- Position. Musicians read bar.beat.tick; seconds is for reference and
         for lining up against imported audio. Both are mono + tabular so the
         layout does not shift as the playhead moves. -->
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
        <span>Meter</span>
        <input
          v-model.number="numerator"
          type="number"
          min="1"
          max="32"
          class="data tnum w-10 rounded-2 border border-input bg-surface px-1.5 py-0.5 text-right font-mono text-xs text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
          aria-label="Time signature numerator"
        />
        <span aria-hidden="true" class="text-muted-foreground">/</span>
        <select
          v-model.number="denominator"
          class="data rounded-2 border border-input bg-surface px-1 py-0.5 font-mono text-xs text-foreground focus:outline-none focus:ring-2 focus:ring-ring"
          aria-label="Time signature denominator"
        >
          <option v-for="d in [2, 4, 8, 16]" :key="d" :value="d">
            {{ d }}
          </option>
        </select>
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
        <span class="data tnum text-[10px] text-faint-foreground"
          >{{ gridTickCount }}t</span
        >
      </label>
    </div>

    <div class="ml-auto flex items-center gap-2">
      <MStatus :state="engineState" :label="engineLabel" />
    </div>
  </div>
</template>

<script setup lang="ts">
// The transport is the first surface driven by the real time model rather than
// by placeholder numbers: the position readout runs through TempoMap and
// MeterMap, so a tempo or meter change here exercises the same math the engine
// will schedule against in Phase 2. Playback is a simulated clock until the
// audio engine exists; the readout is already correct.
import { computed, onBeforeUnmount, ref, watch } from "vue";

import MIconButton from "@/components/ui/MIconButton.vue";
import MStatus from "@/components/ui/MStatus.vue";
import {
  formatPosition,
  gridTicks,
  MeterMap,
  TempoMap,
} from "@/lib/studio/time";

const bpm = ref(120);
const numerator = ref(4);
const denominator = ref(4);
const playing = ref(false);
const metronome = ref(false);
const tick = ref(0);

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

// A tempo of 0 or a negative meter would come from a half-typed number input,
// so clamp before handing values to the maps rather than letting the readout
// show NaN mid-keystroke.
const tempoMap = computed(
  () =>
    new TempoMap([
      { tick: 0, bpm: Math.max(1, bpm.value || 120), curve: "step" },
    ]),
);
const meterMap = computed(
  () =>
    new MeterMap([
      {
        bar: 1,
        numerator: Math.max(1, numerator.value || 4),
        denominator: denominator.value || 4,
      },
    ]),
);

const positionLabel = computed(() =>
  formatPosition(meterMap.value.positionAt(Math.round(tick.value))),
);
const secondsLabel = computed(() => {
  const seconds = tempoMap.value.secondsAt(Math.round(tick.value));
  const minutes = Math.floor(seconds / 60);
  const rest = seconds - minutes * 60;
  return `${minutes}:${rest.toFixed(3).padStart(6, "0")}`;
});

const engineState = computed(() => (playing.value ? "run" : "idle"));
const engineLabel = computed(() =>
  playing.value ? "TRANSPORT" : "ENGINE PHASE 2",
);

// Simulated clock. requestAnimationFrame rather than setInterval so the readout
// stays in step with the compositor and pauses when the window is hidden.
let frame = 0;
let lastTimestamp = 0;

function step(timestamp: number) {
  if (lastTimestamp !== 0) {
    const elapsed = (timestamp - lastTimestamp) / 1000;
    tick.value += elapsed * (Math.max(1, bpm.value || 120) / 60) * 960;
  }
  lastTimestamp = timestamp;
  frame = requestAnimationFrame(step);
}

watch(playing, (isPlaying) => {
  cancelAnimationFrame(frame);
  lastTimestamp = 0;
  if (isPlaying) frame = requestAnimationFrame(step);
});

onBeforeUnmount(() => cancelAnimationFrame(frame));

function togglePlay() {
  playing.value = !playing.value;
}

function returnToStart() {
  tick.value = 0;
  lastTimestamp = 0;
}
</script>
