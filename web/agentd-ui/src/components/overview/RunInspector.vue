<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { useRouter } from "vue-router";
import {
  fetchEvents,
  type DiagnosticEvent,
  type HistoryWindow,
} from "@/api/diagnostics";
import { cost, elapsed, estimateParts, reason } from "./runDisplay";

const props = defineProps<{
  run: DiagnosticEvent;
  range: HistoryWindow;
  /** Event ID of a provider call to show first, as opened from a list. */
  focus?: string;
}>();
const router = useRouter();
const cursors = ref<string[]>([]);
const cursor = computed(() => cursors.value.at(-1));
const span = ref("");
const { data, isError, isPending, refetch } = useQuery({
  queryKey: computed(() => [
    "diagnostic-run",
    props.range,
    props.run.run_id,
    cursor.value,
  ]),
  queryFn: ({ signal }) => {
    if (!props.run.run_id) throw new Error("Missing correlation");
    return fetchEvents(
      props.range,
      { run: props.run.run_id, cursor: cursor.value, limit: 100 },
      signal,
    );
  },
  enabled: computed(() => Boolean(props.run.run_id)),
  retry: false,
  refetchOnWindowFocus: false,
  staleTime: Infinity,
  gcTime: 0,
});
watch(
  cursor,
  () => {
    span.value = "";
  },
  { flush: "sync" },
);
const timeline = computed(() => data.value?.events.toReversed() ?? []);
// A run summary may be missing while the run is active or when it ended
// outside the selected range. Never present such a run as ended.
const ended = computed(() => props.run.event === "run.ended");
const focused = computed(() =>
  timeline.value.find((event) => event.event_id === props.focus),
);
watch(
  focused,
  (event) => {
    if (event?.span_id) span.value = event.span_id;
  },
  { flush: "sync" },
);
const spans = computed(() => {
  const index = new Map<string, number>();
  for (const event of timeline.value)
    if (event.span_id && !index.has(event.span_id))
      index.set(event.span_id, index.size + 1);
  return index;
});
const visible = computed(() =>
  timeline.value.filter((e) => !span.value || span.value === e.span_id),
);
const stateNames = new Map([
  ["queued", "Queued"],
  ["executing", "Worker started"],
  ["waiting_human", "Waiting for input"],
]);
// These are intervals between retained records, not a measure of how long
// the user spent reading a prompt. Do not interpolate across missing pages.
const intervals = computed(() => {
  const observed = new Map<string, number>();
  if (data.value?.partial) return observed;
  let prior: DiagnosticEvent | undefined;
  for (const event of timeline.value) {
    if (event.event !== "run.state.changed" && event.event !== "run.ended")
      continue;
    if (prior?.state === "waiting_human" || prior?.state === "queued") {
      const ms = Date.parse(event.time) - Date.parse(prior.time);
      if (ms >= 0 && prior.state !== event.state)
        observed.set(prior.event_id, ms);
    }
    prior = event;
  }
  return observed;
});

const destinations = new Map([
  ["open_model_settings", { label: "Review model settings", section: "llm" }],
  [
    "open_provider_settings",
    { label: "Review provider settings", section: "llm" },
  ],
  ["open_settings", { label: "Open settings", section: "general" }],
  ["open_storage_recovery", { label: "Check storage", section: "workspace" }],
  ["open_diagnostics", { label: "Open diagnostics", section: "diagnostics" }],
]);
const remedy = computed(() => {
  const action =
    props.run.recovery_action ||
    timeline.value.findLast((event) => event.recovery_action)?.recovery_action;
  return destinations.get(action ?? "");
});
function showSettings() {
  if (remedy.value)
    void router.push({
      name: "settings",
      query: { section: remedy.value.section },
    });
}

