<script setup lang="ts">
import { computed, ref } from "vue";
import { useInfiniteQuery } from "@tanstack/vue-query";
import { listDurableTasksPage } from "@/api/durable";
import type { PulseTask } from "@/api/pulse";
import RunResult from "./RunResult.vue";

const props = defineProps<{ tasks: PulseTask[]; selected: PulseTask | null }>();
const open = ref(false);
const expanded = ref(new Set<string>());
function toggleRun(event: Event, id: string) {
  if ((event.target as HTMLDetailsElement).open) expanded.value.add(id);
  else expanded.value.delete(id);
}
const {
  data,
  isPending,
  isError,
  refetch,
  hasNextPage,
  fetchNextPage,
  isFetching,
} = useInfiniteQuery({
  queryKey: ["pulse-history"],
  enabled: open,
  initialPageParam: 0,
  queryFn: ({ pageParam }) =>
    listDurableTasksPage({ name: "pulse.run", limit: 50, offset: pageParam }),
  getNextPageParam: (page) =>
    page.has_more ? page.offset + page.limit : undefined,
  refetchInterval: 10000,
});
const runs = computed(() => {
  const names = new Map(props.tasks.map((task) => [task.id, task.title]));
  const seen = new Set<string>();
  return (data.value?.pages ?? [])
    .flatMap((page) => page.tasks)
    .flatMap((run) => {
      const id = String(run.params?.task_id ?? "");
      if ((props.selected && id !== props.selected.id) || seen.has(run.id))
        return [];
      seen.add(run.id);
      return [{ run, title: names.get(id) ?? "Scheduled task" }];
    });
});
</script>

<template>
  <details
    class="mb-3 rounded-md border border-border p-3 text-xs"
    @toggle="open = ($event.target as HTMLDetailsElement).open"
  >
    <summary class="cursor-pointer font-semibold">
      {{
        selected ? "Run history for " + selected.title : "Scheduled run history"
      }}
    </summary>
    <div v-if="open" class="mt-3 space-y-2">
      <p v-if="isPending">Loading runs…</p>
      <p v-else-if="isError" role="alert">
        Could not load history.
        <button class="underline" @click="refetch()">Retry</button>
      </p>
      <p v-else-if="!runs.length">
        {{
          hasNextPage ? "No matching runs on these pages." : "No runs recorded."
        }}
      </p>
      <details
        v-for="{ run, title } in runs"
        :key="run.id"
        @toggle="toggleRun($event, run.id)"
        class="border-t border-border py-2"
      >
        <summary class="cursor-pointer">
          {{ title }} · {{ new Date(run.created_at).toLocaleString() }} ·
          {{ run.status }}
        </summary>
        <RunResult
          v-if="expanded.has(run.id)"
          :title="title"
          :selected-run-id="run.id"
          :active="['running', 'waiting', 'queued'].includes(run.status)"
          summary=""
          historical
        />
      </details>
      <button
        v-if="hasNextPage"
        class="text-accent"
        :disabled="isFetching"
        @click="fetchNextPage()"
      >
        Show older runs
      </button>
    </div>
  </details>
</template>
