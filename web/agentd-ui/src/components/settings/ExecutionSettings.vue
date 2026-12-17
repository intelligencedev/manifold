<template>
  <section
    aria-labelledby="execution-heading"
    class="mb-6 space-y-4 rounded-lg border border-border/60 bg-surface-muted/30 p-4"
  >
    <div>
      <h3 id="execution-heading" class="text-sm font-semibold text-foreground">
        Agent limits and sandbox
      </h3>
      <p class="mt-1 text-xs text-subtle-foreground">
        Changes apply when you quit and reopen Manifold. Closing the window
        keeps current runs active.
      </p>
    </div>
    <p v-if="!state && busy" role="status">Loading execution settings…</p>
    <template v-if="state">
      <div class="grid gap-4 lg:grid-cols-3">
        <div>
          <label for="agent-max-steps" class="block text-sm font-medium"
            >Max steps</label
          >
          <input
            id="agent-max-steps"
            v-model="steps"
            type="number"
            min="0"
            step="1"
            aria-describedby="steps-help"
            :disabled="busy"
            class="mt-2 w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          />
          <p id="steps-help" class="mt-1 text-xs text-subtle-foreground">
            Default reasoning steps per run. Set 0 for no step limit.
          </p>
        </div>
        <div>
          <label for="agent-max-parallel" class="block text-sm font-medium"
            >Parallel tool calls</label
          >
          <input
            id="agent-max-parallel"
            v-model="parallel"
            type="number"
            min="0"
            step="1"
            aria-describedby="parallel-help"
            :disabled="busy"
            class="mt-2 w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          />
          <p id="parallel-help" class="mt-1 text-xs text-subtle-foreground">
            Limit concurrent calls in each step. Use 1 for one at a time or 0
            for no limit.
          </p>
        </div>
        <div>
          <label for="agent-sandbox" class="block text-sm font-medium"
            >Sandbox mode</label
          >
          <select
            id="agent-sandbox"
            v-model="sandbox"
            :disabled="busy"
            class="mt-2 w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          >
            <option value="enforced">Enforced</option>
            <option value="permissive">Permissive</option>
            <option value="off">Off</option>
          </select>
          <p class="mt-1 text-xs text-subtle-foreground">
            {{ explanation[sandbox] }}
          </p>
        </div>
      </div>
      <p v-if="sandbox === 'off'" role="alert" class="text-xs text-warning">
        Commands can access files available to your account and inherit
        credentials from the app environment.
      </p>
      <dl
        class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs text-subtle-foreground"
      >
        <dt>Running now</dt>
        <dd>{{ describe(state.active) }}</dd>
        <dt>Next launch</dt>
        <dd>{{ describe(state.next) }}</dd>
      </dl>
      <div class="flex flex-wrap items-center gap-3">
        <button
          type="button"
          class="rounded-md bg-accent px-3 py-2 text-sm font-medium text-accent-foreground disabled:opacity-50"
          :disabled="!changed || !valid || busy || stale"
          @click="save"
        >
          Save for next launch
        </button>
        <button
          v-if="changed"
          type="button"
          class="text-xs text-subtle-foreground"
          :disabled="busy"
          @click="reset"
        >
          Discard edits
        </button>
        <span v-if="pending" role="status" class="text-xs text-warning"
          >Restart required</span
        >
        <RestartNowButton v-if="pending && !changed" />
      </div>
      <p v-if="!valid" role="alert">
        Both limits must be whole numbers of 0 or greater.
      </p>
    </template>
    <div v-if="error" class="flex gap-3 text-sm">
      <span role="alert">{{ error }}</span
      ><button type="button" :disabled="busy" class="underline" @click="load">
        Reload saved values
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from "vue";
import { apiClient } from "@/api/client";
import { confirmDialog } from "@/composables/dialogs";
import RestartNowButton from "@/components/settings/RestartNowButton.vue";

const explanation = {
  enforced:
    "Restricts file access and requires the operating system sandbox on supported platforms.",
  permissive:
    "Restricts file paths without requiring the operating system sandbox.",
  off: "Disables path and operating system restrictions.",
};
type Mode = keyof typeof explanation;
interface Values {
  maxSteps: number;
  maxToolParallelism: number;
  sandbox: Mode;
}
interface State {
  active: Values;
  next: Values;
  revision: number;
}
const emit = defineEmits<{ saved: [previous: number, revision: number] }>();
const path = "/settings/execution";
const state = ref<State>();
const parallel = ref<number | string>(0);
const steps = ref<number | string>(0);
const sandbox = ref<Mode>("enforced");
const busy = ref(false);
const stale = ref(false);
const error = ref("");
const scope = new AbortController();
onScopeDispose(() => scope.abort());
function validLimit(value: number | string) {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}
const valid = computed(
  () => validLimit(steps.value) && validLimit(parallel.value),
);
const changed = computed(
  () =>
    state.value &&
    (state.value.next.maxToolParallelism !== parallel.value ||
      state.value.next.maxSteps !== steps.value ||
      state.value.next.sandbox !== sandbox.value),
);
const pending = computed(
  () =>
    state.value &&
    (state.value.next.maxToolParallelism !==
      state.value.active.maxToolParallelism ||
      state.value.next.maxSteps !== state.value.active.maxSteps ||
      state.value.next.sandbox !== state.value.active.sandbox),
);

function describe(v: Values) {
  return (
    (v.maxSteps === 0
      ? "Unlimited steps"
      : v.maxSteps === 1
        ? "1 step"
        : v.maxSteps + " steps") +
    " · " +
    (v.maxToolParallelism === 0
      ? "No parallel limit"
      : v.maxToolParallelism === 1
        ? "One tool at a time"
        : v.maxToolParallelism + " parallel calls") +
    " · " +
    v.sandbox
  );
}

function reset() {
  if (!state.value) return;
  parallel.value = state.value.next.maxToolParallelism;
  steps.value = state.value.next.maxSteps;
  sandbox.value = state.value.next.sandbox;
}

async function load() {
  busy.value = true;
  try {
    const { data } = await apiClient.get<State>(path, { signal: scope.signal });
    if (scope.signal.aborted) return;
    state.value = data;
    stale.value = false;
    error.value = "";
    reset();
  } catch {
    error.value = "Could not load execution settings.";
  } finally {
    busy.value = false;
  }
}

async function save() {
  if (
    !state.value ||
    busy.value ||
    stale.value ||
    !changed.value ||
    !valid.value
  )
    return;
  const revision = state.value.revision;
  busy.value = true;
  try {
    if (
      sandbox.value === "off" &&
      state.value.next.sandbox !== "off" &&
      !(await confirmDialog(
        "Commands will be able to access files and environment credentials available to Manifold. This change takes effect on restart.",
        {
          title: "Turn off the sandbox?",
          confirmLabel: "Turn off on restart",
          destructive: true,
        },
      ))
    )
      return;
    if (scope.signal.aborted) return;
    const { data } = await apiClient.put<State>(
      path,
      {
        revision,
        maxSteps: steps.value,
        maxToolParallelism: parallel.value,
        sandbox: sandbox.value,
      },
      { signal: scope.signal },
    );
    if (scope.signal.aborted) return;
    state.value = data;
    error.value = "";
    reset();
    emit("saved", revision, data.revision);
  } catch (cause) {
    stale.value =
      (cause as { response?: { status?: number } })?.response?.status === 409;
    error.value = stale.value
      ? "Settings changed. Reload the saved values before retrying."
      : "Could not save execution settings. Check storage and try again.";
  } finally {
    busy.value = false;
  }
}
onMounted(load);
</script>
