<template>
  <div
    :class="[
      'flex items-baseline gap-2.5 rounded-3 border border-border bg-surface px-3 py-2',
      borderClass,
    ]"
    role="status"
  >
    <strong
      :class="[
        'font-mono text-[10px] font-semibold tracking-[0.06em]',
        textClass,
      ]"
      >{{ label }}</strong
    >
    <span class="text-xs text-muted-foreground"><slot /></span>
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";

const props = defineProps<{
  state: "ok" | "info" | "warn" | "fail";
  label: string;
}>();

const borderClass = computed(
  () =>
    ({
      ok: "border-l-2 border-l-success",
      info: "border-l-2 border-l-info",
      warn: "border-l-2 border-l-warning",
      fail: "border-l-2 border-l-danger",
    })[props.state],
);

const textClass = computed(
  () =>
    ({
      ok: "text-success",
      info: "text-info",
      warn: "text-warning",
      fail: "text-danger",
    })[props.state],
);
</script>
