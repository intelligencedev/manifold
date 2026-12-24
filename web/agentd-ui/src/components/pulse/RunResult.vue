<script setup lang="ts">
import { useRouter } from "vue-router";
import { useChatStore } from "@/stores/chat";
import { computed, ref } from "vue";
import { useQuery } from "@tanstack/vue-query";
import { fetchDurableTask } from "@/api/durable";
import Pill from "@/components/ui/Pill.vue";
import RichMarkdown from "@/components/chat/RichMarkdown.vue";

const props = defineProps<{
  title: string;
  historical?: boolean;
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

const selectedRunProjectId = computed(() => {
  const project = selectedRun.value?.params?.project_id;
  return typeof project === "string" && project ? project : undefined;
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
const chat = useChatStore();
const router = useRouter();
const starting = ref(false);
const failed = ref(false);
async function discuss() {
  const run = selectedRun.value;
  if (!run || starting.value) return;
  const output = selectedRunError.value || selectedRunOutput.value;
  const draft = `Discuss the scheduled run “${props.title}”. Here is the result for reference:\n\n${output
    .split("\n")
    .map((line) => "> " + line)
    .join("\n")}`;
  starting.value = true;
  failed.value = false;
  try {
    const id = await chat.createSession(props.title);
    if (!id) throw new Error("Chat unavailable");
    const project = run.params?.project_id;
    if (typeof project === "string" && project)
      await chat.updateSessionProject(id, project);
    chat.runDiscussion = { id, draft };
    await router.push({ name: "chat", query: { session: id } });
  } catch {
    failed.value = true;
  } finally {
    starting.value = false;
  }
}
</script>
<template>
  <!-- results -->
  <section class="border-t border-border/30 pt-4">
    <div class="mb-2 flex items-center justify-between gap-2">
      <p
        class="text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
      >
        {{ historical ? "Run result" : "Latest result" }}
      </p>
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
        class="mb-2 rounded-md border border-danger/40 bg-danger/10 px-3 py-2 text-[11px] text-danger"
      >
        {{ selectedRunError }}
      </p>

      <button
        v-if="selectedRun && !active && (selectedRunOutput || selectedRunError)"
        class="mb-2 text-xs text-accent"
        :disabled="starting"
        @click="discuss"
      >
        Discuss in a new chat
      </button>
      <p v-if="failed" class="text-xs text-danger" role="alert">
        Could not open the discussion.
      </p>
      <div
        v-if="selectedRunOutput"
        class="max-h-[32rem] overflow-auto break-words rounded-md border border-border/40 bg-surface px-3 py-2 text-xs leading-relaxed text-foreground"
      >
        <RichMarkdown
          :source="selectedRunOutput"
          :project-id="selectedRunProjectId"
        />
      </div>
      <p
        v-else-if="!runLoading && !isError"
        class="text-[11px] text-faint-foreground"
      >
        No output recorded for this run.
      </p>
    </template>
  </section>
</template>
