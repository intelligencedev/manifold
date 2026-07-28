<template>
  <span :class="classes">
    <slot />
  </span>
</template>

<script setup lang="ts">
import { computed, type PropType } from "vue";

type ChipSize = "sm" | "md";

const props = defineProps({
  size: { type: String as PropType<ChipSize>, default: "sm" },
  muted: { type: Boolean, default: false },
});

const classes = computed(() => [
  "inline-flex items-center rounded-[var(--r-chip)] border font-mono tracking-[0.04em] text-muted-foreground",
  props.muted
    ? "border-border bg-surface"
    : "border-[rgb(var(--line-strong))] bg-surface-muted",
  props.size === "md" ? "px-2 py-1 text-[11px]" : "px-1.5 py-[3px] text-[10px]",
]);
</script>
