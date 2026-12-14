<template>
  <section class="halo-surface flex flex-col gap-2">
    <header class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="font-semibold">Recent runs</h2>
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
            : "No recent runs recorded in this range."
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
            <td>{{ elapsed(run) }}</td>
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
      <template v-if="selected">
        <p class="my-3 text-sm">
          {{ new Date(selected.time).toLocaleString() }} ·
          {{ selected.outcome }} · {{ elapsed(selected) }}
        </p>
        <p v-if="selected.error_code" class="text-sm text-warning">
          {{ reason(selected) }}
        </p>
        <p
          v-if="detailError || !detail?.events.length"
          class="text-sm text-muted-foreground"
        >
          {{ detailPending ? "Loading events…" : "Event details unavailable." }}
        </p>
        <ol v-else class="mt-4 space-y-3">
          <li
            v-for="event in timeline"
            :key="event.event_id"
            class="border-l-2 border-border pl-3 text-sm"
          >
            <div class="flex justify-between gap-2">
              <strong>{{ event.message }}</strong
              ><span class="tabular-nums">{{ elapsed(event) }}</span>
            </div>
            <div
              v-if="event.duration_ms != null"
              class="my-1 flex h-1 rounded bg-muted/30"
              aria-hidden="true"
            >
              <div class="rounded bg-accent" :style="bar(event)" />
            </div>
            <p class="text-xs text-muted-foreground">
              {{ new Date(event.time).toLocaleTimeString() }} ·
              <template v-if="event.browser_driver">
                {{ event.browser_driver }} · {{ event.browser_action }}
                <span v-if="event.partial"> · Partial result</span>
                <span v-if="event.stale"> · Stale reference</span>
              </template>
              <template v-else>{{
                event.provider || event.tool_class || event.event
              }}</template>
              <span v-if="event.provider_try">
                · Try {{ event.provider_try }}</span
              >
              {{ event.outcome }}
            </p>
            <p v-if="event.usage_state" class="text-xs">
              {{
                event.usage_state === "unavailable"
                  ? "Usage unavailable"
                  : event.usage_state +
                    " · " +
                    (event.input_tokens ?? 0) +
                    " input · " +
                    (event.output_tokens ?? 0) +
                    " output"
              }}
            </p>
            <p v-if="event.error_code" class="text-xs text-warning">
              {{ reason(event) }}
            </p>
          </li>
        </ol>
        <p v-if="detail?.next" class="mt-3 text-xs">
          Showing the latest 100 events.
        </p>
        <p
          v-if="detail && !detail.events.some((e) => e.span_id)"
          class="mt-3 text-xs"
        >
          Trace links unavailable for this run.
        </p>
      </template>
    </dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import {
  fetchEvents,
  type HistoryWindow,
  type DiagnosticEvent,
} from "@/api/diagnostics";
const props = defineProps<{
  range: HistoryWindow;
  active: boolean;
  refresh: number;
}>();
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
  queryKey: computed(() => ["diagnostic-runs", props.range, cursor.value]),
  queryFn: ({ signal }) =>
    fetchEvents(
      props.range,
      { limit: 6, kind: "run.ended", cursor: cursor.value },
      signal,
    ),
  enabled: computed(() => props.active),
  staleTime: 15000,
  retry: false,
});
const {
  data: detail,
  isPending: detailPending,
  isError: detailError,
} = useQuery({
  queryKey: computed(() => [
    "diagnostic-run",
    props.range,
    selected.value?.run_id,
  ]),
  queryFn: ({ signal }) =>
    fetchEvents(
      props.range,
      { limit: 100, run: selected.value?.run_id },
      signal,
    ),
  enabled: computed(() => !!selected.value?.run_id),
  retry: false,
});
const timeline = computed(() => detail.value?.events.toReversed() ?? []);
function open(run: DiagnosticEvent) {
  selected.value = run;
  dialog.value?.showModal();
}
function advance() {
  if (runs.value?.next) pages.value.push(runs.value.next);
}
function reason(event: DiagnosticEvent) {
  return event.error_code?.replaceAll("_", " ") ?? "—";
}
function elapsed(event: DiagnosticEvent) {
  return event.duration_ms == null
    ? "—"
    : (event.duration_ms / 1000).toFixed(2) + " s";
}
function bar(event: DiagnosticEvent) {
  const duration = Math.max(1, selected.value?.duration_ms ?? 1);
  const end = Date.parse(selected.value?.time ?? event.time);
  const left = Math.max(
    0,
    Math.min(
      100,
      100 *
        (1 +
          (Date.parse(event.time) - end - (event.duration_ms ?? 0)) / duration),
    ),
  );
  return {
    marginLeft: left + "%",
    width:
      Math.min(100 - left, (100 * (event.duration_ms ?? 0)) / duration) + "%",
  };
}
watch(
  () => props.range,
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
