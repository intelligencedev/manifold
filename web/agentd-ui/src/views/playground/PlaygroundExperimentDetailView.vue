<template>
  <div
    v-if="experiment"
    class="native-view flex h-full min-h-0 flex-col gap-5 overflow-hidden"
  >
    <!-- Header / Summary -->
    <section class="space-y-2">
      <div class="workspace-toolbar">
        <div class="min-w-0 flex-1">
          <h1 class="text-xl font-semibold">{{ experiment.name }}</h1>
          <p class="text-sm text-subtle-foreground">
            Dataset: {{ experiment.datasetId }} · Variants:
            {{ experiment.variants.length }} · Runner:
            {{ runnerLabel(experiment.execution) }}
          </p>
        </div>
        <AppButton
          size="sm"
          :aria-expanded="runsOpen"
          @click="runsOpen = !runsOpen"
          >Variants and runs</AppButton
        >
        <RouterLink
          to="/playground/experiments"
          class="text-sm text-accent hover:underline"
          >Back to experiments</RouterLink
        >
      </div>
      <div class="text-sm text-subtle-foreground">
        Created {{ formatDate(experiment.createdAt) }}
      </div>
    </section>

    <!-- Two-column content area -->
    <div
      class="grid min-h-0 flex-1 gap-4"
      :class="
        runsOpen ? 'grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)]' : 'grid-cols-1'
      "
    >
      <!-- Left column: Variants + Runs list (scrollable) -->
      <div
        v-show="runsOpen"
        class="flex min-h-0 flex-col gap-6 overflow-hidden"
      >
        <!-- Variants -->
        <section class="space-y-3">
          <header class="flex items-center justify-between">
            <div class="flex items-center gap-3">
              <h2 class="text-lg font-semibold">Variants</h2>
              <span
                v-if="isRunStarting"
                class="inline-flex items-center gap-2 rounded-full border border-accent/40 bg-accent/12 px-2.5 py-1 text-xs font-medium text-foreground"
              >
                <span
                  class="h-2 w-2 animate-pulse rounded-full bg-accent"
                ></span>
                Starting run…
              </span>
              <span
                v-else-if="hasActiveRun"
                class="inline-flex items-center gap-2 rounded-full border border-warning/35 bg-warning/10 px-2.5 py-1 text-xs font-medium text-warning"
              >
                <span
                  class="h-2 w-2 animate-pulse rounded-full bg-warning"
                ></span>
                Run in progress
              </span>
            </div>
            <AppButton
              @click="startRun"
              variant="accent"
              size="sm"
              :loading="isRunStarting"
              :pressed="hasActiveRun"
            >
              {{
                isRunStarting
                  ? "Starting run"
                  : hasActiveRun
                    ? "Queue run"
                    : "Start run"
              }}
            </AppButton>
          </header>
          <div class="max-h-56 overflow-auto pr-1">
            <table class="w-full text-sm">
              <thead class="text-subtle-foreground">
                <tr>
                  <th class="text-left py-2">Variant</th>
                  <th class="text-left py-2">Prompt Version</th>
                  <th class="text-left py-2">Model</th>
                  <th class="text-left py-2">Runner</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="variant in experiment.variants"
                  :key="variant.id"
                  class="border-t border-border/60"
                >
                  <td class="py-2 font-medium">{{ variant.id }}</td>
                  <td class="py-2">{{ variant.promptVersionId }}</td>
                  <td class="py-2">{{ variant.model || "—" }}</td>
                  <td class="py-2">{{ runnerLabel(experiment.execution) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>

        <!-- Runs -->
        <section class="flex min-h-0 flex-col gap-3">
          <header class="flex items-center justify-between">
            <h2 class="text-lg font-semibold">Runs</h2>
            <AppButton @click="refreshRuns(experimentId)" size="sm">
              Refresh
            </AppButton>
          </header>
          <div class="flex-1 min-h-0 overflow-auto overscroll-contain pr-1">
            <table class="w-full text-sm">
              <thead class="text-subtle-foreground">
                <tr>
                  <th class="text-left py-2">Run</th>
                  <th class="text-left py-2">Status</th>
                  <th class="text-left py-2">Runner</th>
                  <th class="text-left py-2">Started</th>
                  <th class="text-left py-2">Completed</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="run in runs"
                  :key="run.id"
                  class="border-t border-border/60 cursor-pointer transition-colors"
                  :class="{
                    'bg-accent/10': run.id === selectedRunId,
                    'hover:bg-muted/60': run.id !== selectedRunId,
                  }"
                  @click="selectRun(run.id)"
                >
                  <td class="py-2 font-medium">{{ run.id }}</td>
                  <td class="py-2 capitalize">{{ run.status }}</td>
                  <td class="py-2">{{ runnerLabel(run.execution) }}</td>
                  <td class="py-2">{{ formatDate(run.startedAt) }}</td>
                  <td class="py-2">{{ formatDate(run.endedAt) }}</td>
                </tr>
                <tr v-if="loadingRuns">
                  <td
                    colspan="5"
                    class="py-3 text-center text-subtle-foreground"
                  >
                    Loading runs…
                  </td>
                </tr>
                <tr v-else-if="runs.length === 0">
                  <td
                    colspan="5"
                    class="py-3 text-center text-subtle-foreground"
                  >
                    No runs yet.
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>
      </div>

      <!-- Right column: Selected run details and results (scrollable) -->
      <div class="flex min-h-0 flex-col overflow-hidden">
        <section v-if="selectedRun" class="flex-1 min-h-0 flex flex-col gap-4">
          <header class="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 class="text-lg font-semibold">Run Details</h2>
              <p class="text-sm text-subtle-foreground">
                Run {{ selectedRun.id }} · Status {{ selectedRun.status }}
              </p>
            </div>
            <div class="flex items-center gap-2">
              <DropdownSelect
                v-model="exportFormat"
                aria-label="Export format"
                size="sm"
                :options="[
                  { id: 'json', label: 'JSON', value: 'json' },
                  { id: 'csv', label: 'CSV', value: 'csv' },
                ]"
              />
              <AppButton
                @click="exportSelectedRunResults"
                size="sm"
                :disabled="runResults.length === 0"
              >
                Export
              </AppButton>
              <AppButton
                @click="refreshSelectedRunResults"
                :loading="loadingSelectedRunResults"
                size="sm"
              >
                Refresh results
              </AppButton>
            </div>
          </header>
          <p v-if="exportError" class="text-sm text-danger">
            {{ exportError }}
          </p>

          <div class="grid grid-cols-2 gap-3 text-sm">
            <div>
              <p>
                <span class="text-subtle-foreground">Started:</span>
                {{ formatDate(selectedRun.startedAt) }}
              </p>
              <p>
                <span class="text-subtle-foreground">Completed:</span>
                {{ formatDate(selectedRun.endedAt) }}
              </p>
            </div>
            <div>
              <p>
                <span class="text-subtle-foreground">Error:</span>
                {{ selectedRun.error ?? "—" }}
              </p>
              <p>
                <span class="text-subtle-foreground">Plan shards:</span>
                {{ selectedRun.plan?.shards?.length ?? 0 }}
              </p>
            </div>
          </div>

          <div v-if="sortedMetrics.length" class="space-y-2">
            <h3 class="text-sm font-semibold text-subtle-foreground">
              Metrics
            </h3>
            <div class="flex flex-wrap gap-2">
              <span
                v-for="[name, value] in sortedMetrics"
                :key="name"
                class="rounded-full border border-border/70 px-3 py-1 text-xs"
              >
                {{ name }}: {{ value.toFixed(3) }}
              </span>
            </div>
          </div>

          <div class="flex min-h-0 flex-col">
            <h3 class="text-sm font-semibold text-subtle-foreground mb-2">
              <AppButton v-if="experiment.variants.length>1" size="xs" :pressed="comparing" @click="comparing=!comparing">{{comparing?'List results':'Compare variants'}}</AppButton>
              Results
            </h3>
            <p
              v-if="loadingSelectedRunResults"
              class="text-sm text-subtle-foreground"
            >
              Loading run results…
            </p>
            <p
              v-else-if="runResults.length === 0"
              class="text-sm text-subtle-foreground"
            >
              No results recorded for this run.
            </p>
            <VariantComparison v-else-if="comparing" :spec="experiment" :run="selectedRun" :results="runResults" />
            <div
              v-else
              class="flex-1 min-h-0 overflow-auto overscroll-contain space-y-4 pr-1"
            >
              <article
                v-for="result in runResults"
                :key="result.id"
                class="rounded-md border border-border/60 bg-muted/20 p-4 space-y-3"
              >
                <header
                  class="flex flex-wrap items-center justify-between gap-2 text-sm"
                >
                  <div class="font-medium">
                    Row {{ result.rowId }} · Variant {{ result.variantId }} ·
                    Model {{ result.model || "default" }}
                  </div>
                  <div class="text-subtle-foreground flex flex-wrap gap-3">
                    <span>Tokens: {{ result.tokens ?? "—" }}</span>
                    <span>Latency: {{ formatLatency(result.latency) }}</span>
                    <span>Provider: {{ result.providerName ?? "—" }}</span>
                    <span>Runner: {{ runnerLabel(result.execution) }}</span>
                  </div>
                </header>
                <p v-if="result.error" class="break-words text-xs text-danger">
                  Failed: {{ result.error }}
                </p>
                <div class="grid grid-cols-2 gap-3">
                  <div>
                    <div class="flex items-center justify-between">
                      <h4
                        class="text-xs font-semibold text-subtle-foreground uppercase tracking-wide"
                      >
                        Rendered Prompt
                      </h4>
                      <button
                        class="text-xs text-accent hover:underline disabled:opacity-50 disabled:cursor-not-allowed"
                        :disabled="!result.rendered"
                        @click="
                          openExpandedText('Rendered Prompt', result.rendered)
                        "
                      >
                        Expand
                      </button>
                    </div>
                    <pre
                      class="mt-1 max-h-64 overflow-auto rounded bg-background/60 p-3 text-xs whitespace-pre-wrap"
                      >{{ result.rendered || "—" }}</pre
                    >
                  </div>
                  <div>
                    <div class="flex items-center justify-between">
                      <h4
                        class="text-xs font-semibold text-subtle-foreground uppercase tracking-wide"
                      >
                        Output
                      </h4>
                      <button
                        class="text-xs text-accent hover:underline disabled:opacity-50 disabled:cursor-not-allowed"
                        :disabled="!result.output"
                        @click="openExpandedText('Output', result.output)"
                      >
                        Expand
                      </button>
                    </div>
                    <pre
                      class="mt-1 max-h-64 overflow-auto rounded bg-background/60 p-3 text-xs whitespace-pre-wrap"
                      >{{ result.output || "—" }}</pre
                    >
                  </div>
                </div>
                <div class="grid grid-cols-2 gap-3">
                  <div>
                    <h4
                      class="text-xs font-semibold text-subtle-foreground uppercase tracking-wide"
                    >
                      Expected
                    </h4>
                    <pre
                      class="mt-1 max-h-48 overflow-auto rounded bg-background/60 p-3 text-xs whitespace-pre-wrap"
                      >{{ asPrettyJSON(result.expected) }}</pre
                    >
                  </div>
                  <div
                    v-if="result.scores && Object.keys(result.scores).length"
                  >
                    <h4
                      class="text-xs font-semibold text-subtle-foreground uppercase tracking-wide"
                    >
                      Scores
                    </h4>
                    <ul class="mt-1 space-y-1 text-xs">
                      <li v-for="(score, name) in result.scores" :key="name">
                        {{ name }}:
                        {{
                          typeof score === "number" ? score.toFixed(3) : score
                        }}
                      </li>
                    </ul>
                    <p
                      v-if="result.reason"
                      class="mt-1 break-words text-xs text-subtle-foreground"
                    >
                      {{ result.reason }}
                    </p>
                  </div>
                  <div v-else>
                    <h4
                      class="text-xs font-semibold text-subtle-foreground uppercase tracking-wide"
                    >
                      Scores
                    </h4>
                    <p class="mt-1 break-words text-xs text-subtle-foreground">
                      {{ result.reason || "—" }}
                    </p>
                  </div>
                </div>
                <div
                  v-if="
                    result.artifacts && Object.keys(result.artifacts).length
                  "
                  class="text-xs"
                >
                  <h4
                    class="font-semibold text-subtle-foreground uppercase tracking-wide"
                  >
                    Artifacts
                  </h4>
                  <ul class="mt-1 space-y-1">
                    <li v-for="(path, name) in result.artifacts" :key="name">
                      {{ name }} → {{ path }}
                    </li>
                  </ul>
                </div>
              </article>
            </div>
          </div>
        </section>
        <section v-else class="text-sm text-subtle-foreground">
          Select a run to view details.
        </section>
      </div>
    </div>
  </div>
  <p v-else class="text-subtle-foreground text-sm">Loading experiment…</p>

  <!-- Expanded text modal -->
  <teleport to="body">
    <div
      v-if="expandedText !== null"
      class="fixed inset-0 z-50 flex items-center justify-center"
    >
      <div
        class="absolute inset-0 bg-black/50"
        @click="closeExpandedText"
      ></div>
      <div
        class="relative z-10 w-[min(95vw,1100px)] max-w-5xl h-[min(90vh,900px)] max-h-[90vh] rounded-lg border border-border/70 bg-surface p-4 flex flex-col gap-3"
        role="dialog"
        aria-modal="true"
      >
        <header class="flex items-center justify-between">
          <h3 class="text-lg font-semibold">{{ expandedTitle }}</h3>
          <AppButton @click="closeExpandedText" size="sm"> Close </AppButton>
        </header>
        <textarea
          readonly
          class="flex-1 w-full resize-none rounded bg-background/60 p-3 text-sm font-mono leading-relaxed whitespace-pre-wrap overflow-auto"
          :value="expandedText ?? ''"
        ></textarea>
      </div>
    </div>
  </teleport>
