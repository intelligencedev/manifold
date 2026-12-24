<template>
  <div
    class="native-view mx-auto flex min-h-screen max-w-xl flex-col justify-center gap-8 px-6 py-12"
  >
    <div v-if="!loading && !loadError && !connected" class="space-y-2">
      <h1 class="text-3xl font-semibold text-foreground">
        {{
          repairing
            ? "Reconnect provider"
            : changing
              ? "Change provider"
              : "Welcome"
        }}
      </h1>
      <p v-if="repairing" role="status" class="text-sm text-subtle-foreground">
        Manifold could not load your saved connection. Check the endpoint and
        reconnect or choose another provider. Your saved settings stay in place
        until the new connection passes verification.
      </p>
      <p v-else class="text-sm text-subtle-foreground">
        Choose the model Manifold will use for chat. You can change it later in
        Settings.
      </p>
    </div>

    <p v-if="loading" role="status">Checking setup…</p>
    <section v-else-if="loadError" class="space-y-4">
      <h1 class="text-2xl font-semibold text-foreground">
        Unable to check setup
      </h1>
      <p role="alert">{{ loadError }}</p>
      <div class="flex flex-wrap gap-3">
        <button
          type="button"
          data-testid="retry-setup"
          class="rounded bg-accent px-4 py-2 text-accent-foreground"
          @click="loadStatus"
        >
          Retry
        </button>
        <button
          type="button"
          class="rounded border border-border px-4 py-2"
          @click="router.replace({ name: 'settings' })"
        >
          Settings
        </button>
        <button
          type="button"
          class="rounded border border-border px-4 py-2"
          @click="
            router.replace({
              name: 'settings',
              query: { section: 'diagnostics' },
            })
          "
        >
          Diagnostics
        </button>
      </div>
    </section>

    <section v-else-if="connected" class="space-y-5">
      <h1 class="text-2xl font-semibold text-foreground">Ready to chat</h1>
      <p role="status" class="break-words">
        {{ selected.label }} · {{ form.model }}
      </p>
      <button
        type="button"
        data-testid="start-chat"
        class="w-full rounded bg-accent px-4 py-2.5 font-semibold text-accent-foreground"
        @click="router.replace({ name: 'chat' })"
      >
        Start chat
      </button>
      <div class="flex flex-wrap justify-between gap-3">
        <button type="button" @click="connected = false">
          Change provider
        </button>
        <button
          type="button"
          @click="
            router.replace({
              name: 'settings',
              query: { section: 'diagnostics' },
            })
          "
        >
          Diagnostics
        </button>
      </div>
    </section>
    <form v-else class="space-y-5" @submit.prevent="submit">
      <fieldset class="space-y-5" :disabled="busy">
        <Connections @choose="connection => {
          form.provider = connection.provider;
          form.baseUrl = connection.address;
          form.apiKey = '';
          useLegacyKey = false;
          keyName = connection.key;
          keepKey = false;
        }" />
        <div class="space-y-1">
          <label
            for="provider"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Provider</label
          >
          <select
            id="provider"
            v-model="form.provider"
            class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          >
            <option
              v-for="option in llmProviderOptions"
              :key="option.value"
              :value="option.value"
            >
              {{ option.label }}
            </option>
          </select>
        </div>

        <div
          v-if="isAccountProvider"
          class="rounded border border-border/70 bg-surface-muted/60 p-3 text-sm"
        >
          <p class="font-medium text-foreground">
            {{ form.provider === "openai-account" ? "ChatGPT" : "Claude" }}
            subscription
          </p>
          <p class="mt-1 text-xs text-subtle-foreground">
            Sign in in your browser. Manifold stores the resulting account token
            only on this machine.
          </p>
          <div
            v-if="oauthIdentity"
            class="mt-2 text-xs text-success-foreground"
          >
            Signed in as {{ oauthIdentity }}
          </div>
          <div
            v-else-if="oauthPending"
            class="mt-2 text-xs text-subtle-foreground"
          >
            Waiting for your browser…
          </div>
          <p v-if="oauthError" class="mt-2 text-xs text-danger-foreground">
            {{ oauthError }}
          </p>
          <div class="mt-3 flex gap-2">
            <button
              type="button"
              class="rounded border border-accent px-3 py-1.5 text-xs font-medium text-accent disabled:opacity-60"
              :disabled="oauthPending"
              @click="signIn"
            >
              {{ oauthIdentity ? "Reconnect" : "Sign in" }}
            </button>
            <button
              v-if="oauthPending"
              type="button"
              class="rounded border border-border px-3 py-1.5 text-xs"
              @click="cancelSignIn"
            >
              Cancel
            </button>
          </div>
        </div>

        <div v-if="!isAccountProvider" class="space-y-1">
          <label v-if="canReuse" class="flex items-start gap-2 text-sm">
            <input
              id="reuse-previous-key"
              v-model="useLegacyKey"
              type="checkbox"
              class="mt-1"
            />
            <span class="break-words"
              >Verify and save my previous desktop key for {{ form.model }} at
              {{ form.baseUrl }}. Changing the destination or model cancels this
              choice.</span
            >
          </label>
          <label
            for="api-key"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >API key</label
          >
          <label v-if="canKeep && !keyName" class="flex gap-2 text-sm">
            <input v-model="keepKey" type="checkbox" /> Reuse the current key for this endpoint
          </label>
          <p v-if="keyName" class="text-sm">Using {{ keyName }} <button type="button" @click="keyName = ''">Change key</button></p>
          <input
            id="api-key"
            v-model="form.apiKey"
            :required="selected.auth === 'key' && !useLegacyKey && !stored"
            :disabled="useLegacyKey || stored"
            type="password"
            autocomplete="off"
            :placeholder="
              selected.auth === 'optional'
                ? 'Optional for most local servers'
                : 'sk-…'
            "
            class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          />
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div class="space-y-1">
            <label
              for="model"
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >Model</label
            >
            <input
              id="model"
              v-model="form.model"
              required
              list="available-models"
              type="text"
              autocapitalize="off"
              autocorrect="off"
              spellcheck="false"
              :placeholder="selected.model || 'Enter the model ID'"
              class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
            />
            <datalist id="available-models">
              <option v-for="model in models" :key="model" :value="model" />
            </datalist>
            <button
              type="button"
              data-testid="list-models"
              class="text-xs font-medium text-accent disabled:cursor-not-allowed disabled:text-subtle-foreground disabled:opacity-60"
              :disabled="!canCheck || useLegacyKey"
              :aria-describedby="
                needsKeyToList ? 'list-models-hint' : undefined
              "
              @click="listModels"
            >
              Find models
            </button>
            <p
              v-if="needsKeyToList"
              id="list-models-hint"
              data-testid="list-models-hint"
              class="text-xs text-subtle-foreground"
            >
              Enter the API key to look up models. For a local server without a
              key, choose llama.cpp or Local as the provider.
            </p>
            <div v-if="models.length" class="space-y-1">
              <p class="text-xs" role="status">
                {{
                  models.length === 1 ? "1 model" : `${models.length} models`
                }}
                available. Choose one:
              </p>
              <ul
                data-testid="found-models"
                class="max-h-40 space-y-1 overflow-y-auto"
              >
                <li v-for="model in models" :key="model">
                  <button
                    type="button"
                    class="w-full break-all rounded border px-2 py-1 text-left font-mono text-[11px]"
                    :class="
                      model === form.model.trim()
                        ? 'border-accent text-foreground'
                        : 'border-border/70 text-subtle-foreground hover:text-foreground'
                    "
                    :aria-pressed="model === form.model.trim()"
                    @click="form.model = model"
                  >
                    {{ model }}
                  </button>
                </li>
              </ul>
            </div>
          </div>
          <div v-if="!isAccountProvider" class="space-y-1">
            <label
              for="base-url"
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >Base URL</label
            >
            <input
              id="base-url"
              v-model="form.baseUrl"
              type="url"
              autocapitalize="off"
              autocorrect="off"
              spellcheck="false"
              :placeholder="selected.baseURL || 'http://localhost:8080/v1'"
              :required="!selected.baseURL"
              class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
            />
          </div>
        </div>

        <p class="text-xs text-subtle-foreground">
          Manifold checks the model list at the selected endpoint. You can set
          up memory and embeddings later.
        </p>
        <label v-if="inferenceRequired" class="flex items-start gap-3 text-sm">
          <input
            id="allow-inference"
            v-model="allowInference"
            type="checkbox"
          />
          <span
            >Send one test prompt asking the model to reply with “OK”. Your
            provider may charge for this request.</span
          >
        </label>
      </fieldset>
      <p
        v-if="saveError"
        role="alert"
        class="rounded-md border border-danger/60 bg-danger/10 p-3 text-sm text-danger"
      >
        {{ saveError }}
      </p>
      <div v-if="busy" class="flex justify-between gap-3">
        <span role="status">{{
          saving ? "Verifying model…" : "Finding models…"
        }}</span>
        <button type="button" data-testid="cancel-check" @click="cancelCheck">
          Cancel
        </button>
      </div>
      <button
        v-else
        type="submit"
        class="w-full rounded bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
        :disabled="
          !canCheck ||
          !form.model.trim() ||
          (inferenceRequired && !allowInference)
        "
        :aria-describedby="submitHint ? 'submit-hint' : undefined"
      >
        Verify and save
      </button>
      <p
        v-if="!busy && submitHint"
        id="submit-hint"
        data-testid="submit-hint"
        class="text-xs text-subtle-foreground"
      >
        {{ submitHint }}
      </p>
      <button
        type="button"
        v-if="changing && !busy"
        class="text-sm text-accent"
        @click="router.replace({ name: 'settings', query: { section: 'llm' } })"
      >
        Back to Settings
      </button>
    </form>
  </div>
