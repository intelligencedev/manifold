<script setup lang="ts">
import { ref, watch } from "vue";
import type { NamedSecret } from "@/api/secrets";

const props = defineProps<{
  config: Record<string, unknown>;
  secrets: NamedSecret[];
  saving?: boolean;
}>();
const emit = defineEmits<{ save: [group: string, value: unknown] }>();
function read() {
  const value = (props.config?.stt ?? {}) as Record<string, unknown>;
  const text = (key: string) =>
    typeof value[key] === "string" ? value[key] : "";
  return {
    engine:
      text("engine") === "moonshine"
        ? "moonshine"
        : text("baseURL")
          ? "custom"
          : "primary",
    modelDir: text("modelDir"),
    model: text("model"),
    baseURL: text("baseURL"),
    apiKeySecret: text("apiKeySecret"),
  };
}
const draft = ref(read());
watch(
  () => props.config?.stt,
  () => {
    draft.value = read();
  },
);
function save() {
  const { engine, modelDir, model, baseURL, apiKeySecret } = draft.value;
  emit("save", "stt", {
    engine: engine === "moonshine" ? "moonshine" : "openai",
    modelDir: engine === "moonshine" ? modelDir.trim() : "",
    model: engine === "moonshine" ? "" : model.trim(),
    baseURL: engine === "custom" ? baseURL.trim() : "",
    apiKeySecret: engine === "custom" ? apiKeySecret : "",
  });
}
</script>
<template>
  <fieldset
    class="space-y-3 rounded-lg border border-border p-4 text-sm"
    :disabled="saving"
  >
    <legend class="font-semibold">Speech to text</legend>
    <label
      >Transcription engine
      <select v-model="draft.engine" class="field">
        <option value="primary">Current chat provider</option>
        <option value="custom">Separate OpenAI-compatible endpoint</option>
        <option value="moonshine">Moonshine on this device</option>
      </select>
    </label>
    <label v-if="draft.engine === 'moonshine'"
      >Moonshine model folder
      <input
        class="field"
        v-model="draft.modelDir"
        placeholder="Full path to installed models"
        spellcheck="false"
      />
    </label>
    <template v-else>
      <p class="text-xs text-subtle-foreground">
        Voice recordings will be sent to this provider for transcription. The
        microphone test stays local.
      </p>
      <template v-if="draft.engine === 'custom'">
        <label
          >Endpoint
          <input
            class="field"
            type="url"
            v-model="draft.baseURL"
            placeholder="https://…"
            @input="draft.apiKeySecret = ''"
            spellcheck="false"
          />
        </label>
        <label
          >Credential
          <select class="field" v-model="draft.apiKeySecret">
            <option value="">No credential</option>
            <option
              v-if="
                draft.apiKeySecret &&
                !secrets.some((s) => s.name === draft.apiKeySecret)
              "
              :value="draft.apiKeySecret"
              disabled
            >
              {{ draft.apiKeySecret }} (unavailable)
            </option>
            <option v-for="s in secrets" :key="s.name" :value="s.name">
              {{ s.name }}
            </option>
          </select>
        </label>
      </template>
      <label
        >Model
        <input
          v-model="draft.model"
          class="field"
          placeholder="gpt-4o-mini-transcribe"
        />
      </label>
    </template>
    <button
      type="button"
      class="text-sm font-medium underline"
      @click="save"
      :disabled="
        draft.engine === 'moonshine'
          ? !draft.modelDir.trim()
          : draft.engine === 'custom' && !draft.baseURL.trim()
      "
    >
      Save transcription
    </button>
  </fieldset>
</template>
<style scoped>
label {
  display: block;
}
.field {
  display: block;
  width: 100%;
  padding: 0.375rem 0.5rem;
  margin-top: 0.25rem;
  border: 1px solid var(--color-border);
  border-radius: 0.375rem;
  background: var(--color-surface);
}
</style>
