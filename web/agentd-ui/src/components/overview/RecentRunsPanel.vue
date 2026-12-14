<template>
  <section class="halo-surface flex flex-col gap-2">
    <header class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="font-semibold">Recent runs</h2>
      <select
        ref="filter"
        v-model="outcome"
        aria-label="Filter recent runs"
        class="halo-focus rounded border border-border bg-surface px-2 py-1 text-xs"
      >
        <option value="">All outcomes</option>
        <option value="failed">Failed</option>
        <option value="timeout">Timed out</option>
        <option value="cancelled">Cancelled</option>
        <option value="success">Successful</option>
      </select>
      <div class="flex gap-4 text-xs">
        <button
          type="button"
          class="halo-focus text-accent disabled:text-muted-foreground"
          :disabled="!pages.length"
          @click="pages.pop()"
        >
          Previous
        </button>
        <button
          type="button"
          class="halo-focus text-accent disabled:text-muted-foreground"
          :disabled="!runs?.next"
          @click="advance"
        >
          Next
        </button>
      </div>
    </header>
    <p
      v-if="error || !runs?.events.length"
      class="text-sm text-muted-foreground"
      role="status"
    >
      {{
        error
          ? "Run history unavailable"
          : pending
            ? "Loading runs…"
            : "No matching runs recorded in this range."
      }}
    </p>
    <div v-else class="overflow-auto">
      <table class="w-full text-left text-xs tabular-nums">
        <caption class="sr-only">
          Completed runs. Select an end time to inspect a run.
        </caption>
        <thead class="text-muted-foreground">
          <tr>
            <th>Ended</th>
            <th>State</th>
            <th>Wall time</th>
            <th class="extra">Reason</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="run in runs.events"
            :key="run.event_id"
            class="border-t border-border"
          >
            <td>
              <button
                type="button"
                class="halo-focus text-left text-accent"
                @click="open(run)"
              >
                {{ new Date(run.time).toLocaleString() }}
              </button>
            </td>
            <td>{{ run.outcome || "—" }}</td>
            <td>{{ elapsed(run.duration_ms) }}</td>
            <td class="extra">{{ reason(run) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="runs?.partial" class="text-xs text-muted-foreground">
      Partial history · Detail is retained for up to seven days.
    </p>
    <dialog
      ref="dialog"
      class="ml-auto mr-0 h-full max-h-full w-full max-w-[540px] overflow-y-auto bg-surface p-5 text-foreground shadow-xl backdrop:bg-black/40"
      aria-labelledby="inspect-title"
      @close="selected = null"
    >
      <header class="flex items-center justify-between">
        <h2 id="inspect-title" class="text-lg font-semibold">Run details</h2>
        <button
          type="button"
          class="halo-focus rounded border border-border px-3 py-1"
          @click="dialog?.close()"
        >
          Close
        </button>
      </header>
      <RunInspector
        v-if="selected"
        :key="selected.event_id"
        :run="selected"
        :range="range"
      />
    </dialog>
  </section>
</template>

<script setup lang="ts">
import RunInspector from "./RunInspector.vue";
import { elapsed, reason } from "./runDisplay";
import { computed, ref, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import {
  fetchEvents,
  type HistoryWindow,
  type RunOutcome,
  type DiagnosticEvent,
} from "@/api/diagnostics";
const props = defineProps<{
  range: HistoryWindow;
  active: boolean;
  refresh: number;
}>();
const filter = ref<HTMLSelectElement>();
const outcome = ref<RunOutcome | "">("");
function filterBy(value: RunOutcome) {
  outcome.value = value;
  pages.value = [];
  filter.value?.focus();
}
defineExpose({ filterBy });
const pages = ref<string[]>([]);
const selected = ref<DiagnosticEvent | null>(null);
const dialog = ref<HTMLDialogElement>();
const cursor = computed(() => pages.value.at(-1));
const {
  data: runs,
  isPending: pending,
  isError: error,
  refetch,
} = useQuery({
  queryKey: computed(() => [
    "diagnostic-runs",
    props.range,
    outcome.value,
    cursor.value,
  ]),
  queryFn: ({ signal }) =>
    fetchEvents(
      props.range,
      {
        limit: 6,
        kind: "run.ended",
        outcome: outcome.value || undefined,
        cursor: cursor.value,
      },
      signal,
    ),
  enabled: computed(() => props.active && !selected.value),
  refetchOnWindowFocus: false,
  staleTime: 15000,
  retry: false,
});
function open(run: DiagnosticEvent) {
  selected.value = run;
  dialog.value?.showModal();
}
function advance() {
  if (runs.value?.next) pages.value.push(runs.value.next);
}
watch(
  [() => props.range, outcome],
  () => {
    pages.value = [];
    dialog.value?.close();
  },
  { flush: "sync" },
);
watch(
  () => props.refresh,
  () => {
    if (props.active && !cursor.value && !selected.value) void refetch();
  },
);
</script>
<style scoped>
th,
td {
  padding: 0.52rem 0.25rem;
  vertical-align: top;
}
@container (max-width:620px) {
  .extra {
    display: none;
  }
}
</style>
