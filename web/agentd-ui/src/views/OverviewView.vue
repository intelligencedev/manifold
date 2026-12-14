<template>
  <section
    class="overview native-view mx-auto flex min-h-full min-w-0 max-w-[1704px] flex-col gap-4 p-3"
  >
    <header class="flex min-h-12 flex-wrap items-center gap-4">
      <h1 class="text-xl font-semibold">Overview</h1>
      <nav
        aria-label="Overview sections"
        class="mr-auto flex flex-wrap items-center gap-4"
      >
        <button
          v-for="tab in sections"
          :key="tab.id"
          type="button"
          class="halo-focus border-b-2 py-2 text-sm font-medium"
          :class="
            tab.id === section
              ? 'border-accent text-foreground'
              : 'border-transparent text-muted-foreground'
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
        >Time range
        <select
          v-model="range"
          class="halo-focus rounded border border-border bg-surface px-2 py-1.5 text-foreground"
        >
          <option v-for="w in windows" :key="w" :value="w">Last {{ w }}</option>
        </select>
      </label>
      <template v-if="dashboard">
        <button
          type="button"
          class="halo-focus text-sm text-accent"
          :disabled="isFetching"
          @click="refetch()"
        >
          Refresh
        </button>
        <button
          type="button"
          class="halo-focus text-sm text-accent"
          :aria-pressed="paused"
          @click="paused = !paused"
        >
          {{ paused ? "Resume" : "Pause" }} refresh
        </button>
      </template>
    </header>
    <template v-if="dashboard">
      <div role="status" class="min-h-5 text-xs text-muted-foreground">
        {{ message }}
        <template v-if="snapshot"
          >Updated {{ new Date(snapshot.asOf).toLocaleTimeString() }} ·
          {{ snapshot.resolutionSeconds / 60 }} min intervals{{
            snapshot.partial ? " · Partial coverage" : ""
          }}</template
        >
      </div>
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
            <span class="my-1 block text-2xl font-semibold tabular-nums">{{
              stat.value ?? "—"
            }}</span>
            <span class="block text-xs text-muted-foreground">{{
              stat.detail
            }}</span>
          </dd>
        </div>
      </dl>
      <div class="dashboard grid min-w-0 gap-4">
        <IntervalChart
          data-panel="outcomes"
          :points="snapshot?.points ?? []"
          :message="message"
        />
        <section data-panel="attention" class="halo-surface">
          <h2>Needs attention</h2>
          <p v-if="!snapshot">{{ message }}</p>
          <ul v-else class="space-y-2 text-sm">
            <li v-if="snapshot.degraded || snapshot.dropped">
              <button
                type="button"
                class="halo-focus text-left text-accent"
                @click="
                  router.push({
                    name: 'settings',
                    query: { section: 'diagnostics' },
                  })
                "
              >
                Collection interrupted · {{ snapshot.dropped }} dropped →
              </button>
            </li>
            <li v-if="snapshot.runs.failed">
              <button
                type="button"
                class="halo-focus text-accent"
                @click="recent?.filterBy('failed')"
              >
                {{ snapshot.runs.failed }} failed
                {{ snapshot.runs.failed === 1 ? "run" : "runs" }} →
              </button>
            </li>
            <li v-if="snapshot.runs.timeout">
              <button
                type="button"
                class="halo-focus text-accent"
                @click="recent?.filterBy('timeout')"
              >
                {{ snapshot.runs.timeout }} timed out →
              </button>
            </li>
            <li v-if="snapshot.pendingInputs">
              <button
                type="button"
                class="halo-focus text-accent"
                @click="router.push({ name: 'chat' })"
              >
                {{ num(snapshot.pendingInputs) }}
                {{
                  snapshot.pendingInputs === 1
                    ? "request needs"
                    : "requests need"
                }}
                input in Chat →
              </button>
            </li>
            <li v-if="snapshot.queue?.waiting">
              <button
                type="button"
                class="halo-focus text-accent"
                @click="selectSection('queue-ops')"
              >
                {{ snapshot.queue.waiting }} waiting tasks →
              </button>
            </li>
            <li v-if="snapshot.memory?.evolveErrors">
              <button
                type="button"
                class="halo-focus text-accent"
                @click="selectSection('memory')"
              >
                {{ snapshot.memory.evolveErrors }} memory errors →
              </button>
            </li>
            <li v-if="!attention">
              {{
                snapshot.runs.ended
                  ? "No issues in recorded activity."
                  : "No completed runs recorded."
              }}
            </li>
          </ul>
          <button
            v-if="snapshot && !snapshot.runs.ended"
            type="button"
            class="halo-focus mt-3 text-sm text-accent"
            @click="router.push({ name: 'chat' })"
          >
            Open chat →
          </button>
        </section>
        <IntervalChart
          data-panel="latency"
          latency
          :points="snapshot?.points ?? []"
          :message="message"
        />
        <section data-panel="usage" class="halo-surface">
          <h2>Model usage</h2>
          <p v-if="!snapshot?.providers.length">
            {{ message || "No measured provider usage." }}
          </p>
          <ul v-else class="space-y-3">
            <li
              v-for="item in snapshot.providers"
              :key="item.provider"
              class="text-xs"
            >
              <div class="flex flex-wrap justify-between gap-1">
                <strong>{{ item.provider }}</strong
                ><span
                  >{{ num(item.input) }} input ·
                  {{ num(item.output) }} output</span
                >
              </div>
              <div
                class="mt-1 flex h-2 overflow-hidden rounded bg-muted/20"
                aria-hidden="true"
              >
                <div
                  class="bg-accent"
                  :style="{ width: (100 * item.input) / peak + '%' }"
                />
                <div
                  class="bg-[#279c86]"
                  :style="{ width: (100 * item.output) / peak + '%' }"
                />
              </div>
            </li>
          </ul>
          <p v-if="snapshot" class="mt-3">
            {{ snapshot.estimated.attempts }} estimated ·
            {{ snapshot.missingUsage }} unreported · Pricing unavailable
          </p>
        </section>
        <section data-panel="tools" class="halo-surface">
          <div class="flex flex-wrap items-baseline justify-between gap-2">
            <h2>Tool reliability</h2>
            <BrowserActivity
              v-if="snapshot"
              :rows="snapshot.browser ?? []"
              :grants="snapshot.browserGrants"
              :range="range"
            />
          </div>
          <p v-if="!tools.length">{{ message || "No tool calls recorded." }}</p>
          <table v-else class="w-full text-left text-xs tabular-nums">
            <thead>
              <tr>
                <th>Family</th>
                <th>Calls</th>
                <th>Failed</th>
                <th>P95</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="tool in tools"
                :key="tool.class"
                class="border-t border-border"
              >
                <th scope="row" class="py-2 font-normal">{{ tool.class }}</th>
                <td>{{ num(tool.ended) }}</td>
                <td>{{ num(tool.failed + tool.timeout) }}</td>
                <td>{{ seconds(tool.p95Seconds) ?? "—" }}</td>
              </tr>
            </tbody>
          </table>
        </section>
        <section data-panel="queue" class="halo-surface">
          <h2>Queue and memory</h2>
          <p v-if="snapshot?.queue">
            {{ num(snapshot.queue.queued) }} queued ·
            {{ num(snapshot.queue.running) }} running ·
            {{ num(snapshot.queue.waiting) }} waiting
          </p>
          <p v-else>Queue status unavailable</p>
          <p class="text-sm text-subtle-foreground">
            {{
              snapshot?.pendingInputs == null
                ? "Chat input status unavailable"
                : num(snapshot.pendingInputs) +
                  (snapshot.pendingInputs === 1
                    ? " pending chat request"
                    : " pending chat requests")
            }}
          </p>
          <p v-if="snapshot?.memory" class="mt-3">
            {{ num(snapshot.memory.hits) }} results ·
            {{ num(snapshot.memory.searches) }} searches this session
          </p>
          <p v-else class="mt-3">Memory metrics unavailable</p>
          <div class="mt-4 flex flex-wrap gap-4 text-sm text-accent">
            <button class="halo-focus" @click="selectSection('queue-ops')">
              Queue Ops →
            </button>
            <button class="halo-focus" @click="selectSection('memory')">
              Memory →
            </button>
          </div>
        </section>
        <RecentRunsPanel
          ref="recent"
          data-panel="runs"
          :active="visible"
          :range="range"
          :refresh="dataUpdatedAt"
        />
        <DiagnosticPanels
          :snapshot="snapshot"
          :range="range"
          :message="message"
        />
      </div>
    </template>
    <MemoryCommandCenter v-else-if="section === 'memory'" :time-range="range" />
    <DurableView v-else embedded class="min-h-0 flex-1" />
  </section>
