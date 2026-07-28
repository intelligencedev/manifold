<template>
  <span :class="classes">
    <slot />
  </span>
</template>

<script setup lang="ts">
import { computed } from "vue";

const props = withDefaults(
  defineProps<{
    tone?: "neutral" | "run" | "ok" | "warn" | "danger" | "data";
  }>(),
  {
    tone: "neutral",
  },
);

const toneClasses = {
  neutral:
    "border-[rgb(var(--line-strong))] bg-surface-muted text-muted-foreground",
  run: "border-live/40 bg-transparent text-live",
  ok: "border-success/30 bg-success/5 text-success",
  warn: "border-warning/30 bg-warning/5 text-warning",
  danger: "border-danger/30 bg-danger/5 text-danger",
  data: "border-info/30 bg-info/5 text-info",
};

const classes = computed(() => [
  "inline-flex items-center rounded-[var(--r-chip)] border px-1.5 py-[3px] font-mono text-[10px] leading-none tracking-[0.04em]",
  toneClasses[props.tone],
]);
</script>
