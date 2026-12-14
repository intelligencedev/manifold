<template>
  <section data-panel="diagnostics" class="halo-surface flex flex-col gap-3">
    <h2 class="font-semibold">Diagnostics</h2>
    <p v-if="snapshot" class="text-sm tabular-nums">
      {{ snapshot.persistent ? "Local history" : "Memory only" }} ·
      {{ (snapshot.bytes / 1048576).toFixed(1) }} MiB ·
      {{ snapshot.queued.toLocaleString() }} queued ·
      {{ snapshot.dropped.toLocaleString() }} dropped
    </p>
    <p v-if="snapshot?.latest" class="text-xs text-muted-foreground">
      Latest observation {{ new Date(snapshot.latest).toLocaleString() }}
    </p>
    <p v-if="snapshot?.coverage?.minutes" class="text-xs text-muted-foreground">
      Recorder active in {{ snapshot.coverage.sampled.toLocaleString() }} of
      {{ snapshot.coverage.minutes.toLocaleString() }} minutes, including idle
      checks.
      <span v-if="snapshot.partial">Some data may be missing.</span>
    </p>
    <p v-else-if="snapshot?.partial" class="text-xs text-muted-foreground">
      Recording coverage unavailable.
    </p>
    <p v-if="!snapshot" class="text-sm text-muted-foreground">{{ message }}</p>
    <nav class="flex flex-wrap gap-3 text-sm" aria-label="Inspect diagnostics">
      <button
        v-for="item in panels"
        :key="item"
        type="button"
        :aria-expanded="panel === item"
        class="halo-focus text-accent"
        @click="toggle(item)"
      >
        {{ item }}
      </button>
    </nav>
  </section>
  <div v-if="panel" class="col-span-full min-w-0" style="height: 30rem">
    <AppActivityPanel
      v-if="panel === 'App activity'"
      :range="range"
      :activity="snapshot?.lifecycle"
      :host="snapshot?.host"
      :readings="windowHealth()"
      :partial="snapshot?.partial"
      :message="snapshot ? '' : message"
    />
    <LogsPanel
      v-else-if="panel === 'Logs'"
      :time-range="range"
      :selected-log-id="selectedLogId"
      @select-log="openLogDetail"
    />
    <TracesPanel v-else-if="panel === 'Traces'" :time-range="range" />
    <AgentsPanel
      v-else-if="panel === 'Specialists'"
      :agents="specialists ?? []"
      :message="
        pending
          ? 'Loading specialists…'
          : !specialists
            ? 'Specialists unavailable'
            : ''
      "
    />
    <MemoryMetricsPanel
      v-else-if="panel === 'Memory metrics'"
      :time-range="range"
    />
    <MemoryPanel v-else />
  </div>
  <LogDetailDrawer
    :open="Boolean(selectedLogId)"
    :log-id="selectedLogId"
    :window="selectedLogWindow"
    @close="selectedLogId = null"
  />
</template>
<script setup lang="ts">
import { computed, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { listSpecialists } from "@/api/client";
import type { HistoryWindow, Snapshot } from "@/api/diagnostics";
import type { MetricsTimeRangeValue } from "@/composables/observability/useTokenMetrics";
import LogDetailDrawer from "@/components/observability/LogDetailDrawer.vue";
import LogsPanel from "@/components/observability/LogsPanel.vue";
import TracesPanel from "@/components/observability/TracesPanel.vue";
import MemoryPanel from "@/components/observability/MemoryPanel.vue";
import MemoryMetricsPanel from "@/components/observability/MemoryMetricsPanel.vue";
import { windowHealth } from "@/lib/windowHealth";
import AppActivityPanel from "./AppActivityPanel.vue";
import AgentsPanel from "./AgentsPanel.vue";

defineProps<{ range: HistoryWindow; snapshot?: Snapshot; message: string }>();
const panels = [
  "Logs",
  "Traces",
  "App activity",
  "Specialists",
  "Memory metrics",
  "Memory sessions",
] as const;
type Panel = (typeof panels)[number];
const panel = ref<Panel | null>(null);
function toggle(value: Panel) {
  panel.value = panel.value === value ? null : value;
}
const selectedLogId = ref<string | null>(null);
const selectedLogWindow = ref<MetricsTimeRangeValue>("24h");
function openLogDetail(payload: { id: string; window: MetricsTimeRangeValue }) {
  selectedLogId.value = payload.id;
  selectedLogWindow.value = payload.window;
}
const { data: specialists, isPending: pending } = useQuery({
  queryKey: ["specialists"],
  queryFn: listSpecialists,
  enabled: computed(() => panel.value === "Specialists"),
  staleTime: 30000,
});
</script>
