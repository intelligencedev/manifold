<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from "vue";
import { useQuery, useMutation, useQueryClient } from "@tanstack/vue-query";
import DropdownSelect from "@/components/DropdownSelect.vue";
import GlassCard from "@/components/ui/GlassCard.vue";
import Pill from "@/components/ui/Pill.vue";
import type { DropdownOption } from "@/types/dropdown";
import {
  listPulseTasks,
  createPulseTask,
  updatePulseTask,
  deletePulseTask,
  setPulseTaskEnabled,
  runPulseTaskNow,
  type PulseTask,
  type PulseTaskUpsertInput,
  type PulseTaskPatchInput,
} from "@/api/pulse";
import { fetchDurableTask } from "@/api/durable";
import { isDesktop, onNativeEvent } from "@/lib/native";
import { confirmDialog } from "@/composables/dialogs";

const qc = useQueryClient();

type PulseTaskRunStatus = NonNullable<PulseTask["activeRunStatus"]>;

const ACTIVE_PULSE_RUN_STATUSES = new Set<PulseTaskRunStatus>([
  "queued",
  "running",
  "waiting",
]);

const fastTaskPolling = ref(false);

// The API only reports activeRunId while the durable run is genuinely in
// flight, so any active run — manual or scheduled — means the task is running.
function isPulseRunActive(task: PulseTask) {
  if (!task.activeRunId) return false;
  if (!task.activeRunStatus) return true;
  return ACTIVE_PULSE_RUN_STATUSES.has(task.activeRunStatus);
}

function taskStateLabel(task: PulseTask) {
  if (isPulseRunActive(task)) return task.activeRunStatus || "queued";
  // Disabled outranks every schedule state: a paused task is never due and
  // will not run, so surfacing anything else here would be a lie.
  if (!task.enabled) return "disabled";
  if (task.reviewRunId) return "review needed";
  if (task.due) return "due";
  if (task.lastRunStatus) return task.lastRunStatus;
  return "waiting";
}

// ── live elapsed time for in-flight runs ───────────────────────────────────
const nowMs = ref(Date.now());
let elapsedTimer: ReturnType<typeof setInterval> | null = null;

function stopElapsedTimer() {
  if (elapsedTimer) {
    clearInterval(elapsedTimer);
    elapsedTimer = null;
  }
}

// only tick while something is actually running
watch(fastTaskPolling, (active) => {
  if (!active) {
    stopElapsedTimer();
    return;
  }
  nowMs.value = Date.now();
  if (!elapsedTimer) {
    elapsedTimer = setInterval(() => {
      nowMs.value = Date.now();
    }, 1000);
  }
});

onUnmounted(stopElapsedTimer);