</template>

<script setup lang="ts">
import Connections from "@/components/settings/Connections.vue";
import {
  computed,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  watch,
} from "vue";
import { useRouter } from "vue-router";
import { setupPhase } from "@/api/setupReadiness";
import { markSetupComplete } from "@/router/index";
import {
  completeSetup,
  fetchSetupStatus,
  fetchSetupModels,
  type SetupCompleteRequest,
} from "@/api/client";
import { llmProviderOptions } from "@/constants/llmProviders";
import { useProviderSignIn } from "@/composables/useProviderSignIn";

const router = useRouter();
const changing = router.currentRoute?.value.query.change === "provider";
const revision = ref(0);
const saving = ref(false);
const finding = ref(false);
const busy = computed(() => saving.value || finding.value);
const connected = ref(false);
const models = ref<string[]>([]);
const inferenceRequired = ref(false);
const allowInference = ref(false);
let request: AbortController | undefined;
const repairing = ref(false);
const loadError = ref("");
const loading = ref(true);
let disposed = false;
const saveError = ref("");
const {
  pending: oauthPending,
  error: oauthError,
  identity: oauthIdentity,
  start: beginSignIn,
  cancel: cancelSignIn,
} = useProviderSignIn();

const form = reactive({
  provider: "openai",
  apiKey: "",
  model: "",
  baseUrl: "",
});

