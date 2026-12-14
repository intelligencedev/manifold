<template>
  <section
    class="overview native-view mx-auto flex min-h-full min-w-0 max-w-[1704px] flex-col gap-4 p-3"
  >
    <header class="flex min-h-12 flex-wrap items-center justify-between gap-3">
      <nav
        aria-label="Overview sections"
        class="flex flex-wrap items-center gap-5"
      >
        <button
          v-for="tab in sections"
          :key="tab.id"
          type="button"
          class="halo-focus border-b-2 py-2 text-sm font-medium"
          :class="
            tab.id === section
              ? 'border-accent text-foreground'
              : 'border-transparent text-muted-foreground hover:text-foreground'
          "
          :aria-pressed="tab.id === section"
          @click="selectSection(tab.id)"
        >
          {{ tab.label }}
        </button>
      </nav>
      <label
        v-if="section !== 'queue-ops'"
        class="flex items-center gap-2 text-xs text-muted-foreground"
      >
        Time range
        <select
          v-model="range"
          class="halo-focus rounded border border-border bg-surface px-2 py-1.5 text-foreground"
        >
          <option
            v-for="option in TOKEN_METRIC_TIME_RANGES"
            :key="option.value"
            :value="option.value"
          >
            {{ option.label }}
          </option>
        </select>
      </label>
    </header>

    <template v-if="section === 'dashboard'">
      <dl class="summary grid min-w-0 gap-4" aria-label="Activity summary">
        <div
          v-for="stat in stats"
          :key="stat.label"
          class="halo-surface min-w-0 p-4"
        >
          <dt class="text-xs font-medium text-muted-foreground">
            {{ stat.label }}
          </dt>
          <dd>
            <span class="my-1 block text-2xl font-semibold tabular-nums">
              {{ stat.value?.toLocaleString() ?? "—" }}
            </span>
            <span class="block text-xs text-muted-foreground">
              {{ stat.message || stat.detail }}
            </span>
          </dd>
        </div>
      </dl>

      <div class="dashboard grid min-w-0 gap-4">
        <RunThroughputPanel
          data-panel="throughput"
          :runs="runs"
          :range="range"
          :updated-at="runsUpdatedAt"
          :message="runsMessage"
        />
        <AgentsPanel
          data-panel="agents"
          :agents="specialists ?? []"
          :message="specialistsMessage"
        />
        <TracesPanel data-panel="traces" :time-range="range" />
        <TokenUsagePanel data-panel="tokens" :time-range="range" />
        <MemoryMetricsPanel data-panel="metrics" :time-range="range" />
        <MemoryPanel data-panel="memory" />
        <RecentRunsPanel
          data-panel="runs"
          :runs="recentRuns"
          :message="runsMessage"
        />
        <LogsPanel
          data-panel="logs"
          :time-range="range"
          :selected-log-id="selectedLogId"
          @select-log="openLogDetail"
        />
      </div>
    </template>

    <MemoryCommandCenter v-else-if="section === 'memory'" :time-range="range" />
    <DurableView v-else embedded class="min-h-0 flex-1" />

    <LogDetailDrawer
      :open="Boolean(selectedLogId)"
      :log-id="selectedLogId"
      :window="selectedLogWindow"
      @close="selectedLogId = null"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { useRoute, useRouter } from "vue-router";

import { fetchAgentRuns, listSpecialists } from "@/api/client";
import LogDetailDrawer from "@/components/observability/LogDetailDrawer.vue";
import LogsPanel from "@/components/observability/LogsPanel.vue";
import MemoryCommandCenter from "@/components/observability/MemoryCommandCenter.vue";
import MemoryMetricsPanel from "@/components/observability/MemoryMetricsPanel.vue";
import MemoryPanel from "@/components/observability/MemoryPanel.vue";
import TokenUsagePanel from "@/components/observability/TokenUsagePanel.vue";
import TracesPanel from "@/components/observability/TracesPanel.vue";
import AgentsPanel from "@/components/overview/AgentsPanel.vue";
import RecentRunsPanel from "@/components/overview/RecentRunsPanel.vue";
import RunThroughputPanel from "@/components/overview/RunThroughputPanel.vue";
import {
  TOKEN_METRIC_TIME_RANGES,
  type MetricsTimeRangeValue,
} from "@/composables/observability/useTokenMetrics";
import DurableView from "@/views/DurableView.vue";

