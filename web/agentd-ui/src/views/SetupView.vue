<template>
  <div
    class="native-view mx-auto flex min-h-screen max-w-xl flex-col justify-center gap-8 px-6 py-12"
  >
    <div v-if="!loading && !loadError" class="space-y-2">
      <p
        class="font-mono text-[11px] uppercase tracking-[0.16em] text-faint-foreground"
      >
        Manifold · Step 1 of 1
      </p>
      <h1 class="text-3xl font-semibold text-foreground">Welcome</h1>
      <p class="text-sm text-subtle-foreground">
        Connect an LLM provider to start. Credentials stay on this machine in
        your local config.
      </p>
      <div
        class="pt-2"
        aria-label="Setup progress"
        role="progressbar"
        aria-valuenow="1"
        aria-valuemin="0"
        aria-valuemax="1"
      >
        <div class="h-0.5 w-full bg-border">
          <div class="h-full w-full bg-accent"></div>
        </div>
      </div>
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

    <form v-else class="space-y-5" @submit.prevent="submit">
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
        <div v-if="oauthIdentity" class="mt-2 text-xs text-success-foreground">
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
          type="password"
          autocomplete="off"
          :placeholder="
            form.provider === 'local' || form.provider === 'llamacpp'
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
            type="text"
            :placeholder="modelPlaceholder"
            class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          />
        </div>
        <div class="space-y-1">
          <label
            for="base-url"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Base URL</label
          >
          <input
            id="base-url"
            v-model="form.baseUrl"
            type="url"
            :placeholder="baseUrlPlaceholder"
            class="w-full rounded border border-border/70 bg-surface-muted/60 px-3 py-2 text-sm"
          />
        </div>
      </div>

      <p class="text-xs text-subtle-foreground">
        Memory stays off by default. Enable it later in Settings — embeddings
        only apply once memory is turned on.
      </p>

      <div
        v-if="saveError"
        class="rounded-md border border-danger/60 bg-danger/10 p-3 text-sm text-danger-foreground"
      >
        {{ saveError }}
      </div>

      <button
        type="submit"
        class="w-full rounded bg-accent px-4 py-2.5 text-sm font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
        :disabled="saving || (isAccountProvider && !oauthIdentity)"
      >
        {{ saving ? "Saving…" : "Continue" }}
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
  startProviderOAuth,
  type SetupCompleteRequest,
} from "@/api/client";
import { llmProviderOptions } from "@/constants/llmProviders";
import { openProviderSignIn } from "@/lib/providerSignIn";

const router = useRouter();
const saving = ref(false);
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

const isAccountProvider = computed(
  () =>
    form.provider === "openai-account" || form.provider === "anthropic-account",
);

const modelPlaceholder = computed(() => {
  switch (form.provider) {
    case "anthropic":
    case "anthropic-account":
      return "claude-sonnet-4-6";
    case "google":
      return "gemini-2.5-pro";
    case "openrouter":
      return "openai/gpt-4o-mini";
    case "local":
    case "llamacpp":
      return "local-model";
    default:
      return "gpt-5-mini";
  }
});

const baseUrlPlaceholder = computed(() => {
  switch (form.provider) {
    case "anthropic":
    case "anthropic-account":
      return "https://api.anthropic.com";
    case "google":
      return "https://generativelanguage.googleapis.com/";
    case "openrouter":
      return "https://openrouter.ai/api/v1";
    case "llamacpp":
      return "http://localhost:8080/v1 (required)";
    case "local":
      return "http://localhost:11434/v1";
    case "openai-account":
      return "https://chatgpt.com/backend-api/codex";
    default:
      return "https://api.openai.com/v1";
  }
});

watch(
  () => form.provider,
  () => {
    oauthIdentity.value = "";
    oauthError.value = "";
    void cancelSignIn();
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
    if (status.ready) {
      markSetupComplete();
      await router.replace({ name: "chat" });
      return;
    }
    if (status.provider) form.provider = status.provider;
    if (status.model) form.model = status.model;
  } catch {
    loadError.value =
      "Your settings are unchanged. Retry the local connection or open Diagnostics.";
  } finally {
    loading.value = false;
  }
}

async function submit() {
  if (saving.value || loading.value || loadError.value) return;
  saving.value = true;
  saveError.value = "";
  try {
    const payload: SetupCompleteRequest = {
      provider: form.provider,
      apiKey: form.apiKey.trim(),
      model: form.model.trim() || undefined,
      baseUrl: form.baseUrl.trim() || undefined,
      oauth: isAccountProvider.value,
    };
    const result = await completeSetup(payload);
    if (disposed) return;
    if (result.ready !== true) {
      saveError.value =
        "Setup did not complete. Check the API key and try again.";
      return;
    }
    markSetupComplete();
    await router.replace({ name: "chat" });
  } catch (error: any) {
    saveError.value =
      error?.response?.data?.error || error?.message || "Failed to save setup";
  } finally {
    saving.value = false;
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
  oauthError.value = "";
  oauthIdentity.value = "";
  try {
    const flow = await startProviderOAuth(form.provider);
    oauthFlowID = flow.id;
    oauthPending.value = true;
    await openProviderSignIn(flow.auth_url);
    const poll = async () => {
      if (!oauthFlowID) return;
      try {
        const status = await fetchProviderOAuthStatus(oauthFlowID);
        if (status.state === "pending") return;
        clearOAuthPolling();
        oauthPending.value = false;
        if (status.state === "complete") {
          oauthIdentity.value =
            status.status?.email || status.status?.org_name || "Connected";
        } else {
          oauthError.value = status.error || "Sign-in did not complete.";
        }
      } catch (error: any) {
        clearOAuthPolling();
        oauthPending.value = false;
        oauthError.value =
          error?.response?.data?.error ||
          error?.message ||
          "Unable to check sign-in status.";
      }
    };
    await poll();
    if (!oauthPending.value) return;
    oauthPollTimer = setInterval(() => void poll(), 1500);
    const remaining = Math.max(
      0,
      new Date(flow.expires_at).getTime() - Date.now(),
    );
    oauthDeadlineTimer = setTimeout(() => {
      clearOAuthPolling();
      oauthPending.value = false;
      oauthError.value = "Sign-in timed out. Try again.";
    }, remaining);
  } catch (error: any) {
    oauthPending.value = false;
    oauthError.value =
      error?.response?.data?.error ||
      error?.message ||
      "Unable to start sign-in.";
  }
}

async function cancelSignIn() {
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
  void cancelSignIn();
});
</script>