</template>

<script setup lang="ts">
import { RouterLink, useRoute, useRouter } from "vue-router";
import { onMounted, onBeforeUnmount, ref, watch, computed } from "vue";
import { usePlaygroundStore } from "@/stores/playground";
import type {
  ExecutionConfig,
  ExperimentSpec,
  Run,
  RunResult,
} from "@/api/playground";
import AppButton from "@/components/ui/AppButton.vue";
import DropdownSelect from "@/components/DropdownSelect.vue";
import { PlaygroundExports } from "@/lib/native";
import {
  buildRunExportReport,
  runExportFilename,
  serializeRunExportReport,
  type RunExportFormat,
} from "@/lib/playgroundRunExport";

import VariantComparison from "@/components/VariantComparison.vue";
const comparing = ref(false);
const runsOpen = ref(true);
const route = useRoute();
const router = useRouter();
const store = usePlaygroundStore();
const experimentId = ref(route.params.experimentId as string);
const experiment = ref<ExperimentSpec | null>(null);
// Read through to the store so that polled updates reach the page.
const runs = computed(() => store.runsByExperiment[experimentId.value] ?? []);
const loadingRuns = ref(false);
const selectedRunId = ref<string | null>(null);
const exportFormat = ref<RunExportFormat>("json");
const exportError = ref("");