function bar(event: DiagnosticEvent) {
  const total = props.run.duration_ms;
  const length = event.duration_ms;
  if (!total || !length) return;
  const end = Date.parse(props.run.time);
  const left = Math.max(
    0,
    Math.min(100, 100 * (1 + (Date.parse(event.time) - end - length) / total)),
  );
  return {
    marginLeft: left + "%",
    width: Math.min(100 - left, (100 * length) / total) + "%",
  };
}
</script>

<template>
  <div class="space-y-4 text-sm">
    <div>
      <p v-if="!ended" class="mt-3 font-medium" role="status">
        Still running, or ended outside the selected range.
      </p>
      <p v-else class="mt-3 font-medium">
        {{ new Date(run.time).toLocaleString() }} · {{ run.outcome }} ·
        {{ elapsed(run.duration_ms) }}
      </p>
      <p v-if="run.error_code" class="text-warning">{{ reason(run) }}</p>
      <dl v-if="ended" class="mt-3 grid grid-cols-3 gap-2 tabular-nums">
        <div>
          <dt>Queue wait</dt>
          <dd>{{ elapsed(run.queue_wait_ms) }}</dd>
        </div>
        <div>
          <dt>Worker</dt>
          <dd>{{ elapsed(run.active_ms) }}</dd>
        </div>
        <div>
          <dt>Input wait</dt>
          <dd>{{ elapsed(run.human_wait_ms) }}</dd>
        </div>
      </dl>
      <p class="text-xs text-muted-foreground">
        <template v-if="run.resumed">
          Resumed run.
          <span v-if="run.interrupted_ms != null"
            >System sleep {{ elapsed(run.interrupted_ms) }}.</span
          >
        </template>
        A dash means the interval was not measured.
      </p>
    </div>
    <button
      v-if="remedy"
      class="halo-focus text-accent"
      type="button"
      data-testid="remedy"
      @click="showSettings"
    >
      {{ remedy.label }} →
    </button>
    <nav
      v-if="cursors.length || data?.next"
      aria-label="Event pages"
      class="flex justify-between gap-2"
    >
      <button
        type="button"
        class="halo-focus text-accent disabled:text-muted-foreground"
        data-testid="older-events"
        :disabled="!data?.next"
        @click="data?.next && cursors.push(data.next)"
      >
        Older events
      </button>
      <span role="status">Page {{ cursors.length + 1 }}</span>
      <button
        type="button"
        class="halo-focus text-accent disabled:text-muted-foreground"
        :disabled="!cursors.length"
        @click="cursors.pop()"
      >
        Newer events
      </button>
    </nav>
    <p v-if="!run.run_id" role="status">Run correlation unavailable.</p>
    <div v-else-if="isError" role="alert">
      Event details unavailable.
      <button
        class="halo-focus text-accent"
        data-testid="retry-events"
        type="button"
        @click="refetch()"
      >
        Retry
      </button>
    </div>
    <p v-else-if="isPending" role="status">Loading events…</p>
    <p v-else-if="!timeline.length" role="status">
      No events retained for this run.
    </p>
    <template v-else>
      <p v-if="data?.partial" class="text-xs text-warning">
        Partial history. Some events may be missing.
      </p>
      <label v-if="spans.size" class="flex items-center gap-3"
        >Inspect span
        <select
          class="halo-focus rounded border border-border bg-surface px-2 py-1"
          aria-label="Inspect span"
          v-model="span"
        >
          <option value="">All spans on this page</option>
          <option v-for="[id, n] in spans" :key="id" :value="id">
            Span {{ n }}
          </option>
        </select>
      </label>
      <p v-else class="text-xs text-muted-foreground">
        Trace links unavailable for this page.
      </p>
      <ol aria-label="Run events" class="space-y-4">
        <li
          v-for="event in visible"
          :key="event.event_id"
          class="border-l-2 pl-3"
          :class="event.event_id === focus ? 'border-accent' : 'border-border'"
          :aria-current="event.event_id === focus ? 'true' : undefined"
        >
          <div class="flex justify-between gap-2">
            <strong>{{
              stateNames.get(event.state ?? "") ?? event.message
            }}</strong>
            <span v-if="event.duration_ms != null" class="tabular-nums">{{
              elapsed(event.duration_ms)
            }}</span>
          </div>
          <div
            v-if="run.duration_ms && event.duration_ms"
            class="my-1 flex h-1 rounded bg-muted/30"
            aria-hidden="true"
          >
            <div class="rounded bg-accent" :style="bar(event)" />
          </div>
          <p v-if="intervals.has(event.event_id)">
            Until next state · {{ elapsed(intervals.get(event.event_id)) }}
          </p>
          <p class="text-xs text-muted-foreground">
            {{ new Date(event.time).toLocaleTimeString() }}
            <template v-if="event.span_id">
              · Span {{ spans.get(event.span_id) }}</template
            >
            <template v-if="event.parent_span_id">
              · Parent
              {{ spans.get(event.parent_span_id) ?? "outside page" }}</template
            >
            <template v-if="event.attempt">
              · Attempt {{ event.attempt }}</template
            >
          </p>
          <p>
            <template v-if="event.browser_driver">
              {{ event.browser_driver }} · {{ event.browser_action }}
              <span v-if="event.partial"> · Partial result</span>
              <span v-if="event.stale"> · Stale reference</span>
            </template>
            <template v-else>{{ event.provider || event.tool_class }}</template>
            <span v-if="event.provider_try">
              · Try {{ event.provider_try }}</span
            >
            {{ event.outcome }}
          </p>
          <p v-if="event.usage_state" class="text-xs">
            <template v-if="event.usage_state === 'unavailable'"
              >Usage unavailable</template
            >
            <template v-else>
              {{ event.usage_state }} · {{ event.input_tokens ?? 0 }} input ·
              {{ event.output_tokens ?? 0 }} output
              <span v-if="event.cached_tokens">
                · {{ event.cached_tokens }} cached within input</span
              >
              <span v-if="event.reasoning_tokens">
                · {{ event.reasoning_tokens }} reasoning within output</span
              >
            </template>
          </p>
          <p v-if="event.estimated_cost != null" class="text-xs">
            {{ cost(event) }} at the rates then in effect
          </p>
          <details
            v-if="event.event === 'provider.attempt.ended'"
            class="mt-1 text-xs"
            data-testid="request-estimate"
            :open="event.event_id === focus"
          >
            <summary class="halo-focus cursor-pointer text-accent">
              Estimated request make-up
            </summary>
            <p v-if="!event.request_estimates" class="mt-1">
              No estimate was recorded for this request.
            </p>
            <template v-else>
              <table class="mt-1 w-full text-left tabular-nums">
                <caption class="sr-only">
                  Estimated tokens by part of the request. Estimates are not
                  part of measured usage.
                </caption>
                <tbody>
                  <tr
                    v-for="part in estimateParts(event.request_estimates)"
                    :key="part.label"
                  >
                    <th scope="row" class="py-0.5 font-normal">
                      {{ part.label }}
                    </th>
                    <td class="text-right">
                      ~{{ part.tokens.toLocaleString() }} tokens
                    </td>
                  </tr>
                </tbody>
              </table>
              <p class="mt-1 text-muted-foreground">
                Compaction kept about
                {{
                  event.request_estimates.saved_tool_result_tokens.toLocaleString()
                }}
                tokens of tool results out of this request. Estimates are
                separate from measured usage and cost.
              </p>
            </template>
          </details>
          <p v-if="event.error_code" class="text-xs text-warning">
            {{ reason(event) }}
          </p>
          <details class="mt-1 text-xs" data-testid="log-entry">
            <summary class="halo-focus cursor-pointer text-accent">
              Log entry
            </summary>
            <p class="mt-1 break-words font-mono">
              {{ event.time }} {{ event.level }} {{ event.component }}
              {{ event.event }}
            </p>
            <p>{{ event.message }}</p>
          </details>
        </li>
      </ol>
    </template>
  </div>
</template>
