<template>
  <section class="halo-surface flex flex-col gap-2">
    <header class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="font-semibold">{{ title }}</h2>
      <button
        type="button"
        class="halo-focus text-xs text-accent"
        :aria-expanded="table"
        @click="table = !table"
      >
        {{ table ? "Chart" : "Data table" }}
      </button>
    </header>
    <p v-if="!points.length" class="text-sm text-muted-foreground">
      {{ message || "No observations in this range." }}
    </p>
    <div
      v-else-if="table"
      class="max-h-60 overflow-auto"
      tabindex="0"
      :aria-label="title + ' data'"
      role="region"
    >
      <table class="w-full text-left text-xs tabular-nums">
        <caption class="sr-only">
          {{
            title
          }}
          by local time
        </caption>
        <thead>
          <tr>
            <th>Period start</th>
            <th>Minutes recorded</th>
            <th v-for="s in series" :key="s.label">{{ s.label }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="(point, i) in points"
            :key="point.at"
            class="border-t border-border"
          >
            <th scope="row" class="py-2 font-normal">{{ format(point.at) }}</th>
            <td>
              {{
                point.coverage
                  ? point.coverage.sampled + " of " + point.coverage.minutes
                  : "—"
              }}
            </td>
            <td v-for="s in series" :key="s.label">
              {{ s.values[i]?.toLocaleString() ?? "—" }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="!hasSamples" class="text-sm text-muted-foreground">
      {{
        latency
          ? "Waiting for at least two visible responses in one period."
          : "No completed runs recorded in this range."
      }}
    </p>
    <template v-else>
      <ul class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <li v-for="s in series" :key="s.label" class="flex items-center gap-1">
          <span aria-hidden="true" :style="{ color: s.color }">{{
            s.key
          }}</span>
          {{ s.label }}
        </li>
      </ul>
      <div class="flex min-h-20 flex-1 gap-2">
        <div
          class="flex flex-col justify-between text-xs tabular-nums text-muted-foreground"
        >
          <span>{{ max.toLocaleString() }}</span
          ><span>0</span>
        </div>
        <svg
          class="min-w-0 flex-1"
          viewBox="0 0 600 120"
          preserveAspectRatio="none"
          role="img"
          :aria-label="
            title +
            ' · ' +
            (latency ? 'seconds' : 'runs') +
            '. Open Data table for exact values.'
          "
        >
          <path
            d="M0 4H600 M0 60H600 M0 116H600"
            stroke="currentColor"
            stroke-opacity=".16"
            vector-effect="non-scaling-stroke"
          />
          <template v-if="latency">
            <g
              v-for="(s, j) in series"
              :key="s.label"
              :stroke="s.color"
              :fill="s.color"
            >
              <path
                :d="line(s.values)"
                fill="none"
                stroke-width="2"
                :stroke-dasharray="j ? '5 3' : undefined"
                vector-effect="non-scaling-stroke"
              />
              <template v-for="(value, i) in s.values" :key="i">
                <circle
                  v-if="value != null && !j"
                  :cx="x(i)"
                  :cy="y(value)"
                  r="2.8"
                />
                <rect
                  v-else-if="value != null"
                  :x="x(i) - 2.6"
                  :y="y(value) - 2.6"
                  width="5.2"
                  height="5.2"
                />
              </template>
            </g>
          </template>
          <template v-else>
            <g v-for="(bars, i) in stacks" :key="i">
              <rect
                v-for="bar in bars"
                :key="bar.label"
                :x="x(i) - step * 0.36"
                :y="y(bar.top)"
                :height="(112 * bar.value) / max"
                :width="step * 0.72"
                :fill="bar.color"
              >
                <title>
                  {{ format(points[i].at) }} · {{ bar.label }} {{ bar.value }}
                </title>
              </rect>
            </g>
          </template>
        </svg>
      </div>
      <div class="flex justify-between gap-4 text-xs text-muted-foreground">
        <span>{{ format(points[0].at) }}</span
        ><span>{{ format(points[points.length - 1].at) }}</span>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import type { Interval } from "@/api/diagnostics";
const props = defineProps<{
  points: Interval[];
  latency?: boolean;
  message: string;
}>();
const table = ref(false);
const title = computed(() =>
  props.latency ? "Response latency" : "Run outcomes",
);
const format = (at: string) =>
  new Date(at).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
const series = computed(() => {
  const create = (
    label: string,
    key: string,
    color: string,
    get: (point: Interval) => number | null,
  ) => ({
    label,
    key,
    color,
    values: props.points.map((p) => (p.observed ? get(p) : null)),
  });
  return props.latency
    ? [
        create(
          "Median (s)",
          "●",
          "rgb(var(--color-accent))",
          (p) => p.firstVisible.medianSeconds,
        ),
        create("P95 (s)", "■", "#d38a30", (p) => p.firstVisible.p95Seconds),
      ]
    : [
        create("Succeeded", "●", "#279c86", (p) => p.runs.success),
        create("Failed", "■", "#d76460", (p) => p.runs.failed),
        create("Timed out", "▲", "#d38a30", (p) => p.runs.timeout),
        create("Cancelled", "◆", "#8292a7", (p) => p.runs.cancelled),
      ];
});
const stacks = computed(() =>
  props.points.map((_, i) => {
    let top = 0;
    return series.value.map((s) => {
      const value = s.values[i] ?? 0;
      top += value;
      return { label: s.label, value, top, color: s.color };
    });
  }),
);
const values = computed(() =>
  props.latency
    ? series.value.flatMap((s) => s.values.filter((v) => v != null))
    : props.points.map((p) => p.runs.ended),
);
const hasSamples = computed(() =>
  props.latency ? values.value.length > 0 : values.value.some((n) => n > 0),
);
const max = computed(() => Math.max(1, Math.ceil(Math.max(...values.value))));
const step = computed(() => 600 / Math.max(props.points.length, 1));
const x = (i: number) => step.value * (i + 0.5);
const y = (n: number) => 116 - (n * 112) / max.value;
function line(data: (number | null)[]) {
  return data
    .map((v, i) =>
      v == null ? "" : (data[i - 1] == null ? "M" : "L") + x(i) + " " + y(v),
    )
    .join(" ");
}
</script>