const selectedRun = computed<Run | null>(() => {
  if (!selectedRunId.value) return null;
  return runs.value.find((run) => run.id === selectedRunId.value) ?? null;
});

const runResults = computed<RunResult[]>(() => {
  if (!selectedRunId.value) return [];
  return store.runResultsByRun[selectedRunId.value] ?? [];
});

const loadingSelectedRunResults = computed(() => {
  if (!selectedRunId.value) return false;
  return store.runResultsLoading[selectedRunId.value] ?? false;
});

const isRunStarting = computed(
  () => store.runStarting[experimentId.value] ?? false,
);

const hasActiveRun = computed(() =>
  store.isExperimentRunning(experimentId.value),
);

const sortedMetrics = computed(() => {
  if (!selectedRun.value?.metrics) return [] as Array<[string, number]>;
  return Object.entries(selectedRun.value.metrics).sort(([a], [b]) =>
    a.localeCompare(b),
  );
});

// Expanded text modal state
const expandedText = ref<string | null>(null);
const expandedTitle = ref<string>("");

function openExpandedText(title: string, text?: string) {
  expandedTitle.value = title;
  expandedText.value = text ?? "";
}

function closeExpandedText() {
  expandedText.value = null;
}

async function refreshRuns(id: string) {
  loadingRuns.value = true;
  await store.refreshExperimentRuns(id);
  loadingRuns.value = false;
  ensureRunSelection();
}

