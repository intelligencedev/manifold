<template>
  <section
    class="overview native-view mx-auto flex min-h-full min-w-0 max-w-[1728px] flex-col gap-4 p-5 min-[1200px]:p-6"
  >
    <header class="workspace-toolbar min-h-14">
      <h1 class="text-base font-semibold">Overview</h1>
      <p
        v-if="dashboard"
        class="flex items-center gap-2 text-xs text-muted-foreground"
        data-testid="collection-health"
      >
        <span
          aria-hidden="true"
          class="inline-block h-2 w-2 rounded-full"
          :class="health.tone"
        />
        <span>Now: {{ health.label }}</span>
      </p>
      <nav
        aria-label="Overview sections"
        class="mr-auto flex flex-wrap items-center gap-4"
      >
        <button
          v-for="tab in sections"
          :key="tab.id"
          type="button"
          class="halo-focus rounded-md border px-3 py-1.5 text-sm font-medium"
          :class="
            tab.id === section
              ? 'border-accent/30 bg-accent/10 text-foreground'
              : 'border-transparent text-muted-foreground hover:bg-surface-muted'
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
          <ol v-else class="space-y-2 text-sm" aria-label="Ranked issues">
            <li v-for="item in attention" :key="item.key">
              <button
                type="button"
                class="halo-focus text-left text-accent"
                :data-attention="item.key"
                @click="item.act()"
              >
                {{ item.label }} →
              </button>
            </li>
            <li v-if="!attention.length">
              {{
                snapshot.runs.ended
                  ? "No issues in recorded activity."
                  : "No completed runs recorded."
              }}
            </li>
          </ol>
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
          <UsageCost v-if="snapshot" :snapshot="snapshot" />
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
          <p
            v-if="allTools.length > tools.length"
            class="mt-2 text-xs text-muted-foreground"
          >
            Showing {{ tools.length }} of {{ allTools.length }} tool families.
          </p>
        </section>
        <section data-panel="queue" class="halo-surface">
          <h2>Queue and memory</h2>
          <p v-if="snapshot?.queue">
            <template v-for="status in queueStatuses" :key="status">
              <span v-if="status !== 'queued'" aria-hidden="true"> · </span>
              <RouterLink
                class="halo-focus hover:text-accent hover:underline"
                :to="{ path: '/durable', query: { status } }"
                >{{ num(snapshot.queue[status]) }} {{ status }}</RouterLink
              >
            </template>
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
          ref="diagnostics"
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
import UsageCost from "@/components/overview/UsageCost.vue";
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

const queueStatuses = ["queued", "running", "waiting"] as const;
const sections = [
  { id: "dashboard", label: "Dashboard" },
  { id: "memory", label: "Memory" },
  { id: "queue-ops", label: "Queue Ops" },
] as const;
const recent = ref<InstanceType<typeof RecentRunsPanel>>();
const diagnostics = ref<InstanceType<typeof DiagnosticPanels>>();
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
const allTools = computed(() =>
  (snapshot.value?.tools ?? []).toSorted(
    (a, b) =>
      b.failed + b.timeout - (a.failed + a.timeout) || b.ended - a.ended,
  ),
);
// Keep the row compact. The ranking puts every failing family first.
const tools = computed(() => allTools.value.slice(0, 8));
// Current component health, independent of the selected history window.
const health = computed(() => {
  const s = snapshot.value;
  if (!s)
    return isError.value
      ? { label: "Local history unavailable", tone: "bg-warning" }
      : { label: "Checking", tone: "bg-muted" };
  if (!s.persistent)
    return { label: "Recording in memory only", tone: "bg-warning" };
  if (s.degraded || s.dropped)
    return { label: "Collection interrupted", tone: "bg-warning" };
  return { label: "Recording locally", tone: "bg-success" };
});
const plural = (n: number, one: string, many: string) =>
  num(n) + " " + (n === 1 ? one : many);
