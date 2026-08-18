<template>
  <div class="flex flex-col gap-0.5">
    <div class="flex items-baseline justify-between gap-2">
      <label
        :for="inputId"
        class="truncate text-[11px] text-muted-foreground"
        :title="row.spec.name"
        >{{ label }}</label
      >
      <span
        class="data tnum shrink-0 font-mono text-[10px]"
        :class="row.explicit ? 'text-foreground' : 'text-faint-foreground'"
        >{{ formatted }}</span
      >
    </div>

    <!-- A range input rather than a bespoke knob: it is draggable, focusable,
         arrow-key operable and announced by screen readers for free, and the
         fine-drag and reset gestures layer on top of it. -->
    <input
      :id="inputId"
      type="range"
      class="h-1.5 w-full cursor-pointer appearance-none rounded-full bg-surface accent-live"
      :value="position"
      min="0"
      max="1"
      step="0.0001"
      :aria-label="`${label}, ${formatted}`"
      :disabled="disabled"
      @input="onSlide"
      @dblclick="onReset"
      @keydown.shift="fine = true"
      @keyup="fine = false"
    />

    <!-- Modulation is shown where the parameter is, not in a separate list: a
         value that moves on its own with no visible cause is a bug report. -->
    <div
      v-for="edge in row.modulation"
      :key="edge.id"
      class="flex items-center gap-1.5"
    >
      <span class="shrink-0 truncate text-[10px] text-accent" :title="edge.id"
        >← {{ edge.from.node }}</span
      >
      <input
        type="range"
        class="h-1 min-w-0 flex-1 cursor-pointer appearance-none rounded-full bg-surface accent-accent"
        :value="edge.amount ?? 1"
        min="-1"
        max="1"
        step="0.01"
        :aria-label="`Modulation amount from ${edge.from.node}`"
        @input="
          emit(
            'amount',
            edge.id,
            Number(($event.target as HTMLInputElement).value),
          )
        "
      />
      <button
        type="button"
        class="shrink-0 font-mono text-[10px] text-faint-foreground hover:text-danger"
        :aria-label="`Remove modulation from ${edge.from.node}`"
        @click="emit('unmodulate', edge.id)"
      >
        ✕
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
// One parameter control. It reports the value it would like and never writes:
// the inspector owns the operation, so a drag reaches the document by the same
// path as every other edit.
import { computed, ref } from "vue";

import {
  denormalize,
  formatValue,
  normalize,
  type ParamRow,
} from "@/lib/studio/graph/inspector";

const props = defineProps<{ row: ParamRow; disabled?: boolean }>();
const emit = defineEmits<{
  change: [number];
  reset: [];
  /** Edge id and new depth. Negative inverts the modulator. */
  amount: [string, number];
  unmodulate: [string];
}>();

const fine = ref(false);
const inputId = computed(() => `param-${props.row.spec.name}`);

const label = computed(() => props.row.spec.name.replace(/_/g, " "));
const formatted = computed(() => formatValue(props.row.spec, props.row.value));
const position = computed(() => normalize(props.row.spec, props.row.value));

function onSlide(event: Event): void {
  const raw = Number((event.target as HTMLInputElement).value);
  if (!Number.isFinite(raw)) return;

  // Shift narrows the move around the current value rather than rescaling the
  // whole control, so a fine drag stays where the user already was.
  const next = fine.value
    ? denormalize(
        props.row.spec,
        normalize(props.row.spec, props.row.value) +
          (raw - normalize(props.row.spec, props.row.value)) * 0.05,
      )
    : denormalize(props.row.spec, raw);

  emit("change", next);
}

function onReset(): void {
  emit("reset");
}
</script>
