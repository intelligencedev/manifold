<template>
  <section
    class="halo-surface flex h-full min-w-0 flex-col gap-3 p-4"
    :aria-label="title"
  >
    <header class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="font-semibold">{{ title }}</h2>
      <select
        v-if="mode === 'logs'"
        v-model="level"
        aria-label="Minimum severity"
        class="halo-focus rounded border border-border bg-surface px-2 py-1 text-xs"
      >
        <option value="">All levels</option>
        <option value="warn">Warnings and errors</option>
        <option value="error">Errors only</option>
      </select>
      <div class="flex gap-4 text-xs">
        <button
          type="button"
          class="halo-focus text-accent disabled:text-muted-foreground"
          :disabled="Boolean(cursors.length) || isFetching"
          @click="refetch()"
        >
          Refresh
        </button>
        <button
          type="button"
          class="halo-focus text-accent disabled:text-muted-foreground"
          :disabled="!cursors.length"
          @click="cursors.pop()"
        >
          Newer
        </button>
        <button
          type="button"
          class="halo-focus text-accent disabled:text-muted-foreground"
          :disabled="!data?.next"
          @click="data?.next && cursors.push(data.next)"
        >
          Older
        </button>
      </div>
    </header>
    <p v-if="mode === 'calls'" class="text-xs text-muted-foreground">
      Provider calls, newest first. Open one to see its run, spans and related
      log records.
    </p>
    <p v-if="isError" role="alert" class="text-sm">
      {{ title }} unavailable.
      <button type="button" class="halo-focus text-accent" @click="refetch()">
        Retry
      </button>
    </p>
    <p v-else-if="isPending" role="status" class="text-sm">Loading…</p>
    <p v-else-if="!data?.events.length" role="status" class="text-sm">
      {{
        mode === "calls"
          ? "No provider calls recorded in this range."
          : "No matching records in this range."
      }}
    </p>
    <div v-else class="min-h-0 flex-1 overflow-auto">
      <table class="w-full text-left text-xs tabular-nums">
        <caption class="sr-only">
          {{
            title
          }}, newest first. Page
          {{
            cursors.length + 1
          }}.
        </caption>
        <thead class="text-muted-foreground">
          <tr v-if="mode === 'calls'">
            <th>Time</th>
            <th>Provider</th>
            <th>Outcome</th>
            <th>Duration</th>
            <th>Tokens</th>
            <th class="extra">Cost</th>
          </tr>
          <tr v-else>
            <th>Time</th>
            <th>Level</th>
            <th>Event</th>
            <th class="extra">Reason</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="event in data.events"
            :key="event.event_id"
            class="border-t border-border"
          >
            <td>
              <button
                v-if="event.run_id"
                type="button"
                class="halo-focus text-left text-accent"
                :aria-label="'Open run for ' + describe(event)"
                @click="drawer?.open(event)"
              >
                {{ new Date(event.time).toLocaleString() }}
              </button>
              <template v-else>{{
                new Date(event.time).toLocaleString()
              }}</template>
            </td>
            <template v-if="mode === 'calls'">
              <td>
                {{ event.provider || "—"
                }}<span v-if="event.provider_try && event.provider_try > 1">
                  · try {{ event.provider_try }}</span
                >
              </td>
              <td>{{ event.outcome || "—" }}</td>
              <td>{{ elapsed(event.duration_ms) }}</td>
              <td>{{ tokens(event) }}</td>
              <td class="extra">{{ cost(event) }}</td>
            </template>
            <template v-else>
              <td>{{ event.level || "—" }}</td>
              <td>
                {{ event.message }}
                <span class="text-muted-foreground"
                  >· {{ event.component }}</span
                >
              </td>
              <td class="extra">{{ reason(event) }}</td>
            </template>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="data?.partial" class="text-xs text-muted-foreground">
      Partial history. Detail is kept for up to seven days, and some records may
      be missing.
    </p>
    <RunDrawer ref="drawer" :range="range" />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useQuery } from "@tanstack/vue-query";
import {
  fetchEvents,
  type DiagnosticEvent,
  type HistoryWindow,
  type Severity,
} from "@/api/diagnostics";
import RunDrawer from "./RunDrawer.vue";
import { cost, elapsed, reason } from "./runDisplay";

const props = defineProps<{ range: HistoryWindow; mode: "logs" | "calls" }>();
const title = computed(() => (props.mode === "calls" ? "Traces" : "Logs"));
const level = ref<Severity | "">("");
const cursors = ref<string[]>([]);
const drawer = ref<InstanceType<typeof RunDrawer>>();
// Pages are fixed once read. New records appear only on Refresh of the first
// page, so the list does not move while someone is reading it.
const { data, isError, isPending, isFetching, refetch } = useQuery({
  queryKey: computed(() => [
    "diagnostic-events",
    props.mode,
    props.range,
    level.value,
    cursors.value.at(-1),
  ]),
  queryFn: ({ signal }) =>
    fetchEvents(
      props.range,
      {
        limit: 25,
        cursor: cursors.value.at(-1),
        kind: props.mode === "calls" ? "provider.attempt.ended" : undefined,
        level: level.value || undefined,
      },
      signal,
    ),
  staleTime: Infinity,
  refetchOnWindowFocus: false,
  retry: false,
});
watch(
  [() => props.range, level],
  () => {
    cursors.value = [];
  },
  { flush: "sync" },
);
function tokens(event: DiagnosticEvent) {
  if (!event.usage_state || event.usage_state === "unavailable")
    return "Unavailable";
  const total = (event.input_tokens ?? 0) + (event.output_tokens ?? 0);
  return (
    total.toLocaleString() +
    (event.usage_state === "estimated" ? " estimated" : "")
  );
}
function describe(event: DiagnosticEvent) {
  return new Date(event.time).toLocaleString() + ", " + event.message;
}
</script>
<style scoped>
th,
td {
  padding: 0.45rem 0.25rem;
  vertical-align: top;
}
@container (max-width:620px) {
  .extra {
    display: none;
  }
}
</style>
