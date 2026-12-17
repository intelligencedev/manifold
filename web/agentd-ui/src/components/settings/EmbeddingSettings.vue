<script setup lang="ts">
import { computed, inject, onMounted, onScopeDispose, ref } from "vue";
import { apiClient } from "@/api/client";
import AppButton from "@/components/ui/AppButton.vue";
import ProviderEndpointFields from "./ProviderEndpointFields.vue";
import RestartNowButton from "./RestartNowButton.vue";
import {
  namedSecretsKey,
  namedSecretsLoadingKey,
} from "./namedSecretsInjection";

type Endpoint = {
  enabled: boolean;
  endpoint: string;
  model: string;
  path: string;
  header: string;
  keyName: string;
};
type State = {
  revision: number;
  active: Endpoint;
  next: Endpoint;
  dimensions: number;
};
const emit = defineEmits<{ saved: [previous: number, revision: number] }>();
const secrets = inject(namedSecretsKey, null);
const loading = inject(namedSecretsLoadingKey, null);
const state = ref<State>();
const draft = ref<Endpoint>();
const busy = ref(false);
const stale = ref(false);
const error = ref("");
const message = ref("");
const scope = new AbortController();
const path = "/settings/embeddings";
const pending = computed(
  () =>
    state.value &&
    JSON.stringify(state.value.next) !== JSON.stringify(state.value.active),
);
const missing = computed(
  () =>
    draft.value?.keyName &&
    !secrets?.value.some((s) => s.name === draft.value?.keyName),
);
function accept(data: State) {
  state.value = data;
  draft.value = { ...data.next };
  stale.value = false;
}
function editAddress(field: "endpoint" | "path" | "header", value: string) {
  if (!draft.value || draft.value[field] === value) return;
  draft.value[field] = value;
  draft.value.keyName = "";
  message.value = "";
}
async function load() {
  if (busy.value) return;
  busy.value = true;
  error.value = message.value = "";
  try {
    const { data } = await apiClient.get<State>(path, { signal: scope.signal });
    if (!scope.signal.aborted) accept(data);
  } catch {
    error.value = "Could not load embedding settings.";
  } finally {
    busy.value = false;
  }
}
async function save() {
  if (!state.value || !draft.value || busy.value || stale.value) return;
  busy.value = true;
  error.value = message.value = "";
  const revision = state.value.revision;
  try {
    const { data } = await apiClient.put<State>(
      path,
      { revision, next: { ...draft.value } },
      { signal: scope.signal },
    );
    if (scope.signal.aborted) return;
    accept(data);
    message.value = data.next.enabled
      ? `Test passed · ${data.dimensions} dimensions. Preferences saved.`
      : "Embeddings disabled for the next launch.";
    emit("saved", revision, data.revision);
  } catch (e) {
    const code = (e as { response?: { status: number } })?.response?.status;
    stale.value = code === 409;
    error.value = stale.value
      ? "Settings changed. Reload before saving."
      : code === 422
        ? "Test failed. Check the endpoint, model, secret and vector size."
        : "Could not save. Check the endpoint and credential header.";
  } finally {
    busy.value = false;
  }
}
onMounted(load);
onScopeDispose(() => scope.abort());
</script>
<template>
  <section class="space-y-4 text-sm" aria-label="Embedding service">
    <fieldset v-if="draft && state" class="space-y-3" :disabled="busy || stale">
      <legend class="mb-2 font-semibold">Embedding provider</legend>
      <ProviderEndpointFields
        id-prefix="embed"
        :base-url="draft.endpoint"
        :model="draft.model"
        :path="draft.path"
        :api-header="draft.header"
        api-key=""
        @update:base-url="editAddress('endpoint', $event)"
        @update:model="draft.model = $event"
        @update:path="editAddress('path', $event)"
        @update:api-header="editAddress('header', $event)"
      >
        <template #toggle>
          <label class="flex items-center gap-2"
            ><input
              id="embed-enabled"
              type="checkbox"
              v-model="draft.enabled"
            />Enable embeddings on next launch</label
          >
        </template>
        <template #apiKey>
          <label
            for="embedding-secret"
            class="block text-xs text-subtle-foreground"
            >Named secret</label
          >
          <select
            id="embedding-secret"
            v-model="draft.keyName"
            :disabled="!!loading"
            class="w-full rounded border border-border/70 bg-surface-muted px-3 py-2"
          >
            <option value="">No credential</option>
            <option v-if="missing" :value="draft.keyName">
              {{ draft.keyName }} (missing)
            </option>
            <option
              v-for="secret in secrets"
              :key="secret.name"
              :value="secret.name"
            >
              {{ secret.name }}
            </option>
          </select>
        </template>
      </ProviderEndpointFields>
      <p class="text-xs leading-relaxed text-subtle-foreground">
        Use HTTPS or a local HTTP endpoint. Add credentials under Secrets.
        Changing the address or header clears your selection.
      </p>
      <p v-if="draft.enabled">
        Testing sends one sample phrase to this endpoint. After restart, search
        and memory can send text for embedding. Existing records stay on disk.
      </p>
      <p v-else>
        Disabling embeddings makes no test request. Stored memories stay on
        disk.
      </p>
      <p v-if="state.dimensions" class="text-xs">
        Database vector size · {{ state.dimensions }}
      </p>
      <AppButton
        size="sm"
        variant="accent"
        :disabled="busy || stale || !!(draft.enabled && missing)"
        @click="save"
        >{{
          draft.enabled ? "Test and Save Embeddings" : "Save Disabled"
        }}</AppButton
      >
      <p>
        Active · {{ state.active.enabled ? state.active.model : "Off"
        }}<br />Next launch ·
        {{ state.next.enabled ? state.next.model : "Off" }}
      </p>
    </fieldset>
    <div role="status" class="text-sm">
      <p v-if="busy">Checking embedding settings…</p>
      <p v-else-if="message">{{ message }}</p>
      <p v-if="pending" class="flex flex-wrap items-center gap-2">
        Restart required. Quit and reopen Manifold to apply these settings.
        <RestartNowButton />
      </p>
    </div>
    <p v-if="error" role="alert" class="text-danger-foreground">{{ error }}</p>
    <AppButton v-if="stale || (!state && !busy)" size="sm" @click="load"
      >Reload</AppButton
    >
  </section>
</template>