function runElapsedLabel(task: PulseTask) {
  if (!isPulseRunActive(task) || !task.activeRunQueuedAt) return "";
  const startedAt = Date.parse(task.activeRunQueuedAt);
  if (Number.isNaN(startedAt)) return "";
  const seconds = Math.max(0, Math.round((nowMs.value - startedAt) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

function taskStateTone(
  task: PulseTask,
): "accent" | "neutral" | "success" | "danger" | "warning" | "info" {
  const state = taskStateLabel(task);
  if (state === "running") return "accent";
  if (state === "queued" || state === "waiting") return "info";
  if (state === "due") return "warning";
  if (state === "completed") return "success";
  if (state === "failed") return "danger";
  // "disabled" reads as neutral-but-deliberate rather than blending into the
  // other resting states.
  if (state === "disabled") return "warning";
  return "neutral";
}

function taskRunButtonLabel(task: PulseTask) {
  if (isPulseRunActive(task)) {
    if (task.activeRunStatus === "running") return "Running…";
    if (task.activeRunStatus === "waiting") return "Waiting…";
    return "Queued…";
  }
  if (runPending.value.has(task.id)) return "Starting…";
  return task.reviewRunId ? "Review run" : "Run now";
}

function taskDurableRunId(task: PulseTask) {
  return task.activeRunId || task.lastRunId || "";
}

const { data: tasks, isPending: tasksLoading } = useQuery({
  queryKey: ["pulse-tasks"],
  queryFn: listPulseTasks,
  refetchInterval: computed(() => (fastTaskPolling.value ? 2_000 : 10_000)),
});

watch(
  tasks,
  (list) => {
    fastTaskPolling.value = !!list?.some(isPulseRunActive);
  },
  { immediate: true },
);

// ── selection + detail pane ────────────────────────────────────────────────
const selectedTaskId = ref<string | null>(null);

const selectedTask = computed(
  () => tasks.value?.find((task) => task.id === selectedTaskId.value) ?? null,
);

// Drop the selection if the task disappears (deleted elsewhere or by us).
watch(tasks, (list) => {
  if (!selectedTaskId.value) return;
  if (!list?.some((task) => task.id === selectedTaskId.value)) {
    closeDetail();
  }
});

function selectTask(task: PulseTask) {
  selectedTaskId.value = task.id;
  startEditTask(task);
}

function closeDetail() {
  selectedTaskId.value = null;
  cancelEdit();
}

// The durable run behind the selected task carries the full output; the task
// list only carries the summary text.
const selectedRunId = computed(() =>
  selectedTask.value ? taskDurableRunId(selectedTask.value) : "",
);

const { data: selectedRun, isFetching: runLoading } = useQuery({
  queryKey: computed(() => ["pulse-run", selectedRunId.value]),
  queryFn: () => fetchDurableTask(selectedRunId.value),
  enabled: computed(() => !!selectedRunId.value),
  // Follow an in-flight run to completion without hammering the API at rest.
  refetchInterval: computed(() =>
    selectedTask.value && isPulseRunActive(selectedTask.value) ? 2_000 : false,
  ),
});

/** Full agent output for the selected run, falling back to the stored summary. */
const selectedRunOutput = computed(() => {
  const result = selectedRun.value?.result;
  if (result && typeof result === "object") {
    const summary = (result as Record<string, unknown>).summary;
    if (typeof summary === "string" && summary.trim()) return summary;
  }
  return selectedTask.value?.lastResultSummary ?? "";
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

// task form state
const showNewTask = ref(false);

const blankDraft = (): PulseTaskUpsertInput => ({
  title: "",
  prompt: "",
  scheduleType: "interval",
  intervalSeconds: 3600,
  specificTime: "09:00",
  specificAt: defaultSpecificAt(),
  enabled: true,
});

const draft = ref<PulseTaskUpsertInput>(blankDraft());
const editDraft = ref<PulseTaskPatchInput>({});

function startEditTask(task: PulseTask) {
  editDraft.value = {
    title: task.title,
    prompt: task.prompt,
    scheduleType: task.scheduleType || "interval",
    intervalSeconds: task.intervalSeconds,
    specificTime: task.specificTime || "09:00",
    specificAt: task.specificAt
      ? toLocalDatetimeInput(task.specificAt)
      : defaultSpecificAt(),
    routeTarget: task.routeTarget,
    enabled: task.enabled,
  };
}
function cancelEdit() {
  editDraft.value = {};
}

function invalidateTasks() {
  qc.invalidateQueries({ queryKey: ["pulse-tasks"] });
}

// Per-task pending ids so acting on one card never disables the others.
const runPending = ref(new Set<string>());
const togglePending = ref(new Set<string>());
const deletePending = ref(new Set<string>());

// Paint the server's updated task immediately so the card flips to its running
// state on click instead of waiting for the next poll.
function writeTaskToCache(task: PulseTask) {
  qc.setQueryData<PulseTask[]>(
    ["pulse-tasks"],
    (current) =>
      current?.map((existing) =>
        existing.id === task.id ? task : existing,
      ) ?? [task],
  );
}

const createMutation = useMutation({
  mutationFn: () =>
    createPulseTask(taskPayload(draft.value) as PulseTaskUpsertInput),
  onSuccess: () => {
    showNewTask.value = false;
    draft.value = blankDraft();
    invalidateTasks();
  },
});

const patchMutation = useMutation({
  mutationFn: ({ id, patch }: { id: string; patch: PulseTaskPatchInput }) =>
    updatePulseTask(id, patch),
  // The detail pane stays open on the saved task, so the draft is kept and
  // only refreshed from the server copy.
  onSuccess: async (task) => {
    await qc.cancelQueries({ queryKey: ["pulse-tasks"] });
    writeTaskToCache(task);
    startEditTask(task);
  },
});

const deleteMutation = useMutation({
  mutationFn: (id: string) => {
    deletePending.value.add(id);
    return deletePulseTask(id);
  },
  onSettled: (_data, _error, id) => {
    deletePending.value.delete(id);
    invalidateTasks();
  },
});

const enableMutation = useMutation({
  mutationFn: (id: string) => {
    togglePending.value.add(id);
    return setPulseTaskEnabled(id, true);
  },
  onSuccess: writeTaskToCache,
  onSettled: (_data, _error, id) => {
    togglePending.value.delete(id);
    invalidateTasks();
  },
});

const disableMutation = useMutation({
  mutationFn: (id: string) => {
    togglePending.value.add(id);
    return setPulseTaskEnabled(id, false);
  },
  onSuccess: writeTaskToCache,
  onSettled: (_data, _error, id) => {
    togglePending.value.delete(id);
    invalidateTasks();
  },
});

if (isDesktop()) {
  onUnmounted(
    onNativeEvent("manifold:window-visible", (visible) => {
      if (visible === true) invalidateTasks();
    }),
  );
}

async function startRun(task: PulseTask) {
  if (
    task.reviewRunId &&
    !(await confirmDialog(
      "The previous run stopped before Manifold could confirm the result. Check for changes it may have made. Running again could repeat those changes.",
      {
        title: "Review interrupted run",
        confirmLabel: "Run again",
        destructive: true,
      },
    ))
  )
    return;
  runMutation.mutate(task);
}

const runMutation = useMutation({
  mutationFn: ({ id, reviewRunId }: PulseTask) => {
    runPending.value.add(id);
    return reviewRunId ? runPulseTaskNow(id, reviewRunId) : runPulseTaskNow(id);
  },
  onError: () => {
    mutErr.value =
      "Could not start the task. Check its latest state and try again.";
  },
  onSuccess: (task) => {
    writeTaskToCache(task);
    // poll fast right away so the card tracks queued → running → done
    fastTaskPolling.value = true;
  },
  onSettled: (_data, _error, { id }) => {
    runPending.value.delete(id);
    invalidateTasks();
  },
});

// interval helpers
const INTERVAL_PRESETS = [
  { label: "1 min", value: 60 },
  { label: "5 min", value: 300 },
  { label: "15 min", value: 900 },
  { label: "30 min", value: 1800 },
  { label: "1 hr", value: 3600 },
  { label: "6 hr", value: 21600 },
  { label: "24 hr", value: 86400 },
];

const scheduleTypeOptions: DropdownOption[] = [
  { id: "interval", label: "Interval", value: "interval" },
  { id: "daily_time", label: "Daily at time", value: "daily_time" },
  { id: "once_at", label: "Once at date/time", value: "once_at" },
];

const intervalPresetOptions: DropdownOption[] = INTERVAL_PRESETS.map(
  (preset) => ({
    id: preset.value,
    label: preset.label,
    value: preset.value,
  }),
);

function humanInterval(seconds: number) {
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) return `${Math.round(seconds / 60)}m`;
  if (seconds < 86400) return `${Math.round(seconds / 3600)}h`;
  return `${Math.round(seconds / 86400)}d`;
}

function toLocalDatetimeInput(iso: string) {
  const date = new Date(iso);
  const offsetMs = date.getTimezoneOffset() * 60_000;
  return new Date(date.getTime() - offsetMs).toISOString().slice(0, 16);
}

function defaultSpecificAt() {
  return toLocalDatetimeInput(new Date(Date.now() + 60 * 60_000).toISOString());
}

function scheduleLabel(task: PulseTask) {
  return (
    task.scheduleLabel ||
    (task.scheduleType === "interval"
      ? humanInterval(task.intervalSeconds)
      : task.scheduleType)
  );
}

function taskPayload(input: PulseTaskUpsertInput | PulseTaskPatchInput) {
  const payload: PulseTaskUpsertInput | PulseTaskPatchInput = {
    routeTarget: input.routeTarget,
    title: input.title,
    prompt: input.prompt,
    scheduleType: input.scheduleType,
    enabled: input.enabled,
  };
  if (!payload.scheduleType || payload.scheduleType === "interval") {
    payload.scheduleType = "interval";
    payload.intervalSeconds = input.intervalSeconds || 3600;
  } else if (payload.scheduleType === "daily_time") {
    payload.specificTime = input.specificTime || "09:00";
  } else {
    payload.specificAt = input.specificAt || defaultSpecificAt();
  }
  return payload;
}

function changedTaskFields(task: PulseTask, input: PulseTaskPatchInput) {
  const patch: PulseTaskPatchInput = {};
  if ((input.routeTarget || "").trim() !== (task.routeTarget || "").trim()) {
    patch.routeTarget = (input.routeTarget || "").trim();
  }
  if (input.title !== task.title) patch.title = input.title;
  if (input.prompt !== task.prompt) patch.prompt = input.prompt;
  if (input.enabled !== task.enabled) patch.enabled = input.enabled;

  const scheduleType = input.scheduleType || "interval";
  if (scheduleType !== task.scheduleType) patch.scheduleType = scheduleType;
  if (scheduleType === "interval") {
    if (input.intervalSeconds !== task.intervalSeconds) {
      patch.intervalSeconds = input.intervalSeconds;
    }
  } else if (scheduleType === "daily_time") {
    if (input.specificTime !== task.specificTime || patch.scheduleType) {
      patch.specificTime = input.specificTime || "09:00";
    }
  } else if (
    input.specificAt !==
      (task.specificAt ? toLocalDatetimeInput(task.specificAt) : "") ||
    patch.scheduleType
  ) {
    patch.specificAt = input.specificAt || defaultSpecificAt();
  }
  return patch;
}

const mutErr = ref<string | null>(null);

async function submitCreate() {
  mutErr.value = null;
  try {
    await createMutation.mutateAsync();
  } catch (e: unknown) {
    mutErr.value = e instanceof Error ? e.message : "Failed";
  }
}

async function submitPatch(id: string) {
  mutErr.value = null;
  try {
    if (!selectedTask.value) return;
    const patch = changedTaskFields(selectedTask.value, editDraft.value);
    if (Object.keys(patch).length === 0) return;
    await patchMutation.mutateAsync({ id, patch });
  } catch (e: unknown) {
    mutErr.value = e instanceof Error ? e.message : "Failed";
  }
}

async function doDelete(id: string) {
  const confirmed = await confirmDialog("Delete this task?", {
    title: "Delete task",
    confirmLabel: "Delete",
    destructive: true,
  });
  if (!confirmed) return;
  mutErr.value = null;
  try {
    await deleteMutation.mutateAsync(id);
  } catch (e: unknown) {
    mutErr.value = e instanceof Error ? e.message : "Failed";
  }
}
</script>

<template>
  <section class="native-view flex h-full min-h-0 flex-col overflow-hidden">
    <header class="shrink-0 border-b border-border/40 px-6 py-3">
      <h2 class="text-sm font-semibold text-foreground">Scheduled tasks</h2>
      <p class="mt-1 text-xs text-subtle-foreground">
        Closing the window keeps schedules running. Disable a task to pause it.
        Quit Manifold to stop all work.
      </p>
    </header>

    <div class="flex min-h-0 flex-1">
      <div class="scrollbar-inset min-w-0 flex-1 overflow-y-auto px-6 py-4">
        <!-- error banner -->
        <div
          v-if="mutErr"
          class="mb-4 rounded-md border border-danger/50 bg-danger/10 px-4 py-2 text-xs text-danger-foreground"
        >
          {{ mutErr }}
        </div>

        <!-- new task button / form -->
        <div class="mb-5">
          <button
            v-if="!showNewTask"
            type="button"
            class="rounded-full border border-accent/40 px-4 py-1.5 text-xs font-semibold text-accent transition hover:bg-accent/10"
            @click="
              showNewTask = true;
              draft = blankDraft();
            "
          >
            + New task
          </button>

          <GlassCard v-else :padded="false" class="mb-4 p-4">
            <p
              class="mb-3 text-xs font-semibold uppercase tracking-widest text-subtle-foreground"
            >
              New pulse task
            </p>
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Title
                <input
                  v-model="draft.title"
                  type="text"
                  placeholder="e.g. Daily digest"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground placeholder:text-faint-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>

              <label
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Schedule
                <DropdownSelect
                  v-model="draft.scheduleType"
                  :options="scheduleTypeOptions"
                  size="md"
                  title="Schedule type"
                />
              </label>

              <label
                v-if="draft.scheduleType === 'interval'"
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Interval
                <DropdownSelect
                  v-model="draft.intervalSeconds"
                  :options="intervalPresetOptions"
                  size="md"
                  title="Interval"
                />
              </label>

              <label
                v-else-if="draft.scheduleType === 'daily_time'"
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Local time
                <input
                  v-model="draft.specificTime"
                  type="time"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>

              <label
                v-else
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Local date/time
                <input
                  v-model="draft.specificAt"
                  type="datetime-local"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>

              <label
                class="col-span-full flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Prompt
                <textarea
                  v-model="draft.prompt"
                  rows="3"
                  placeholder="What should the bot say or do on each pulse?"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground placeholder:text-faint-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40 resize-none"
                />
              </label>

              <label
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Receiver
                <span
                  class="font-normal normal-case tracking-normal text-faint-foreground"
                  >Specialist that runs this task (optional)</span
                >
                <input
                  v-model="draft.routeTarget"
                  type="text"
                  placeholder="specialist slug"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground placeholder:text-faint-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>

              <div class="flex items-center gap-2 self-end">
                <label
                  class="flex cursor-pointer items-center gap-2 text-xs text-subtle-foreground"
                >
                  <input
                    v-model="draft.enabled"
                    type="checkbox"
                    class="h-4 w-4 rounded border-border/60"
                  />
                  Enabled
                </label>
              </div>
            </div>

            <div class="mt-4 flex items-center gap-2">
              <button
                type="button"
                :disabled="
                  createMutation.isPending.value ||
                  !draft.title ||
                  !draft.prompt
                "
                class="rounded-lg bg-accent px-4 py-1.5 text-xs font-semibold text-accent-foreground transition hover:bg-accent/90 disabled:cursor-not-allowed disabled:opacity-50"
                @click="submitCreate"
              >
                {{ createMutation.isPending.value ? "Saving…" : "Create" }}
              </button>
              <button
                type="button"
                class="rounded-lg border border-border/60 px-4 py-1.5 text-xs font-semibold text-subtle-foreground transition hover:text-foreground"
                @click="showNewTask = false"
              >
                Cancel
              </button>
            </div>
          </GlassCard>
        </div>

        <!-- tasks list -->
        <div v-if="tasksLoading" class="text-xs text-faint-foreground">
          Loading tasks…
        </div>

        <p v-else-if="!tasks?.length" class="text-xs text-faint-foreground">
          No scheduled tasks yet. Create one to run an agent prompt on a
          schedule.
        </p>

        <!-- Cards are double width (one per row, two when the detail pane is
           closed and there is room), so a card can carry its own summary. -->
        <div
          v-else
          :class="[
            'grid gap-3',
            selectedTask ? 'grid-cols-1' : 'grid-cols-1 2xl:grid-cols-2',
          ]"
        >
          <GlassCard
            v-for="task in tasks"
            :key="task.id"
            :padded="false"
            role="button"
            tabindex="0"
            :aria-pressed="selectedTaskId === task.id"
            :class="[
              'flex cursor-pointer flex-col gap-0 overflow-hidden transition-shadow',
              isPulseRunActive(task) ? 'pulse-card-running' : '',
              !task.enabled ? 'pulse-card-disabled' : '',
              selectedTaskId === task.id ? 'pulse-card-selected' : '',
            ]"
            @click="selectTask(task)"
            @keydown.enter.prevent="selectTask(task)"
            @keydown.space.prevent="selectTask(task)"
          >
            <!-- in-flight runs get an indeterminate progress rail -->
            <div
              v-if="isPulseRunActive(task)"
              class="pulse-run-track"
              role="progressbar"
              :aria-label="`${task.title} is ${taskStateLabel(task)}`"
            >
              <span class="pulse-run-bar" />
            </div>

            <!-- top: status + title -->
            <div class="flex items-start gap-3 p-4 pb-2">
              <div class="mt-0.5 flex flex-col items-center gap-1">
                <div
                  :class="[
                    'h-2.5 w-2.5 rounded-full',
                    isPulseRunActive(task)
                      ? 'animate-pulse bg-accent text-accent'
                      : task.enabled
                        ? 'bg-success text-success'
                        : 'bg-subtle-foreground/30',
                  ]"
                  :title="taskStateLabel(task)"
                />
              </div>
              <div class="min-w-0 flex-1">
                <p class="flex items-center gap-2 text-sm font-semibold">
                  <span
                    class="truncate"
                    :class="
                      task.enabled
                        ? 'text-foreground'
                        : 'text-subtle-foreground'
                    "
                    >{{ task.title }}</span
                  >
                  <!-- A paused task looks paused, not merely un-highlighted. -->
                  <span
                    v-if="!task.enabled"
                    class="shrink-0 rounded border border-warning/40 bg-warning/10 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-widest text-warning"
                  >
                    Paused
                  </span>
                </p>
                <p
                  class="mt-0.5 line-clamp-2 text-[11px] text-subtle-foreground leading-relaxed"
                >
                  {{ task.prompt }}
                </p>
              </div>
            </div>

            <!-- metadata row -->
            <div class="flex flex-wrap items-center gap-1.5 px-4 py-2">
              <Pill tone="neutral" size="sm">{{ scheduleLabel(task) }}</Pill>
              <Pill v-if="task.routeTarget" tone="info" size="sm"
                >→ {{ task.routeTarget }}</Pill
              >
              <Pill :tone="taskStateTone(task)" size="sm">
                <span class="inline-flex items-center gap-1">
                  <span
                    v-if="isPulseRunActive(task)"
                    class="pulse-run-spinner"
                    aria-hidden="true"
                  />
                  {{ taskStateLabel(task) }}
                  <span
                    v-if="runElapsedLabel(task)"
                    class="tabular-nums opacity-70"
                    >· {{ runElapsedLabel(task) }}</span
                  >
                </span>
              </Pill>
            </div>

            <!-- timing row -->
            <div
              class="grid grid-cols-2 gap-x-3 border-t border-border/30 px-4 py-2 text-[11px]"
            >
              <div>
                <p class="text-faint-foreground">Last run</p>
                <p class="font-medium text-subtle-foreground">
                  {{ task.lastRunHuman || "never" }}
                </p>
              </div>
              <div>
                <p class="text-faint-foreground">Next run</p>
                <p
                  :class="[
                    'font-medium',
                    isPulseRunActive(task)
                      ? 'text-accent'
                      : !task.enabled
                        ? 'text-warning'
                        : 'text-subtle-foreground',
                  ]"
                >
                  <!-- A disabled task has no next run; showing a schedule here
                       would imply it is still going to fire. -->
                  {{
                    isPulseRunActive(task)
                      ? "in progress"
                      : !task.enabled
                        ? "paused — will not run"
                        : task.nextRunHuman || "—"
                  }}
                </p>
              </div>
            </div>

            <!-- last result -->
            <div
              v-if="task.lastResultSummary"
              class="border-t border-border/30 px-4 py-2"
            >
              <p class="line-clamp-2 text-[11px] text-faint-foreground italic">
                {{ task.lastResultSummary }}
              </p>
            </div>

            <div
              v-if="taskDurableRunId(task)"
              class="border-t border-border/30 px-4 py-2"
            >
              <RouterLink
                :to="{
                  name: 'durable-task',
                  params: { taskId: taskDurableRunId(task) },
                }"
                class="truncate text-[11px] font-semibold text-accent transition hover:text-accent/80"
              >
                Durable run: {{ taskDurableRunId(task) }}
              </RouterLink>
            </div>

            <!-- action row -->
            <div
              class="flex items-center gap-1.5 border-t border-border/30 px-4 py-2.5"
            >
              <button
                v-if="task.enabled"
                type="button"
                class="rounded-md border border-border/50 px-2.5 py-1 text-[11px] font-semibold text-subtle-foreground transition hover:border-warning/50 hover:text-warning disabled:opacity-50"
                :disabled="togglePending.has(task.id)"
                @click.stop="disableMutation.mutate(task.id)"
              >
                Disable
              </button>
              <button
                v-else
                type="button"
                class="rounded-md border border-border/50 px-2.5 py-1 text-[11px] font-semibold text-subtle-foreground transition hover:border-success/50 hover:text-success disabled:opacity-50"
                :disabled="togglePending.has(task.id)"
                @click.stop="enableMutation.mutate(task.id)"
              >
                Enable
              </button>

              <button
                type="button"
                class="rounded-md border px-2.5 py-1 text-[11px] font-semibold transition disabled:opacity-60"
                :class="
                  isPulseRunActive(task)
                    ? 'border-accent/50 text-accent'
                    : 'border-border/50 text-subtle-foreground hover:border-accent/50 hover:text-accent'
                "
                :disabled="
                  runPending.has(task.id) ||
                  isPulseRunActive(task) ||
                  !task.enabled
                "
                @click.stop="startRun(task)"
              >
                {{ taskRunButtonLabel(task) }}
              </button>

              <div class="flex-1" />

              <button
                type="button"
                class="rounded-md border border-border/50 px-2.5 py-1 text-[11px] font-semibold text-subtle-foreground transition hover:border-border hover:text-foreground"
                @click.stop="selectTask(task)"
              >
                Edit
              </button>

              <button
                type="button"
                class="rounded-md border border-border/50 px-2.5 py-1 text-[11px] font-semibold text-subtle-foreground transition hover:border-danger/50 hover:text-danger disabled:opacity-50"
                :disabled="deletePending.has(task.id)"
                @click.stop="doDelete(task.id)"
              >
                Delete
              </button>
            </div>
          </GlassCard>
        </div>
      </div>

      <!-- detail pane: config + edit + full results for the selected task -->
      <aside
        v-if="selectedTask"
        class="scrollbar-inset flex w-[24rem] shrink-0 flex-col overflow-y-auto border-l border-border/40 bg-surface-muted/20 2xl:w-[30rem]"
      >
        <header
          class="sticky top-0 z-10 flex items-start justify-between gap-3 border-b border-border/40 bg-surface px-4 py-3"
        >
          <div class="min-w-0">
            <p class="truncate text-sm font-semibold text-foreground">
              {{ selectedTask.title }}
            </p>
            <div class="mt-1 flex flex-wrap items-center gap-1.5">
              <Pill :tone="taskStateTone(selectedTask)" size="sm">
                {{ taskStateLabel(selectedTask) }}
              </Pill>
              <Pill tone="neutral" size="sm">{{
                scheduleLabel(selectedTask)
              }}</Pill>
            </div>
          </div>
          <button
            type="button"
            class="shrink-0 rounded-md border border-border/50 px-2 py-1 text-[11px] font-semibold text-subtle-foreground transition hover:text-foreground"
            aria-label="Close details"
            @click="closeDetail"
          >
            Close
          </button>
        </header>

        <div class="space-y-5 px-4 py-4">
          <!-- current config, read at a glance -->
          <section>
            <p
              class="mb-2 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
            >
              Current configuration
            </p>
            <dl class="grid grid-cols-2 gap-x-3 gap-y-2 text-[11px]">
              <div>
                <dt class="text-faint-foreground">Status</dt>
                <dd
                  class="font-medium"
                  :class="
                    selectedTask.enabled ? 'text-success' : 'text-warning'
                  "
                >
                  {{ selectedTask.enabled ? "Enabled" : "Disabled (paused)" }}
                </dd>
              </div>
              <div>
                <dt class="text-faint-foreground">Schedule</dt>
                <dd class="font-medium text-subtle-foreground">
                  {{ scheduleLabel(selectedTask) }}
                </dd>
              </div>
              <div>
                <dt class="text-faint-foreground">Last run</dt>
                <dd class="font-medium text-subtle-foreground">
                  {{ selectedTask.lastRunHuman || "never" }}
                </dd>
              </div>
              <div>
                <dt class="text-faint-foreground">Next run</dt>
                <dd
                  class="font-medium"
                  :class="
                    selectedTask.enabled
                      ? 'text-subtle-foreground'
                      : 'text-warning'
                  "
                >
                  {{
                    selectedTask.enabled
                      ? selectedTask.nextRunHuman || "—"
                      : "paused — will not run"
                  }}
                </dd>
              </div>
              <div class="col-span-2">
                <dt class="text-faint-foreground">Receiver</dt>
                <dd class="font-medium text-subtle-foreground">
                  {{ selectedTask.routeTarget || "orchestrator (default)" }}
                </dd>
              </div>
            </dl>
          </section>

          <!-- edit -->
          <section class="border-t border-border/30 pt-4">
            <p
              class="mb-2 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
            >
              Edit task
            </p>
            <p
              v-if="mutErr"
              role="alert"
              class="mb-3 text-xs text-danger-foreground"
            >
              {{ mutErr }}
            </p>
            <div class="grid grid-cols-1 gap-3">
              <label
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Title
                <input
                  v-model="editDraft.title"
                  type="text"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>
              <label
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Schedule
                <DropdownSelect
                  v-model="editDraft.scheduleType"
                  :options="scheduleTypeOptions"
                  size="md"
                  title="Schedule type"
                />
              </label>
              <label
                v-if="editDraft.scheduleType === 'interval'"
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Interval
                <DropdownSelect
                  v-model="editDraft.intervalSeconds"
                  :options="intervalPresetOptions"
                  size="md"
                  title="Interval"
                />
              </label>
              <label
                v-else-if="editDraft.scheduleType === 'daily_time'"
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Local time
                <input
                  v-model="editDraft.specificTime"
                  type="time"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>
              <label
                v-else
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Local date/time
                <input
                  v-model="editDraft.specificAt"
                  type="datetime-local"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>
              <label
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Prompt
                <textarea
                  v-model="editDraft.prompt"
                  rows="5"
                  class="resize-y rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>
              <label
                class="flex flex-col gap-1 text-[11px] font-semibold uppercase tracking-widest text-subtle-foreground"
              >
                Receiver
                <span
                  class="font-normal normal-case tracking-normal text-faint-foreground"
                  >Specialist that runs this task. Where its output goes is up
                  to the prompt.</span
                >
                <input
                  v-model="editDraft.routeTarget"
                  type="text"
                  placeholder="specialist slug"
                  class="rounded-lg border border-border/60 bg-surface px-3 py-2 text-sm font-normal normal-case tracking-normal text-foreground placeholder:text-faint-foreground focus:border-accent focus:outline-none focus:ring-2 focus:ring-ring/40"
                />
              </label>
            </div>
            <div class="mt-3 flex items-center gap-2">
              <button
                type="button"
                :disabled="patchMutation.isPending.value"
                class="rounded-lg bg-accent px-3 py-1.5 text-xs font-semibold text-accent-foreground transition hover:bg-accent/90 disabled:opacity-50"
                @click="submitPatch(selectedTask.id)"
              >
                {{ patchMutation.isPending.value ? "Saving…" : "Save" }}
              </button>
              <button
                type="button"
                class="rounded-lg border border-border/60 px-3 py-1.5 text-xs font-semibold text-subtle-foreground transition hover:text-foreground"
                @click="startEditTask(selectedTask)"
              >
                Revert
              </button>
            </div>
          </section>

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
                <span
                  v-if="runLoading"
                  class="text-[11px] text-faint-foreground"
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
              <p v-else class="text-[11px] text-faint-foreground">
                No output recorded for this run.
              </p>
            </template>
          </section>
        </div>
      </aside>
    </div>
  </section>
