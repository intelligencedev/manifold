<script setup lang="ts">
import { computed } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { fetchDurableTask } from "@/api/durable";
import Pill from "@/components/ui/Pill.vue";

const props = defineProps<{
  selectedRunId: string;
  active: boolean;
  summary: string;
}>();
const {
  data: selectedRun,
  isFetching: runLoading,
  isError,
  refetch,
} = useQuery({
  queryKey: computed(() => ["pulse-run", props.selectedRunId] as const),
  queryFn: ({ queryKey }) => fetchDurableTask(queryKey[1]),
  enabled: computed(() => !!props.selectedRunId),
  refetchInterval: computed(() => (props.active ? 2000 : false)),
});
/** Full agent output for the selected run, falling back to the stored summary. */
const selectedRunOutput = computed(() => {
  const result = selectedRun.value?.result;
  if (result && typeof result === "object") {
    const summary = (result as Record<string, unknown>).summary;
    if (typeof summary === "string" && summary.trim()) return summary;
  }
  return props.summary;
});

const selectedRunError = computed(() => {
  const run = selectedRun.value;
  if (!run) return "";
  if (typeof run.error === "string" && run.error.trim()) return run.error;
  const failure = run.failure;
  if (typeof failure === "string" && failure.trim()) return failure;
  if (failure && typeof failure === "object") return JSON.stringify(failure);
  return "";
});
</script>
<template>
  <!-- results -->
  <section class="border-t border-border/30 pt-4">
    <div class="mb-2 flex items-center justify-between gap-2">
      <p
        class="text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
      >
        Latest result
      </p>
      <RouterLink
        :to="{ name: 'chat', query: { session: 'pulse' } }"
        class="text-[11px] font-semibold text-accent transition hover:text-accent/80"
      >
        Open Pulse Agent chat
      </RouterLink>
      <RouterLink
        v-if="selectedRunId"
        :to="{
          name: 'durable-task',
          params: { taskId: selectedRunId },
        }"
        class="text-[11px] font-semibold text-accent transition hover:text-accent/80"
      >
        Open run
      </RouterLink>
    </div>

    <p v-if="!selectedRunId" class="text-[11px] text-faint-foreground">
      This task has not run yet.
    </p>

    <template v-else>
      <p v-if="isError" role="alert" class="text-xs text-danger">
        Could not load the latest run.
        <button class="underline" type="button" @click="refetch()">
          Retry
        </button>
      </p>
      <div class="mb-2 flex flex-wrap items-center gap-1.5">
        <Pill
          v-if="selectedRun?.status"
          :tone="
            selectedRun.status === 'completed'
              ? 'success'
              : selectedRun.status === 'failed'
                ? 'danger'
                : 'info'
          "
          size="sm"
          >{{ selectedRun.status }}</Pill
        >
        <span v-if="runLoading" class="text-[11px] text-faint-foreground"
          >refreshing…</span
        >
      </div>

      <p
        v-if="selectedRunError"
        class="mb-2 rounded-md border border-danger/40 bg-danger/10 px-3 py-2 text-[11px] text-danger-foreground"
      >
        {{ selectedRunError }}
      </p>

      <pre
        v-if="selectedRunOutput"
        class="max-h-[28rem] overflow-auto whitespace-pre-wrap break-words rounded-md border border-border/40 bg-surface px-3 py-2 text-[11px] leading-relaxed text-subtle-foreground"
        >{{ selectedRunOutput }}</pre
      >
      <p
        v-else-if="!runLoading && !isError"
        class="text-[11px] text-faint-foreground"
      >
        No output recorded for this run.
      </p>
    </template>
  </section>
</template>
