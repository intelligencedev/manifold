<template>
  <section class="halo-surface flex flex-col gap-4">
    <header class="flex flex-wrap items-start justify-between gap-2">
      <div>
        <h2 class="text-base font-semibold">Run throughput</h2>
        <p class="text-xs text-muted-foreground">
          Starts per {{ interval.label }}
        </p>
      </div>
      <p
        v-if="!message && runs.length"
        class="text-xs tabular-nums text-muted-foreground"
      >
        Peak {{ peak.toLocaleString() }} · Latest
        {{ buckets.at(-1)?.count.toLocaleString() }}
      </p>
    </header>
    <p v-if="message || !runs.length" class="text-sm text-muted-foreground">
      {{ message || "No runs started in this range." }}
    </p>
    <figure v-else class="flex min-h-0 flex-1 flex-col justify-end gap-2">
      <ol
        aria-label="Runs started by interval"
        class="flex flex-1 items-end gap-1 border-b border-border"
      >
        <li
          v-for="bucket in buckets"
          :key="bucket.start"
          class="flex h-full min-w-0 flex-1 flex-col justify-end"
          :title="bucket.description"
        >
          <span class="sr-only">{{ bucket.description }}</span>
          <span
            class="rounded-t-sm bg-[rgb(var(--data))]"
            :style="{ height: peak ? (bucket.count / peak) * 100 + '%' : '0%' }"
          />
        </li>
      </ol>
      <figcaption
        class="flex justify-between text-xs tabular-nums text-muted-foreground"
      >
        <span>{{ formatTime(buckets[0].start) }}</span>
        <span>{{ formatTime(updatedAt) }}</span>
      </figcaption>
    </figure>
  </section>
</template>

<script setup lang="ts">
import { computed } from "vue";
import type { AgentRun } from "@/api/client";
import type { MetricsTimeRangeValue } from "@/composables/observability/useTokenMetrics";

const props = defineProps<{
  runs: AgentRun[];
  range: MetricsTimeRangeValue;
  updatedAt: number;
  message: string;
}>();
const interval = computed(
  () =>
    ({
      "1h": { count: 12, minutes: 5, label: "5 minutes" },
      "6h": { count: 12, minutes: 30, label: "30 minutes" },
      "12h": { count: 12, minutes: 60, label: "hour" },
      "24h": { count: 24, minutes: 60, label: "hour" },
      "7d": { count: 14, minutes: 720, label: "12 hours" },
      "30d": { count: 30, minutes: 1440, label: "day" },
    })[props.range],
);

const buckets = computed(() => {
  const width = interval.value.minutes * 60_000;
  const counts = Array<number>(interval.value.count).fill(0);
  const beginning = props.updatedAt - counts.length * width;
  for (const run of props.runs) {
    const createdAt = Date.parse(run.createdAt);
    if (createdAt >= beginning && createdAt <= props.updatedAt) {
      const index = Math.min(
        counts.length - 1,
        Math.floor((createdAt - beginning) / width),
      );
      counts[index]++;
    }
  }
  return counts.map((count, index) => {
    const start = beginning + index * width;
    return {
      start,
      count,
      description: `${formatTime(start)} – ${formatTime(start + width)} · ${count} ${count === 1 ? "run" : "runs"}`,
    };
  });
});
const peak = computed(() =>
  Math.max(...buckets.value.map((bucket) => bucket.count)),
);
function formatTime(date: number) {
  return new Date(date).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
}
</script>
