<template>
  <section
    ref="root"
    data-panel="diagnostics"
    class="halo-surface flex flex-col gap-3"
  >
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
        :data-toggle="item"
        class="halo-focus text-accent"
        @click="toggle(item)"
      >
        {{ item }}
      </button>
    </nav>
    <!-- One root, so the Overview grid's layout rules reach this panel. -->
    <div v-if="panel" class="min-w-0" style="height: 30rem">
      <AppActivityPanel
        v-if="panel === 'App activity'"
        :range="range"
        :activity="snapshot?.lifecycle"
        :host="snapshot?.host"
        :readings="windowHealth()"
        :partial="snapshot?.partial"
        :message="snapshot ? '' : message"
      />
      <DiagnosticEvents
        v-else-if="panel === 'Logs' || panel === 'Traces'"
        :key="panel"
        :range="range"
        :mode="panel === 'Logs' ? 'logs' : 'calls'"
      />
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
  </section>
</template>
<script setup lang="ts">
import { computed, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { listSpecialists } from "@/api/client";
import type { HistoryWindow, Snapshot } from "@/api/diagnostics";
import MemoryPanel from "@/components/observability/MemoryPanel.vue";
import MemoryMetricsPanel from "@/components/observability/MemoryMetricsPanel.vue";
import { windowHealth } from "@/lib/windowHealth";
import AppActivityPanel from "./AppActivityPanel.vue";
import AgentsPanel from "./AgentsPanel.vue";
import DiagnosticEvents from "./DiagnosticEvents.vue";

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
const root = ref<HTMLElement>();
/** Opens one list from another panel and moves focus to its toggle. */
function show(value: Panel) {
  panel.value = value;
  root.value
    ?.querySelector<HTMLButtonElement>(`[data-toggle="${value}"]`)
    ?.focus();
}
defineExpose({ show });
const { data: specialists, isPending: pending } = useQuery({
  queryKey: ["specialists"],
  queryFn: listSpecialists,
  enabled: computed(() => panel.value === "Specialists"),
  staleTime: 30000,
});
</script>
