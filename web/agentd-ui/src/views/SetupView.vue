<template>
  <div
    class="native-view mx-auto flex min-h-screen max-w-xl flex-col justify-center gap-8 px-6 py-12"
  >
    <div v-if="!loading && !loadError && !connected" class="space-y-2">
      <h1 class="text-3xl font-semibold text-foreground">
        {{ changing ? "Change provider" : "Welcome" }}
      </h1>
      <p class="text-sm text-subtle-foreground">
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
          <label
            for="api-key"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >API key</label
          >
          <input
            id="api-key"
            v-model="form.apiKey"
            :required="selected.auth === 'key'"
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
              :placeholder="selected.model || 'Enter the model ID'"
              class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
            />
            <datalist id="available-models">
              <option v-for="model in models" :key="model" :value="model" />
            </datalist>
            <button
              type="button"
              data-testid="list-models"
              class="text-xs font-medium text-accent disabled:opacity-60"
              :disabled="!canCheck"
              @click="listModels"
            >
              Find models
            </button>
            <p v-if="models.length" class="text-xs" role="status">
              {{ models.length }} models available
            </p>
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
        class="rounded-md border border-danger/60 bg-danger/10 p-3 text-sm text-danger-foreground"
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
      >
        Verify and save
      </button>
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
import {
  computed,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  watch,
} from "vue";
import { useRouter } from "vue-router";
import { markSetupComplete } from "@/router/index";
import {
  completeSetup,
  cancelProviderOAuth,
  fetchProviderOAuthStatus,
  fetchSetupStatus,
  fetchSetupModels,
  startProviderOAuth,
  type SetupCompleteRequest,
} from "@/api/client";
import { llmProviderOptions } from "@/constants/llmProviders";
import { openProviderSignIn } from "@/lib/providerSignIn";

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
let oauthRevision = 0;
const loadError = ref("");
const loading = ref(true);
let disposed = false;
const saveError = ref("");
const oauthPending = ref(false);
const oauthError = ref("");
const oauthIdentity = ref("");
let oauthFlowID = "";
let oauthPollTimer: ReturnType<typeof setInterval> | undefined;
let oauthDeadlineTimer: ReturnType<typeof setTimeout> | undefined;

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
const canCheck = computed(
  () =>
    !busy.value &&
    (selected.value.baseURL || form.baseUrl.trim()) &&
    (selected.value.auth === "optional" ||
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
  () => [form.provider, form.baseUrl, form.apiKey, oauthIdentity.value],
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
  },
);
onMounted(loadStatus);
async function loadStatus() {
  loading.value = true;
  loadError.value = "";
  try {
    const status = await fetchSetupStatus();
    if (disposed) return;
    if (typeof status?.ready !== "boolean")
      throw new Error("Invalid readiness response");
    revision.value = status.revision ?? 0;
    if (status.ready && !changing) {
      markSetupComplete();
      await router.replace({ name: "chat" });
      return;
    }
    if (status.provider) form.provider = status.provider;
    form.model = status.model || selected.value.model;
    form.baseUrl = status.endpoint ?? "";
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
    apiKey: form.apiKey.trim(),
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
  if (!canCheck.value) return;
  const check = (request = new AbortController());
  finding.value = true;
  saveError.value = "";
  try {
    const ids = await fetchSetupModels(draft(), check.signal);
    if (check.signal.aborted) return;
    models.value = ids;
    inferenceRequired.value = false;
    if (ids.length === 1 && !form.model) form.model = ids[0];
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
    if (result.ready !== true) {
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

function clearOAuthPolling() {
  if (oauthPollTimer) clearInterval(oauthPollTimer);
  if (oauthDeadlineTimer) clearTimeout(oauthDeadlineTimer);
  oauthPollTimer = undefined;
  oauthDeadlineTimer = undefined;
}

async function signIn() {
  if (!isAccountProvider.value || oauthPending.value) return;
  const current = ++oauthRevision;
  oauthPending.value = true;
  oauthError.value = "";
  oauthIdentity.value = "";
  try {
    const flow = await startProviderOAuth(form.provider);
    if (current !== oauthRevision) {
      await cancelProviderOAuth(flow.id);
      return;
    }
    oauthFlowID = flow.id;
    oauthPending.value = true;
    await openProviderSignIn(flow.auth_url);
    if (current !== oauthRevision) return;
    const poll = async () => {
      if (!oauthFlowID || current !== oauthRevision) return;
      try {
        const status = await fetchProviderOAuthStatus(oauthFlowID);
        if (status.state === "pending" || current !== oauthRevision) return;
        clearOAuthPolling();
        oauthPending.value = false;
        if (status.state === "complete") {
          oauthIdentity.value =
            status.status?.email || status.status?.org_name || "Connected";
        } else {
          oauthError.value = status.error || "Sign-in did not complete.";
        }
      } catch (error: any) {
        if (current !== oauthRevision) return;
        clearOAuthPolling();
        oauthPending.value = false;
        oauthError.value =
          error?.response?.data?.error ||
          error?.message ||
          "Unable to check sign-in status.";
      }
    };
    await poll();
    if (!oauthPending.value || current !== oauthRevision) return;
    oauthPollTimer = setInterval(() => void poll(), 1500);
    const remaining = Math.max(
      0,
      new Date(flow.expires_at).getTime() - Date.now(),
    );
    oauthDeadlineTimer = setTimeout(() => {
      clearOAuthPolling();
      oauthPending.value = false;
      void cancelSignIn();
      oauthError.value = "Sign-in timed out. Try again.";
    }, remaining);
  } catch (error: any) {
    if (current !== oauthRevision) return;
    oauthPending.value = false;
    oauthError.value =
      error?.response?.data?.error ||
      error?.message ||
      "Unable to start sign-in.";
  }
}

async function cancelSignIn() {
  oauthRevision++;
  clearOAuthPolling();
  oauthPending.value = false;
  const id = oauthFlowID;
  oauthFlowID = "";
  if (id) {
    try {
      await cancelProviderOAuth(id);
    } catch {
      // The loopback flow may already have finished or expired.
    }
  }
}

onBeforeUnmount(() => {
  disposed = true;
  cancelCheck();
  void cancelSignIn();
});
</script>