const lowDisk = 2 ** 30;
// Ranked by how directly each item blocks work: local collection and startup
// first, then failed work, then items waiting on the user.
const attention = computed(() => {
  const s = snapshot.value;
  if (!s) return [];
  const items: { key: string; label: string; act: () => void }[] = [];
  const diagnosticsSettings = () =>
    router.push({ name: "settings", query: { section: "diagnostics" } });
  if (s.degraded || s.dropped)
    items.push({
      key: "collection",
      label: `Collection interrupted · ${num(s.dropped)} dropped`,
      act: diagnosticsSettings,
    });
  const launches = s.lifecycle?.launches;
  const failedLaunches = launches ? launches.failed + launches.timeout : 0;
  if (failedLaunches)
    items.push({
      key: "launch",
      label: plural(failedLaunches, "failed start", "failed starts"),
      act: () => diagnostics.value?.show("App activity"),
    });
  const free = s.host?.profileFreeBytes;
  if (free != null && free < lowDisk)
    items.push({
      key: "disk",
      label: `Low disk space · ${(free / 2 ** 20).toFixed(0)} MiB free for app data`,
      act: () =>
        router.push({ name: "settings", query: { section: "workspace" } }),
    });
  if (s.runs.failed)
    items.push({
      key: "failed",
      label: plural(s.runs.failed, "failed run", "failed runs"),
      act: () => recent.value?.filterBy("failed"),
    });
  if (s.runs.timeout)
    items.push({
      key: "timeout",
      label: plural(s.runs.timeout, "run timed out", "runs timed out"),
      act: () => recent.value?.filterBy("timeout"),
    });
  const calls = s.attempts ? s.attempts.failed + s.attempts.timeout : 0;
  if (calls)
    items.push({
      key: "provider",
      label: plural(
        calls,
        "provider request failed",
        "provider requests failed",
      ),
      act: () => diagnostics.value?.show("Traces"),
    });
  if (s.pendingInputs)
    items.push({
      key: "input",
      label:
        plural(s.pendingInputs, "request needs", "requests need") +
        " input in Chat",
      act: () => router.push({ name: "chat" }),
    });
  if (s.queue?.waiting)
    items.push({
      key: "waiting",
      label: plural(s.queue.waiting, "waiting task", "waiting tasks"),
      act: () => selectSection("queue-ops"),
    });
  if (s.memory?.evolveErrors)
    items.push({
      key: "memory",
      label: plural(s.memory.evolveErrors, "memory error", "memory errors"),
      act: () => selectSection("memory"),
    });
  if (s.lifecycle?.trayFailures)
    items.push({
      key: "tray",
      label: "Menu bar icon unavailable · use the Dock to reopen",
      act: () => diagnostics.value?.show("App activity"),
    });
  return items;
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
/*
 * Authored layout (09-overview V02). Twelve equal tracks, 16 px gutters and
 * 16 px panel padding. Rows keep a fixed order and minimum heights so larger
 * text can grow a row instead of clipping it. Breakpoints use the width of
 * this container, which excludes the navigation rail.
 */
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
.summary > div {
  min-height: 100px;
}
.dashboard > [data-panel] {
  padding: 1rem;
}
.dashboard > [data-panel="outcomes"],
.dashboard > [data-panel="attention"] {
  min-height: 276px;
}
.dashboard > [data-panel="latency"],
.dashboard > [data-panel="usage"] {
  min-height: 268px;
}
.dashboard > [data-panel="tools"],
.dashboard > [data-panel="queue"] {
  min-height: 236px;
}
.dashboard > [data-panel="runs"] {
  min-height: 320px;
}
.dashboard > [data-panel="diagnostics"] {
  min-height: 240px;
}
.dashboard > section > h2 {
  font-weight: 600;
  margin-bottom: 0.75rem;
}
.dashboard > section > p {
  font-size: 0.875rem;
  color: rgb(var(--color-muted-foreground));
}
/* Below 480 px one tile per row, then two compact tiles per row. */
@container (min-width:480px) {
  .summary > div {
    grid-column: span 6;
  }
}
/* Equal panels go two across only when each keeps 360 px of usable width:
   (800 - 16 gutter) / 2 - 2 × 16 padding = 360. */
@container (min-width:800px) {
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