const selected = computed(
  () =>
    llmProviderOptions.find((o) => o.value === form.provider) ??
    llmProviderOptions[0],
);
const isAccountProvider = computed(() => selected.value.auth === "oauth");
const previous = ref<{ provider: string; model: string; endpoint: string }>();
const useLegacyKey = ref(false);
const keyName = ref("");
const keepKey = ref(false);
const active = ref<{provider:string;endpoint:string}>();
const canKeep = computed(() => active.value?.provider === form.provider &&
  active.value.endpoint === form.baseUrl && !isAccountProvider.value);
const stored = computed(() => !!keyName.value || (canKeep.value && keepKey.value));
watch(() => [form.provider, form.baseUrl], () => {
  keyName.value = "";
  keepKey.value = false;
}, {flush:"sync"});
const canReuse = computed(
  () =>
    !stored.value && !form.apiKey &&
    !isAccountProvider.value &&
    previous.value?.provider === form.provider &&
    previous.value.model === form.model &&
    previous.value.endpoint === form.baseUrl,
);
watch(
  canReuse,
  (eligible) => {
    if (!eligible) useLegacyKey.value = false;
  },
  { flush: "sync" },
);
// The lookup is disabled until a key provider has its key. Say so, since a
// disabled text button otherwise looks like a link that does nothing.
const needsKeyToList = computed(
  () =>
    selected.value.auth === "key" && !stored.value && !useLegacyKey.value && !form.apiKey.trim(),
);
// Verify and save is disabled until the form can be checked. Say why, since a
// disabled button otherwise looks like it does nothing when clicked.
const submitHint = computed(() => {
  if (busy.value || loading.value || loadError.value) return "";
  if (!selected.value.baseURL && !form.baseUrl.trim())
    return "Enter the server's base URL to verify and save.";
  if (isAccountProvider.value && !oauthIdentity.value)
    return "Sign in with your account to verify and save.";
  if (
    selected.value.auth === "key" &&
    !useLegacyKey.value && !stored.value &&
    !form.apiKey.trim()
  )
    return "Enter the API key to verify and save. For a local server without a key, choose llama.cpp or Local as the provider.";
  if (!form.model.trim()) return "Enter a model ID to verify and save.";
  if (inferenceRequired.value && !allowInference.value)
    return "Allow the one test prompt above to verify this model.";
  return "";
});
const canCheck = computed(
  () =>
    !busy.value &&
    (selected.value.baseURL || form.baseUrl.trim()) &&
    (stored.value || useLegacyKey.value ||
      selected.value.auth === "optional" ||
      (isAccountProvider.value ? oauthIdentity.value : form.apiKey.trim())),
);

