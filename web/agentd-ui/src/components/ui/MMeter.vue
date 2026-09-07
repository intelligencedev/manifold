<template>
  <div
    ref="rootRef"
    class="m-meter relative overflow-hidden rounded-[var(--r-chip)] border border-border bg-muted"
    :class="
      orientation === 'horizontal' ? 'h-1.5 w-full' : 'min-h-4 h-full w-1.5'
    "
    role="meter"
    :aria-label="label"
    aria-valuemin="0"
    aria-valuemax="1"
    :aria-valuenow="level"
    :aria-valuetext="valueText"
    :data-orientation="orientation"
    :data-segments="segments > 1 ? segments : undefined"
    :data-clip="clip ? 'true' : undefined"
  >
    <div
      aria-hidden="true"
      class="m-meter-fill absolute"
      :class="[
        orientation === 'horizontal'
          ? 'inset-y-0 left-0 w-full origin-left'
          : 'inset-x-0 bottom-0 h-full origin-bottom',
        clip ? 'bg-destructive' : 'bg-live',
      ]"
    />
    <div
      v-if="peak !== undefined"
      aria-hidden="true"
      class="m-meter-peak absolute bg-foreground"
      :class="
        orientation === 'horizontal'
          ? 'inset-y-0 left-0 w-px'
          : 'inset-x-0 bottom-0 h-px'
      "
    />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watchPostEffect } from "vue";

const props = withDefaults(
  defineProps<{
    value: number;
    label?: string;
    peak?: number;
    orientation?: "horizontal" | "vertical";
    segments?: number;
    clip?: boolean;
    /** Interpret `value` and `peak` as dBFS between `minDb` and 0. */
    db?: boolean;
    minDb?: number;
  }>(),
  {
    label: "Level",
    peak: undefined,
    orientation: "horizontal",
    segments: 0,
    clip: false,
    db: false,
    minDb: -60,
  },
);

const rootRef = ref<HTMLElement | null>(null);

function normalize(raw: number) {
  if (!Number.isFinite(raw)) return 0;
  if (props.db) {
    const span = -props.minDb;
    if (span <= 0) return 0;
    return Math.min(1, Math.max(0, (raw - props.minDb) / span));
  }
  return Math.min(1, Math.max(0, raw));
}

const level = computed(() => normalize(props.value));
const valueText = computed(() =>
  props.db ? `${props.value} dB` : `${Math.round(level.value * 100)}%`,
);

// Levels update at audio rates, so the hot path only writes two custom
// properties on one element — no reactive child nodes, no per-frame objects.
// Segmentation is a static mask, not a list of segment elements.
const segmentMask = computed(() => {
  if (!props.segments || props.segments < 2) return "none";
  const step = 100 / props.segments;
  const axis = props.orientation === "horizontal" ? "to right" : "to top";
  return `repeating-linear-gradient(${axis}, #000 0 calc(${step}% - 2px), transparent calc(${step}% - 2px) ${step}%)`;
});

watchPostEffect(() => {
  const root = rootRef.value;
  if (!root) return;
  root.style.setProperty("--m-level", String(level.value));
  root.style.setProperty(
    "--m-peak",
    props.peak === undefined ? "0" : String(normalize(props.peak)),
  );
  root.style.setProperty("--m-mask", segmentMask.value);
});
</script>

<style scoped>
.m-meter-fill {
  transform: scaleX(var(--m-level, 0));
  mask-image: var(--m-mask, none);
  -webkit-mask-image: var(--m-mask, none);
  transition: transform 60ms linear;
}

.m-meter[data-orientation="vertical"] .m-meter-fill {
  transform: scaleY(var(--m-level, 0));
}

.m-meter-peak {
  left: calc(var(--m-peak, 0) * 100%);
}

.m-meter[data-orientation="vertical"] .m-meter-peak {
  left: 0;
  bottom: calc(var(--m-peak, 0) * 100%);
}

@media (prefers-reduced-motion: reduce) {
  .m-meter-fill {
    transition: none;
  }
}
</style>