</template>
<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { useRoute, useRouter } from "vue-router";
import { fetchOverview, windows, type HistoryWindow } from "@/api/diagnostics";
import MemoryCommandCenter from "@/components/observability/MemoryCommandCenter.vue";
import IntervalChart from "@/components/overview/IntervalChart.vue";
import RecentRunsPanel from "@/components/overview/RecentRunsPanel.vue";
import BrowserActivity from "@/components/overview/BrowserActivity.vue";
import DiagnosticPanels from "@/components/overview/DiagnosticPanels.vue";
import DurableView from "@/views/DurableView.vue";

const sections = [
  { id: "dashboard", label: "Dashboard" },
  { id: "memory", label: "Memory" },
  { id: "queue-ops", label: "Queue Ops" },
] as const;
const recent = ref<InstanceType<typeof RecentRunsPanel>>();
const route = useRoute();
const router = useRouter();
const section = computed(() => {
  const tab = Array.isArray(route.query.tab)
    ? route.query.tab[0]
    : route.query.tab;
  return tab === "memory" || tab === "queue-ops" ? tab : "dashboard";
});
const dashboard = computed(() => section.value === "dashboard");
function selectSection(id: (typeof sections)[number]["id"]) {
  void router.replace({
    query: { ...route.query, tab: id === "dashboard" ? undefined : id },
    hash: route.hash,
  });
}
const range = ref<HistoryWindow>("24h");
const paused = ref(false);
const visible = ref(!document.hidden);
function visibility() {
  visible.value = !document.hidden;
}
document.addEventListener("visibilitychange", visibility);
onUnmounted(() => document.removeEventListener("visibilitychange", visibility));
const {
  data: snapshot,
  isError,
  isFetching,
  refetch,
  dataUpdatedAt,
} = useQuery({
  queryKey: computed(() => ["diagnostic-overview", range.value]),
  queryFn: ({ signal }) => fetchOverview(range.value, signal),
  enabled: computed(() => dashboard.value && visible.value && !paused.value),
  refetchInterval: ({ state: { data } }) =>
    data?.queue?.running || data?.activeRuns ? 5000 : 15000,
  staleTime: 15000,
  retry: false,
});
const num = (n?: number) => n?.toLocaleString();
const seconds = (n?: number | null) =>
  n == null
    ? undefined
    : n.toLocaleString(undefined, { maximumFractionDigits: 2 }) + " s";