watch(
  () => form.provider,
  () => {
    form.apiKey = "";
    form.baseUrl = "";
    form.model = selected.value.model;
    oauthIdentity.value = "";
    oauthError.value = "";
    void cancelSignIn();
  },
  { flush: "sync" },
);
watch(
  () => form.baseUrl,
  () => {
    form.apiKey = "";
  },
  { flush: "sync" },
);
watch(
  () => [
    form.provider,
    form.baseUrl,
    form.apiKey,
    oauthIdentity.value,
    useLegacyKey.value,
    keyName.value,
    keepKey.value,
  ],
  () => {
    models.value = [];
    inferenceRequired.value = false;
    allowInference.value = false;
    saveError.value = "";
  },
  { flush: "sync" },
);
watch(
  () => form.model,
  () => {
    allowInference.value = false;
    saveError.value = "";
  },
);
onMounted(loadStatus);
async function loadStatus() {
  loading.value = true;
  loadError.value = "";
  try {
    const status = await fetchSetupStatus();
    if (disposed) return;
    const phase = setupPhase(status);
    if (phase === "unavailable") throw new Error("Invalid readiness response");
    revision.value = status.revision ?? 0;
    repairing.value = phase === "repair_required";
    if (phase === "ready" && !changing) {
      markSetupComplete();
      await router.replace({ name: "chat" });
      return;
    }
    if (status.provider) form.provider = status.provider;
    form.model = status.model || selected.value.model;
    form.baseUrl = status.endpoint ?? "";
    if (phase === "ready" && !status.legacyKey && status.endpoint) {
      active.value = {provider: form.provider, endpoint: status.endpoint};
      keepKey.value = selected.value.auth === "key";
    }
    previous.value =
      status.legacyKey && status.endpoint && status.model
        ? {
            provider: status.provider,
            endpoint: status.endpoint,
            model: status.model,
          }
        : undefined;
  } catch {
    loadError.value =
      "Your settings are unchanged. Retry the local connection or open Diagnostics.";
  } finally {
    loading.value = false;
  }
}

function cancelCheck() {
  request?.abort();
  request = undefined;
  saving.value = false;
  finding.value = false;
}

function draft(): SetupCompleteRequest {
  return {
    provider: form.provider,
    apiKey: stored.value ? "" : form.apiKey.trim(),
    ...(keyName.value ? { keyName: keyName.value } : stored.value ? { keepKey: true } : {}),
    ...(canReuse.value && useLegacyKey.value ? { useLegacyKey: true } : {}),
    model: form.model.trim(),
    baseUrl: form.baseUrl.trim() || undefined,
    oauth: isAccountProvider.value,
  };
}

function reportCheckFailure(error: unknown) {
  const details = (
    error as {
      response?: { data?: { error?: string; inferenceRequired?: boolean } };
    }
  )?.response?.data;
  inferenceRequired.value = details?.inferenceRequired === true;
  allowInference.value = false;
  saveError.value =
    details?.error ||
    "Could not verify the model. Check the endpoint and try again.";
}

async function listModels() {
  if (!canCheck.value || useLegacyKey.value) return;
  const check = (request = new AbortController());
  finding.value = true;
  saveError.value = "";
  try {
    const ids = await fetchSetupModels(draft(), check.signal);
    if (check.signal.aborted) return;
    models.value = ids;
    inferenceRequired.value = false;
    // A single-model server (llama.cpp loads one file) often lists it under a
    // long path. Use it when the typed name is not on the list.
    if (ids.length === 1 && !ids.includes(form.model.trim()))
      form.model = ids[0];
  } catch (error) {
    if (!check.signal.aborted) reportCheckFailure(error);
  } finally {
    if (request === check) cancelCheck();
  }
}

async function submit() {
  if (
    !canCheck.value ||
    loading.value ||
    loadError.value ||
    !form.model.trim() ||
    (inferenceRequired.value && !allowInference.value)
  )
    return;
  const check = (request = new AbortController());
  saving.value = true;
  saveError.value = "";
  try {
    const result = await completeSetup(
      {
        ...draft(),
        expectedRevision: revision.value,
        allowInference: inferenceRequired.value && allowInference.value,
      },
      check.signal,
    );
    if (disposed || check.signal.aborted) return;
    if (setupPhase(result) !== "ready") {
      saveError.value =
        "Setup did not complete. Verify the model and try again.";
      return;
    }
    revision.value = result.revision ?? revision.value;
    markSetupComplete();
    form.apiKey = "";
    connected.value = true;
  } catch (error) {
    if (!check.signal.aborted) reportCheckFailure(error);
  } finally {
    if (request === check) cancelCheck();
  }
}

function signIn() {
  if (isAccountProvider.value) void beginSignIn(form.provider);
}

onBeforeUnmount(() => {
  disposed = true;
  cancelCheck();
});
</script>