const sections = [
  { id: "dashboard", label: "Dashboard" },
  { id: "memory", label: "Memory" },
  { id: "queue-ops", label: "Queue Ops" },
] as const;
const route = useRoute();
const router = useRouter();
const section = computed(() => {
  const tab = Array.isArray(route.query.tab)
    ? route.query.tab[0]
    : route.query.tab;
  return tab === "memory" || tab === "queue-ops" ? tab : "dashboard";
});
const isDashboard = computed(() => section.value === "dashboard");

function selectSection(id: (typeof sections)[number]["id"]) {
  void router.replace({
    query: { ...route.query, tab: id === "dashboard" ? undefined : id },
    hash: route.hash,
  });
}

const range = ref<MetricsTimeRangeValue>("24h");
const selectedLogId = ref<string | null>(null);
const selectedLogWindow = ref<MetricsTimeRangeValue>("24h");
function openLogDetail(payload: { id: string; window: MetricsTimeRangeValue }) {
  selectedLogId.value = payload.id;
  selectedLogWindow.value = payload.window;
}

const { data: specialists, isPending: specsPending } = useQuery({
  queryKey: ["specialists"],
  queryFn: listSpecialists,
  enabled: isDashboard,
  staleTime: 30_000,
});
const limit = 5000;
const {
  data: runsData,
  isPending: runsPending,
  dataUpdatedAt: runsUpdatedAt,
} = useQuery({
  queryKey: computed(() => ["agent-runs", "throughput", range.value]),
  queryFn: () => fetchAgentRuns({ window: range.value, limit }),
  enabled: isDashboard,
  staleTime: 15_000,
});
const runs = computed(() => runsData.value ?? []);
const recentRuns = computed(() =>
  runs.value
    .toSorted((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))
    .slice(0, 6),
);
const runsMessage = computed(() =>
  runsPending.value
    ? "Loading runs…"
    : !runsData.value
      ? "Run history unavailable"
      : "",
);
const specialistsMessage = computed(() =>
  specsPending.value
    ? "Loading specialists…"
    : !specialists.value
      ? "Specialists unavailable"
      : "",
);
const stats = computed(() => [
  {
    label: "Runs started",
    value: runsData.value?.length,
    message: runsMessage.value,
    detail:
      runs.value.length === limit
        ? "Latest records only"
        : TOKEN_METRIC_TIME_RANGES.find((item) => item.value === range.value)
            ?.label,
  },
  {
    label: "Running",
    value: runsData.value?.filter((run) => run.status === "running").length,
    message: runsMessage.value,
    detail: "Started in this range",
  },
  {
    label: "Paused",
    value: specialists.value?.filter((agent) => agent.paused).length,
    message: specialistsMessage.value,
    detail: "Specialists on hold",
  },
  {
    label: "Specialists",
    value: specialists.value?.length,
    message: specialistsMessage.value,
    detail: "All configured roles",
  },
]);
</script>

<style scoped>
.overview {
  container-type: inline-size;
}
.summary,
.dashboard {
  grid-template-columns: repeat(12, minmax(0, 1fr));
}
.summary > div,
.dashboard > [data-panel] {
  grid-column: 1 / -1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.dashboard > [data-panel] {
  padding: 1rem;
  height: 20rem;
}
.dashboard > [data-panel="runs"] {
  height: auto;
  min-height: 20rem;
}
.dashboard > [data-panel="metrics"],
.dashboard > [data-panel="memory"] {
  height: 24rem;
}
.dashboard > [data-panel="logs"] {
  height: 30rem;
}
@container (min-width:480px) {
  .summary > div {
    grid-column: span 6;
  }
}
@container (min-width:760px) {
  .dashboard
    > :is(
      [data-panel="traces"],
      [data-panel="tokens"],
      [data-panel="metrics"],
      [data-panel="memory"]
    ) {
    grid-column: span 6;
  }
}
@container (min-width:1120px) {
  .summary > div {
    grid-column: span 3;
  }
  .dashboard > [data-panel="throughput"] {
    grid-column: span 8;
  }
  .dashboard > [data-panel="agents"] {
    grid-column: span 4;
  }
}
</style>
