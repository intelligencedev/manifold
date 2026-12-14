<script setup lang="ts">
import { ref, onBeforeUnmount, onMounted } from "vue";
import { apiClient } from "@/api/clientCore";
import { confirmDialog } from "@/composables/dialogs";

type Summary = {
  available: boolean;
  budgets?: boolean;
  canChoose?: boolean;
  imported: boolean;
  revision: number;
  ticket?: string;
  sandbox?: string;
  maxToolParallelism?: number;
  logLevel?: string;
  maxSteps: number;
  sites: number;
  chrome: boolean;
  drafts: boolean;
};
const emit = defineEmits<{ saved: [previous: number, revision: number] }>();
const state = ref<Summary>();
const busy = ref(false);
const error = ref(false);
const lifetime = new AbortController();
const options = { signal: lifetime.signal };

async function review() {
  if (busy.value) return;
  busy.value = true;
  error.value = false;
  try {
    const { data } = await apiClient.get<Summary>("/settings/import", options);
    if (!lifetime.signal.aborted) state.value = data;
  } catch {
    error.value = true;
  } finally {
    busy.value = false;
  }
}

async function choose() {
  const preview = state.value;
  if (!preview?.canChoose || busy.value) return;
  busy.value = true;
  error.value = false;
  try {
    const { data } = await apiClient.post<Summary>(
      "/settings/import",
      { revision: preview.revision, choose: true },
      options,
    );
    if (!lifetime.signal.aborted) state.value = data;
  } catch {
    if (!lifetime.signal.aborted) error.value = true;
  } finally {
    busy.value = false;
  }
}

async function save() {
  const previous = state.value;
  if (!previous?.ticket || busy.value) return;
  busy.value = true;
  try {
    const confirmed = await confirmDialog(
      "Manifold will save these limits and an encrypted copy of the original settings. Your original file will stay in place. Check your provider separately in Models.",
      { title: "Keep these settings?", confirmLabel: "Save settings" },
    );
    if (!confirmed || lifetime.signal.aborted) return;
    const { data } = await apiClient.post<Summary>(
      "/settings/import",
      { revision: previous.revision, ticket: previous.ticket },
      options,
    );
    if (lifetime.signal.aborted) return;
    state.value = data;
    emit("saved", previous.revision, data.revision);
  } catch {
    state.value = undefined;
    error.value = true;
  } finally {
    busy.value = false;
  }
}
onMounted(review);
onBeforeUnmount(() => lifetime.abort());
</script>

<template>
  <section
    v-if="error || state?.available || state?.imported || state?.canChoose"
    aria-label="Earlier desktop settings"
    class="space-y-3 rounded-lg border border-border p-4 text-sm"
  >
    <h3 class="font-semibold">Earlier desktop settings</h3>
    <template v-if="error">
      <p role="alert">
        Could not review this copy. Reload to check for changes or choose a
        local desktop settings file up to 256 KiB. Shared profiles and
        environment references are unsupported.
      </p>
      <button
        type="button"
        class="rounded border px-3 py-1.5"
        :disabled="busy"
        @click="review"
      >
        Reload
      </button>
    </template>
    <p v-else-if="state?.imported" role="status">
      Local preferences saved. An encrypted copy of the earlier settings is
      stored in this profile.
    </p>
    <template v-else-if="state?.available">
      <p>
        Keep these limits for future launches. Choices already saved in the app
        take priority.
      </p>
      <dl class="grid grid-cols-[auto_1fr] gap-x-5 gap-y-2">
        <template v-if="state.budgets">
          <dt>Additional limits</dt>
          <dd>Include saved context windows, run timeouts, tool output limits and Lex Minify options where present.</dd>
        </template>
        <dt>Execution</dt>
        <dd>
          Sandbox {{ state.sandbox }} ·
          {{
            state.maxSteps
              ? state.maxSteps + (state.maxSteps === 1 ? " step" : " steps")
              : "No step limit"
          }}
        </dd>
        <template v-if="state.maxToolParallelism !== undefined">
          <dt>Parallel tool calls</dt>
          <dd>
            {{
              state.maxToolParallelism === 0
                ? "No limit"
                : state.maxToolParallelism === 1
                  ? "One tool at a time"
                  : state.maxToolParallelism + " per step"
            }}
          </dd>
        </template>
        <template v-if="state.logLevel"
          ><dt>Log level</dt>
          <dd>{{ state.logLevel }}</dd></template
        >
        <dt>Chrome</dt>
        <dd>
          {{ state.chrome ? "Pairing available" : "Pairing disabled" }} ·
          {{
            state.sites
              ? state.sites + (state.sites === 1 ? " site" : " sites")
              : "No site list"
          }}
        </dd>
        <dt>Draft edits</dt>
        <dd>{{ state.drafts ? "Require review" : "Disabled" }}</dd>
      </dl>
      <p class="text-subtle-foreground">
        Connections, approvals and pairing keys stay out of the active settings.
        Verify providers in Models.
      </p>
      <button
        type="button"
        class="rounded border px-3 py-1.5 font-medium"
        :disabled="busy"
        @click="save"
      >
        Keep these limits
      </button>
    </template>
    <div v-if="state?.canChoose" class="space-y-2">
      <p class="text-subtle-foreground">
        Review limits from a previous desktop settings file (.yaml or .yml).
        Import cannot relax the current sandbox or add sites.
      </p>
      <button
        type="button"
        class="rounded border px-3 py-1.5"
        :disabled="busy"
        @click="choose"
      >
        Choose settings file
      </button>
    </div>
  </section>
</template>
