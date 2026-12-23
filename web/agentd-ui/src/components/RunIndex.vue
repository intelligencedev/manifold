<script setup lang="ts">
import { computed, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { getRun, listRuns, type Run } from "@/api/runs";
import AppButton from "@/components/ui/AppButton.vue";
const props = defineProps<{ initial: string }>();
const selected = ref(props.initial);
const origin = ref<Run["origin"]>();
const state = ref<Run["state"]>();
const limit = ref(50);
const search = ref("");
const page = useQuery({
  queryKey: computed(() => [
    "run-index",
    origin.value,
    state.value,
    limit.value,
  ]),
  queryFn: () =>
    listRuns({ origin: origin.value, state: state.value, limit: limit.value }),
  refetchInterval: 15000,
});
const runs = computed(() =>
  (page.data.value?.runs ?? []).filter((run) =>
    [run.id, run.title, run.detail, ...(run.trace.lanes ?? [])]
      .join(" ")
      .toLowerCase()
      .includes(search.value.trim().toLowerCase()),
  ),
);
const { data: run, isError } = useQuery({
  queryKey: computed(() => ["run-detail", selected.value] as const),
  queryFn: ({ queryKey }) => getRun(queryKey[1]),
  enabled: computed(() => !!selected.value),
  refetchInterval: (q) => (q.state.data?.endedAt ? false : 5000),
});
</script>
<template>
  <section class="min-h-0 flex-1 overflow-auto text-sm">
    <div class="mb-3 flex flex-wrap gap-2">
      <input
        v-model="search"
        class="rounded border border-border bg-surface px-2"
        placeholder="Search loaded runs"
        aria-label="Search loaded runs"
      />
      <select
        v-model="origin"
        aria-label="Origin"
        class="rounded bg-surface p-2"
      >
        <option :value="undefined">All origins</option>
        <option
          v-for="o in ['agent', 'chat', 'schedule', 'flow', 'experiment']"
          :key="o"
        >
          {{ o }}
        </option>
      </select>
      <select
        v-model="state"
        aria-label="Run state"
        class="rounded bg-surface p-2"
      >
        <option :value="undefined">All states</option>
        <option
          v-for="s in [
            'queued',
            'running',
            'waiting',
            'done',
            'stopped',
            'failed',
          ]"
          :key="s"
        >
          {{ s }}
        </option>
      </select>
      <AppButton size="sm" @click="page.refetch()">Refresh</AppButton>
    </div>
    <article
      v-if="selected"
      class="mb-4 space-y-2 rounded border border-border p-3"
    >
      <AppButton class="float-right" size="xs" @click="selected = ''"
        >Close details</AppButton
      >
      <p v-if="isError" role="alert">Run unavailable.</p>
      <template v-else-if="run">
        <strong>{{ run.title }}</strong> · {{ run.state }}
        <RouterLink
          v-if="run.sessionId"
          class="ml-2 text-accent"
          :to="{ name: 'chat', query: { session: run.sessionId } }"
          >Open chat</RouterLink
        >
        <RouterLink
          v-if="run.experimentId"
          class="ml-2 text-accent"
          :to="{
            name: 'playground-experiment-detail',
            params: { experimentId: run.experimentId },
          }"
          >Experiment</RouterLink
        >
        <RouterLink
          v-else
          class="ml-2 text-accent"
          :to="{ name: 'durable-task', params: { taskId: run.id } }"
          >Task details</RouterLink
        >
        <p class="max-h-56 overflow-auto whitespace-pre-wrap break-words">
          {{ run.detail }}
        </p>
        <div v-for="(span, i) in run.trace.spans" :key="i" class="text-xs">
          {{ run.trace.lanes[span.lane] }} · {{ span.start.toFixed(1) }}–{{
            span.end.toFixed(1)
          }}
          s {{ span.wait ? " · waiting" : "" }} {{ span.model }}
          <div class="my-1 h-1 rounded bg-surface-muted">
            <div
              class="h-full rounded bg-accent"
              :style="{
                marginLeft: (100 * span.start) / (run.trace.length || 1) + '%',
                width:
                  (100 * (span.end - span.start)) / (run.trace.length || 1) +
                  '%',
              }"
            />
          </div>
          <p
            v-for="(step, j) in span.steps"
            :key="j"
            :class="{ 'text-danger': step.failed }"
          >
            {{ step.tool }} · {{ step.title }} · {{ step.seconds.toFixed(2) }} s
          </p>
          <p v-if="span.error" class="text-danger">{{ span.error }}</p>
        </div>
      </template>
      <p v-else>Loading run…</p>
    </article>
    <p v-if="page.isError.value" role="alert">Could not load runs.</p>
    <p v-else-if="!runs.length">
      {{ page.isPending.value ? "Loading runs…" : "No matching runs." }}
    </p>
    <button
      v-for="item in runs"
      :key="item.id"
      class="flex w-full items-center gap-3 border-b border-border p-2 text-left hover:bg-surface-muted"
      @click="selected = item.id"
    >
      <span class="w-24">{{ item.origin }}</span
      ><span class="flex-1 truncate">{{ item.title }}</span
      ><span>{{ item.state }}</span
      ><time class="text-xs text-muted-foreground">{{
        new Date(item.startedAt).toLocaleString()
      }}</time>
    </button>
    <AppButton
      v-if="page.data.value?.hasMore && limit < 1000"
      size="sm"
      @click="limit += 50"
      >Show older runs</AppButton
    >
  </section>
</template>