onMounted(async () => {
  const ok = await loadExperiment(experimentId.value);
  if (ok) {
    await refreshRuns(experimentId.value);
  }
});

onBeforeUnmount(() => {
  store.clearRunPolling(experimentId.value);
});

watch(
  () => route.params.experimentId,
  async (next) => {
    if (typeof next !== "string") return;
    experimentId.value = next;
    selectedRunId.value = null;
    const ok = await loadExperiment(next);
    if (ok) {
      await refreshRuns(next);
    }
  },
);

async function startRun() {
  await store.triggerRun(experimentId.value);
  await refreshRuns(experimentId.value);
}

function formatDate(value?: string) {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  // An unfinished run has the server's zero time, in year 1.
  return date.getUTCFullYear() <= 1 ? "—" : date.toLocaleString();
}

async function loadExperiment(id: string) {
  experiment.value = await store.ensureExperiment(id);
  if (!experiment.value) {
    await router.replace("/playground/experiments");
    return false;
  }
  return true;
}

function ensureRunSelection() {
  const currentRuns = runs.value;
  if (
    selectedRunId.value &&
    currentRuns.some((run) => run.id === selectedRunId.value)
  ) {
    return;
  }
  const next = currentRuns[0];
  if (next) {
    void selectRun(next.id);
  } else {
    selectedRunId.value = null;
  }
}

