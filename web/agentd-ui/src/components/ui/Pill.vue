<template>
  <span :class="classes">
    <slot />
  </span>
</template>

<script setup lang="ts">
import { computed, type PropType } from "vue";

type PillTone =
  | "accent"
  | "neutral"
  | "success"
  | "danger"
  | "warning"
  | "info";
type PillSize = "sm" | "md";

const props = defineProps({
  tone: { type: String as PropType<PillTone>, default: "neutral" },
  size: { type: String as PropType<PillSize>, default: "md" },
  glow: { type: Boolean, default: false },
});

const toneClasses: Record<PillTone, string> = {
  accent: "bg-accent/5 text-accent border border-accent/30",
  neutral:
    "bg-surface-muted text-muted-foreground border border-[rgb(var(--line-strong))]",
  success: "bg-success/5 text-success border border-success/30",
  danger: "bg-danger/5 text-danger border border-danger/30",
  warning: "bg-warning/5 text-warning border border-warning/30",
  info: "bg-info/5 text-info border border-info/30",
};

const classes = computed(() => [
  "inline-flex items-center gap-1 rounded-[var(--r-chip)] font-mono leading-none tracking-[0.04em]",
  props.size === "sm" ? "px-1.5 py-[3px] text-[10px]" : "px-2 py-1 text-[11px]",
  toneClasses[props.tone],
]);
</script>
