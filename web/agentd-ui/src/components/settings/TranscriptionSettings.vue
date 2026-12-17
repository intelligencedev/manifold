<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import type { NamedSecret } from "@/api/secrets";
import {
  cancelSpeechModel,
  downloadSpeechModel,
  fetchSpeechModels,
  removeSpeechModel,
  speechModelError,
  type SpeechModel,
  type SpeechModels,
} from "@/api/speechModels";

const DEFAULT_MODEL = "moonshine-base";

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
  const moonshine = text("engine") === "moonshine";
  return {
    engine: moonshine ? "moonshine" : text("baseURL") ? "custom" : "primary",
    modelDir: text("modelDir"),
    model: moonshine ? "" : text("model"),
    localModel:
      (moonshine && !text("modelDir") && text("model")) || DEFAULT_MODEL,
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
  const { engine, modelDir, model, localModel, baseURL, apiKeySecret } =
    draft.value;
  const folder = engine === "moonshine" ? modelDir.trim() : "";
  emit("save", "stt", {
    engine: engine === "moonshine" ? "moonshine" : "openai",
    modelDir: folder,
    model: engine === "moonshine" ? (folder ? "" : localModel) : model.trim(),
    baseURL: engine === "custom" ? baseURL.trim() : "",
    apiKeySecret: engine === "custom" ? apiKeySecret : "",
  });
}

// App-managed Moonshine models: status, download, cancel and remove.
const catalog = ref<SpeechModels | null>(null);
const busy = ref(false);
const requestError = ref("");
const confirmRemove = ref(false);
let poll: ReturnType<typeof setTimeout> | undefined;
let unmounted = false;

const selected = computed<SpeechModel | undefined>(() =>
  catalog.value?.models.find((m) => m.id === draft.value.localModel),
);
const progress = computed(() => {
  const m = selected.value;
  return m && m.total
    ? Math.min(100, Math.floor((m.received / m.total) * 100))
    : 0;
});
function megabytes(bytes: number): string {
  return `${Math.round(bytes / (1 << 20))} MB`;
}

function schedule() {
  clearTimeout(poll);
  poll = undefined;
  if (unmounted) return;
  if (catalog.value?.models.some((m) => m.state === "downloading")) {
    poll = setTimeout(() => void refresh(), 1000);
  }
}
function apply(next: SpeechModels) {
  catalog.value = next;
  schedule();
}
async function refresh() {
  try {
    apply(await fetchSpeechModels());
    requestError.value = "";
  } catch (error) {
    requestError.value = speechModelError(error);
  }
}
async function act(run: (id: string) => Promise<SpeechModels>) {
  busy.value = true;
  requestError.value = "";
  confirmRemove.value = false;
  try {
    apply(await run(draft.value.localModel));
  } catch (error) {
    requestError.value = speechModelError(error);
  } finally {
    busy.value = false;
  }
}
const download = () => act(downloadSpeechModel);
const cancel = () => act(cancelSpeechModel);
const remove = () => act(removeSpeechModel);

watch(
  () => draft.value.engine,
  (engine) => {
    if (engine === "moonshine" && !catalog.value) void refresh();
  },
);
watch(
  () => draft.value.localModel,
  () => {
    confirmRemove.value = false;
  },
);
onMounted(() => {
  if (draft.value.engine === "moonshine") void refresh();
});
onBeforeUnmount(() => {
  unmounted = true;
  clearTimeout(poll);
});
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
    <template v-if="draft.engine === 'moonshine'">
      <p class="text-xs text-subtle-foreground">
        Recordings stay on this device. The app downloads and verifies the model
        once; chat works without it.
      </p>
      <label v-if="draft.modelDir"
        >Model folder saved by an earlier version
        <input
          class="field"
          v-model="draft.modelDir"
          spellcheck="false"
          data-test="legacy-folder"
        />
        <span class="text-xs text-subtle-foreground"
          >Clear this field and save to use a downloaded model instead.</span
        >
      </label>
      <template v-else>
        <label
          >Model
          <select
            v-model="draft.localModel"
            class="field"
            data-test="local-model"
          >
            <option
              v-for="m in catalog?.models ?? []"
              :key="m.id"
              :value="m.id"
            >
              {{ m.name }} · {{ megabytes(m.total) }}
            </option>
            <option
              v-if="!catalog?.models.some((m) => m.id === draft.localModel)"
              :value="draft.localModel"
            >
              {{ draft.localModel }}
            </option>
          </select>
        </label>
        <div
          class="space-y-2 rounded-md border border-border p-3"
          role="status"
          aria-live="polite"
          data-test="model-status"
        >
          <template v-if="selected?.state === 'ready'">
            <p>Downloaded and verified.</p>
            <div class="flex gap-3">
              <button
                v-if="!confirmRemove"
                type="button"
                class="underline"
                :disabled="busy"
                @click="confirmRemove = true"
              >
                Remove model
              </button>
              <template v-else>
                <span
                  >Delete {{ megabytes(selected.total) }} from this
                  device?</span
                >
                <button
                  type="button"
                  class="underline"
                  :disabled="busy"
                  @click="remove"
                >
                  Remove
                </button>
                <button
                  type="button"
                  class="underline"
                  @click="confirmRemove = false"
                >
                  Keep
                </button>
              </template>
            </div>
          </template>
          <template v-else-if="selected?.state === 'downloading'">
            <p>
              Downloading… {{ progress }}% ({{
                megabytes(selected.received)
              }}
              of {{ megabytes(selected.total) }})
            </p>
            <progress class="w-full" max="100" :value="progress">
              {{ progress }}%
            </progress>
            <button
              type="button"
              class="underline"
              :disabled="busy"
              @click="cancel"
            >
              Cancel download
            </button>
          </template>
          <template v-else-if="selected">
            <p v-if="selected.error" class="text-danger" role="alert">
              {{ selected.error }}
            </p>
            <p v-else>Not downloaded.</p>
            <button
              type="button"
              class="underline"
              :disabled="busy"
              @click="download"
            >
              {{ selected.error ? "Retry download" : "Download" }}
              ({{ megabytes(selected.total) }})
            </button>
          </template>
          <p v-else-if="!requestError">Checking downloaded models…</p>
          <p v-if="requestError" class="text-danger" role="alert">
            {{ requestError }}
          </p>
          <p
            v-if="catalog?.directory"
            class="break-all text-xs text-subtle-foreground"
          >
            Stored in {{ catalog.directory }}
          </p>
        </div>
      </template>
    </template>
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
      data-test="save-transcription"
      :disabled="draft.engine === 'custom' && !draft.baseURL.trim()"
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