</template>

<style scoped>
/* A running task reads as running at a glance: accent ring, progress rail,
   and a spinner beside the live status. */
.pulse-card-running {
  box-shadow:
    0 0 0 1px rgb(var(--color-accent) / 0.45),
    0 0 24px -8px rgb(var(--color-accent) / 0.5);
}

/* A disabled task is dimmed and desaturated so a paused schedule is obvious
   from across the list, not just from its badge. */
.pulse-card-disabled {
  opacity: 0.62;
  filter: saturate(0.55);
}

.pulse-card-disabled:hover {
  opacity: 0.85;
}

.pulse-card-selected {
  box-shadow:
    0 0 0 1px rgb(var(--color-accent) / 0.55),
    0 0 20px -10px rgb(var(--color-accent) / 0.6);
}

.pulse-run-track {
  position: relative;
  height: 2px;
  overflow: hidden;
  background: rgb(var(--color-accent) / 0.18);
}

.pulse-run-bar {
  position: absolute;
  inset-block: 0;
  width: 40%;
  border-radius: 9999px;
  background: rgb(var(--color-accent));
  animation: pulse-run-slide 1.4s ease-in-out infinite;
}

@keyframes pulse-run-slide {
  from {
    left: -40%;
  }
  to {
    left: 100%;
  }
}

.pulse-run-spinner {
  width: 0.6rem;
  height: 0.6rem;
  border-radius: 9999px;
  border: 1.5px solid currentColor;
  border-top-color: transparent;
  animation: pulse-run-spin 0.7s linear infinite;
}

@keyframes pulse-run-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .pulse-run-bar {
    left: 0;
    width: 100%;
    opacity: 0.7;
    animation: none;
  }

  .pulse-run-spinner {
    animation: none;
  }
}
</style>
