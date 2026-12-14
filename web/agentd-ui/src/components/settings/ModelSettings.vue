<script setup lang="ts">
import { computed, ref, watch } from "vue";
import type { AgentdSettings } from "@/api/client";
import { apiClient } from "@/api/client";
import { llmProviderOptions } from "@/constants/llmProviders";
import { confirmDialog } from "@/composables/dialogs";

const props = defineProps<{ settings: AgentdSettings; saving: boolean }>();
const emit = defineEmits<{
  change: [];
  disconnected: [previous: number, revision: number];
  section: [name: "general" | "summarization" | "embeddings" | "integrations"];
}>();
const busy = ref(false);
const error = ref("");
const label = computed(
  () =>
    llmProviderOptions.find((opt) => opt.value === props.settings.llmProvider)
      ?.label,
);
const summary = computed(() => {
  const s = props.settings;
  if (!s.summaryEnabled) return "Off";
  if (
    s.summaryApiKeySecret ||
    (s.summaryModel && s.summaryModel !== s.llmModel) ||
    (s.summaryProvider && s.summaryProvider !== s.llmProvider) ||
    (s.summaryUrl && s.summaryUrl !== s.llmBaseUrl)
  )
    return s.summaryModel || "Custom provider";
  return "Primary model";
});
watch(
  () => props.settings.settingsRevision,
  () => {
    error.value = "";
  },
);
async function disconnect() {
  const revision = props.settings.providerRevision;
  if (!revision || busy.value || props.saving) return;
  busy.value = true;
  error.value = "";
  try {
    const confirmed = await confirmDialog(
      "Chat and background work can use this provider until you quit Manifold. Reopen the app to choose a provider. The previous encrypted settings remain available for recovery until your next settings change. Subscription accounts stay signed in.",
      {
        title: "Disconnect the primary model?",
        confirmLabel: "Confirm disconnect",
      },
    );
    if (!confirmed) return;
    if (revision !== props.settings.providerRevision) {
      error.value =
        "Settings changed. Review the current provider and try again.";
      return;
    }
    const { data } = await apiClient.post<{ revision: number }>(
      "/settings/provider/disconnect",
      { revision },
    );
    if (data?.revision !== revision + 1) throw new Error();
    emit("disconnected", revision, data.revision);
  } catch (e) {
    const status = (e as { response?: { status?: number } })?.response?.status;
    error.value =
      status === 409
        ? "Settings changed. Reload Settings before disconnecting."
        : "Could not confirm the change. Reopen Settings to check the provider.";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <fieldset class="space-y-4" :disabled="busy || saving">
    <legend class="text-sm font-semibold text-foreground">Primary model</legend>
    <dl class="grid gap-3 text-sm sm:grid-cols-2">
      <div>
        <dt class="text-subtle-foreground">Provider</dt>
        <dd>{{ label || "Choose a provider" }}</dd>
      </div>
      <div>
        <dt class="text-subtle-foreground">Model</dt>
        <dd class="break-words">{{ settings.llmModel || "Choose a model" }}</dd>
      </div>
    </dl>
    <p v-if="settings.disconnectPending" role="status" class="text-sm">
      Disconnect scheduled. Quit Manifold to stop using this provider. Closing
      the window keeps it active.
    </p>
    <p v-else-if="!settings.providerRevision" class="text-sm">
      Verify the endpoint and model to use this provider.
    </p>
    <p v-if="error" role="alert" class="text-sm text-danger">{{ error }}</p>
    <div class="flex flex-wrap gap-3">
      <button
        type="button"
        class="rounded bg-accent px-4 py-2 text-sm font-semibold text-accent-foreground"
        @click="emit('change')"
      >
        {{
          settings.providerRevision || settings.disconnectPending
            ? "Change provider"
            : "Connect a provider"
        }}
      </button>
      <button
        v-if="settings.providerRevision && !settings.disconnectPending"
        type="button"
        class="rounded border border-border px-4 py-2 text-sm"
        @click="disconnect"
      >
        Disconnect on quit
      </button>
    </div>
    <p class="text-xs text-subtle-foreground">
      Changing the primary model updates chat after verification. Specialists
      can use their own providers. Image descriptions use the calling model by
      default.
    </p>
    <div class="divide-y divide-border rounded border border-border text-sm">
      <button
        type="button"
        class="flex w-full justify-between gap-4 p-3 text-left"
        @click="emit('section', 'summarization')"
      >
        Summarization
        <span class="break-all text-subtle-foreground">{{ summary }}</span>
      </button>
      <button
        type="button"
        class="flex w-full justify-between gap-4 p-3 text-left"
        @click="emit('section', 'embeddings')"
      >
        Embeddings and reranking
        <span class="break-all text-subtle-foreground"
          >{{ settings.embedModel || "No embedding model" }} ·
          {{
            settings.rerankEnabled
              ? settings.rerankModel || "Custom reranker"
              : "Reranking off"
          }}</span
        >
      </button>
      <button
        type="button"
        class="flex w-full justify-between gap-4 p-3 text-left"
        @click="emit('section', 'integrations')"
      >
        Speech
        <span class="text-subtle-foreground">Transcription and playback</span>
      </button>
      <button
        type="button"
        class="flex w-full justify-between gap-4 p-3 text-left"
        @click="emit('section', 'general')"
      >
        Subscription accounts
        <span class="text-subtle-foreground">Sign in or out</span>
      </button>
    </div>
  </fieldset>
</template>