async function selectRun(runId: string) {
  if (selectedRunId.value === runId) {
    if (!store.runResultsByRun[runId]) {
      await store.ensureRunResults(runId);
    }
    return;
  }
  selectedRunId.value = runId;
  try {
    await store.ensureRunResults(runId);
  } catch (err) {
    console.error("Failed to load run results", err);
  }
}

async function refreshSelectedRunResults() {
  if (!selectedRunId.value) return;
  try {
    await store.refreshRunResults(selectedRunId.value);
  } catch (err) {
    console.error("Failed to refresh run results", err);
  }
}

async function exportSelectedRunResults() {
  exportError.value = "";
  if (!selectedRun.value) {
    return;
  }
  if (runResults.value.length === 0) {
    exportError.value = "No run results are available to export.";
    return;
  }
  const report = buildRunExportReport(
    experiment.value,
    selectedRun.value,
    runResults.value,
  );
  const content = serializeRunExportReport(report, exportFormat.value);
  try {
    await PlaygroundExports.Save(
      runExportFilename(
        experiment.value,
        selectedRun.value,
        exportFormat.value,
      ),
      content,
    );
  } catch {
    exportError.value =
      "Could not export results. Choose a new file in the selected format (up to 32 MiB).";
  }
}

function formatLatency(latency?: number) {
  if (!latency || Number.isNaN(latency)) {
    return "—";
  }
  const ms = latency / 1_000_000;
  if (ms < 1) {
    return `${latency}ns`;
  }
  return `${ms.toFixed(ms < 100 ? 2 : 0)} ms`;
}

function asPrettyJSON(value: unknown) {
  if (value == null) return "—";
  if (typeof value === "string") return value;
  try {
    return JSON.stringify(value, null, 2);
  } catch (err) {
    return String(value);
  }
}

function runnerLabel(execution?: ExecutionConfig) {
  const name = execution?.agentName?.trim();
  return name ? `Agent: ${name}` : "Direct LLM";
}

watch(runs, ensureRunSelection, { immediate: true });
</script>