const message = computed(() =>
  isError.value
    ? snapshot.value
      ? "Refresh failed. Showing previous data. "
      : "Local history unavailable"
    : !snapshot.value
      ? "Loading history…"
      : !snapshot.value.persistent
        ? "History unavailable. "
        : "",
);
const peak = computed(() =>
  Math.max(
    1,
    ...(snapshot.value?.providers ?? []).map(
      (item) => item.input + item.output,
    ),
  ),
);
const tools = computed(() =>
  (snapshot.value?.tools ?? []).toSorted(
    (a, b) =>
      b.failed + b.timeout - (a.failed + a.timeout) || b.ended - a.ended,
  ),
);
const attention = computed(() => {
  const s = snapshot.value;
  return (
    s &&
    (s.degraded ||
      s.dropped ||
      s.runs.failed ||
      s.runs.timeout ||
      s.pendingInputs ||
      s.queue?.waiting ||
      s.memory?.evolveErrors)
  );
});
const stats = computed(() => {
  const s = snapshot.value?.persistent ? snapshot.value : undefined;
  const rate = s?.successRate;
  return [
    {
      label: "Ended runs",
      value: num(s?.runs.ended),
      detail:
        "Last " +
        range.value +
        (snapshot.value?.activeRuns == null
          ? ""
          : " · " + num(snapshot.value.activeRuns) + " active now"),
    },
    {
      label: "Success rate",
      value:
        rate == null
          ? undefined
          : (100 * rate).toLocaleString(undefined, {
              maximumFractionDigits: 1,
            }) + "%",
      detail: s
        ? num(s.runs.ended - s.runs.cancelled) + " non-cancelled runs"
        : "No outcomes",
    },
    {
      label: "Median first response",
      value: seconds(s?.firstVisible.medianSeconds),
      detail: s
        ? num(s.firstVisible.samples) + " visible responses"
        : "No timings",
    },
    {
      label: "Measured tokens",
      value: s?.measured.attempts
        ? num(s.measured.input + s.measured.output)
        : undefined,
      detail: s
        ? num(s.measured.attempts) + " measured attempts"
        : "No measurements",
    },
  ];
});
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
  grid-column: 1/-1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.dashboard > [data-panel] {
  padding: 1rem;
  min-height: 14.75rem;
  max-height: 24rem;
  overflow: auto;
}
.dashboard > [data-panel="outcomes"],
.dashboard > [data-panel="attention"] {
  height: 17.25rem;
}
.dashboard > [data-panel="latency"],
.dashboard > [data-panel="usage"] {
  height: 16.75rem;
}
.dashboard > [data-panel="runs"] {
  height: 20rem;
}
.dashboard > [data-panel="diagnostics"] {
  height: 15rem;
}
.dashboard > section > h2 {
  font-weight: 600;
  margin-bottom: 0.75rem;
}
.dashboard > section > p {
  font-size: 0.875rem;
  color: rgb(var(--color-muted-foreground));
}
@container (min-width:480px) {
  .summary > div {
    grid-column: span 6;
  }
}
@container (min-width:760px) {
  .dashboard
    > :is(
      [data-panel="latency"],
      [data-panel="usage"],
      [data-panel="tools"],
      [data-panel="queue"]
    ) {
    grid-column: span 6;
  }
}
@container (min-width:1120px) {
  .summary > div {
    grid-column: span 3;
  }
  .dashboard > [data-panel="outcomes"] {
    grid-column: span 8;
  }
  .dashboard > [data-panel="attention"] {
    grid-column: span 4;
  }
}
</style>
