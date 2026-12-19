<template>
  <section
    aria-label="All queues"
    class="grid shrink-0 grid-cols-3 gap-px overflow-hidden rounded-lg border border-border bg-border lg:grid-cols-6"
  >
    <button
      v-for="item in statuses"
      :key="item.key"
      type="button"
      class="halo-focus flex min-w-0 flex-wrap items-center justify-between gap-1 bg-surface px-3 py-3 text-left hover:bg-surface-muted focus-visible:z-10 focus-visible:ring-inset"
      :class="selected === item.key ? 'ring-2 ring-inset ring-accent' : ''"
      :aria-pressed="selected === undefined ? undefined : selected === item.key"
      @click="$emit('select', item.key)"
    >
      <span class="text-xs font-medium capitalize text-subtle-foreground">{{
        item.key
      }}</span>
      <strong
        class="text-base font-semibold tabular-nums"
        :class="counts[item.key] ? item.tone : 'text-subtle-foreground'"
        >{{ counts[item.key].toLocaleString() }}</strong
      >
    </button>
  </section>
</template>
<script setup lang="ts">
import type { DurableTaskStatus } from "@/api/durable";
defineProps<{
  counts: Record<DurableTaskStatus, number>;
  selected?: DurableTaskStatus | "";
}>();
defineEmits<{ select: [status: DurableTaskStatus] }>();
const statuses = [
  { key: "failed", tone: "text-danger" },
  { key: "waiting", tone: "text-warning" },
  { key: "running", tone: "text-live" },
  { key: "queued", tone: "text-info" },
  { key: "completed", tone: "text-success" },
  { key: "cancelled", tone: "text-subtle-foreground" },
] as const;
</script>
