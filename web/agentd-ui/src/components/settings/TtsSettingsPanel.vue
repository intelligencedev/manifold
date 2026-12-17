<template>
  <section class="rounded-md border border-border/60 bg-surface-muted/30">
    <header
      class="flex items-start justify-between gap-4 border-b border-border/50 px-4 py-3"
    >
      <div class="min-w-0">
        <h3 class="text-sm font-semibold text-foreground">Text to speech</h3>
        <p class="mt-1 text-xs text-subtle-foreground">
          Connects to an OpenAI-compatible <code>/audio/speech</code> service.
          Every speech setting lives here — clients hold none of their own.
        </p>
      </div>
      <button
        type="button"
        class="shrink-0 rounded bg-accent px-3 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
        :disabled="saving"
        @click="$emit('save', 'tts', draft)"
      >
        Save Text to speech
      </button>
    </header>

    <div class="space-y-4 p-4">
      <div class="grid gap-4 sm:grid-cols-2">
        <div class="space-y-1">
          <label for="tts-base-url" class="field-label">Base URL</label>
          <input
            id="tts-base-url"
            v-model="draft.baseURL"
            type="text"
            placeholder="http://127.0.0.1:8890/v1"
            class="field-input"
          />
          <p class="text-xs text-subtle-foreground">
            Requests go to <code>{baseURL}/audio/speech</code>. Leave blank to
            borrow the orchestrator's provider when it has a key.
          </p>
        </div>
        <div class="space-y-1">
          <label for="tts-api-key-secret" class="field-label">
            API key secret
          </label>
          <div class="flex">
            <DropdownSelect
              id="tts-api-key-secret"
              v-model="draft.apiKeySecret"
              :options="secretOptions"
              class="w-full"
              aria-label="TTS API key secret"
            />
          </div>
          <p class="text-xs text-subtle-foreground">
            From Settings &gt; Secrets. A local speech service needs none.
          </p>
        </div>
        <div class="space-y-1">
          <label for="tts-model" class="field-label">Model</label>
          <input
            id="tts-model"
            v-model="draft.model"
            type="text"
            placeholder="tts-1"
            class="field-input"
          />
        </div>
        <div class="space-y-1">
          <label for="tts-voice" class="field-label">Voice</label>
          <input
            id="tts-voice"
            v-model="draft.voice"
            type="text"
            placeholder="alloy"
            class="field-input"
          />
        </div>
        <div class="space-y-1">
          <label for="tts-lang" class="field-label">Language</label>
          <input
            id="tts-lang"
            v-model="draft.lang"
            type="text"
            placeholder="en"
            class="field-input"
          />
          <p class="text-xs text-subtle-foreground">
            Optional language hint forwarded when set.
          </p>
        </div>
      </div>

      <!-- Pass-through body fields for self-hosted OpenAI-compatible servers
           (sampling controls like cfg, seed, instructions). They have no fixed
           names across servers, so they live as a small key/value table rather
           than dedicated fields. -->
      <div class="space-y-2 border-t border-border/50 pt-4">
        <div class="flex items-start justify-between gap-4">
          <div class="min-w-0">
            <div class="field-label">Extra request parameters</div>
            <p class="text-xs text-subtle-foreground">
              Merged into the JSON body sent to <code>/audio/speech</code>.
              Numbers, booleans, and JSON arrays/objects keep their type;
              everything else is sent as a string. Managed fields (input, voice,
              model, lang, response_format) cannot be overridden.
            </p>
          </div>
          <button
            type="button"
            class="shrink-0 rounded border border-border/70 px-2.5 py-1 text-xs font-medium text-foreground hover:bg-surface-muted"
            aria-label="Add extra request parameter"
            @click="addExtraRow"
          >
            Add parameter
          </button>
        </div>

        <p v-if="!extraRows.length" class="text-xs text-faint-foreground">
          None. Add e.g. <code>cfg</code> or <code>seed</code> if your TTS
          server expects sampling parameters.
        </p>
        <div v-else class="space-y-2">
          <div
            v-for="(row, index) in extraRows"
            :key="row.id"
            class="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] items-center gap-2"
          >
            <input
              :value="row.key"
              type="text"
              spellcheck="false"
              class="field-input font-mono text-xs"
              placeholder="parameter name"
              :aria-label="`Extra parameter ${index + 1} name`"
              @input="
                setExtraRowKey(
                  row.id,
                  ($event.target as HTMLInputElement).value,
                )
              "
            />
            <input
              :value="row.value"
              type="text"
              spellcheck="false"
              class="field-input font-mono text-xs"
              placeholder="value (e.g. 1.3 or 42)"
              :aria-label="`Extra parameter ${index + 1} value`"
              @input="
                setExtraRowValue(
                  row.id,
                  ($event.target as HTMLInputElement).value,
                )
              "
            />
            <button
              type="button"
              class="rounded border border-border/70 px-2 py-1.5 text-xs text-subtle-foreground hover:text-foreground"
              :aria-label="`Remove extra parameter ${index + 1}`"
              @click="removeExtraRow(row.id)"
            >
              Remove
            </button>
          </div>
        </div>
      </div>

      <div class="space-y-3 border-t border-border/50 pt-4">
        <div class="space-y-1 sm:max-w-md">
          <label for="tts-stream-chunking" class="field-label">
            Speech chunking
          </label>
          <div class="flex">
            <DropdownSelect
              id="tts-stream-chunking"
              v-model="draft.streamChunking"
              :options="chunkingOptions"
              class="w-full"
              aria-label="TTS speech chunking"
            />
          </div>
          <p class="text-xs text-subtle-foreground">
            {{ chunkingDescription }}
          </p>
        </div>

        <label class="flex items-start gap-2.5 text-xs text-foreground">
          <input
            id="tts-default-enabled"
            v-model="draft.defaultEnabled"
            type="checkbox"
            class="mt-0.5 rounded border-border"
          />
          <span>
            <span class="font-medium">Speak new conversations by default</span>
            <span class="block text-subtle-foreground">
              Individual conversations can still be muted or unmuted from the
              chat header.
            </span>
          </span>
        </label>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";

import DropdownSelect from "@/components/DropdownSelect.vue";
import type { DropdownOption } from "@/types/dropdown";

type SecretSummary = { name: string; description?: string };

type TtsDraft = {
  engine: string;
  baseURL: string;
  apiKeySecret: string;
  model: string;
  voice: string;
  lang: string;
  defaultEnabled: boolean;
  streamChunking: "sentence" | "message";
  extraParams: Record<string, unknown>;
};

type ExtraParamRow = {
  id: number;
  key: string;
  value: string;
};

const props = defineProps<{
  config: Record<string, unknown>;
  secrets: SecretSummary[];
  saving?: boolean;
}>();

defineEmits<{
  (event: "save", group: string, value: TtsDraft): void;
}>();

const chunkingOptions: DropdownOption[] = [
  { id: "sentence", label: "Per sentence (lower latency)" },
  { id: "message", label: "Whole message (consistent voice)" },
];

function readConfig(): TtsDraft {
  const tts = (props.config?.tts as Record<string, unknown> | undefined) ?? {};
  const chunking =
    tts.streamChunking === "message" || tts.streamChunking === "sentence"
      ? tts.streamChunking
      : "sentence";
  const rawExtra = tts.extraParams;
  const extraParams =
    rawExtra && typeof rawExtra === "object" && !Array.isArray(rawExtra)
      ? { ...(rawExtra as Record<string, unknown>) }
      : {};
  return {
    engine: "openai",
    baseURL: typeof tts.baseURL === "string" ? tts.baseURL : "",
    apiKeySecret: typeof tts.apiKeySecret === "string" ? tts.apiKeySecret : "",
    model: typeof tts.model === "string" ? tts.model : "",
    voice: typeof tts.voice === "string" ? tts.voice : "",
    lang: typeof tts.lang === "string" ? tts.lang : "",
    defaultEnabled: Boolean(tts.defaultEnabled),
    streamChunking: chunking,
    extraParams,
  };
}

let nextRowId = 1;
const extraRows = ref<ExtraParamRow[]>([]);

function formatExtraValue(value: unknown): string {
  if (typeof value === "string") return value;
  try {
    return JSON.stringify(value);
  } catch {
    return String(value ?? "");
  }
}

function parseExtraValue(raw: string): unknown {
  const trimmed = raw.trim();
  if (trimmed === "") return "";
  try {
    return JSON.parse(trimmed);
  } catch {
    return raw;
  }
}

function rowsFromMap(map: Record<string, unknown>): ExtraParamRow[] {
  return Object.entries(map).map(([key, value]) => ({
    id: nextRowId++,
    key,
    value: formatExtraValue(value),
  }));
}

function syncExtraParams() {
  const out: Record<string, unknown> = {};
  for (const row of extraRows.value) {
    const key = row.key.trim();
    if (!key) continue;
    out[key] = parseExtraValue(row.value);
  }
  draft.extraParams = out;
}

function addExtraRow() {
  extraRows.value.push({ id: nextRowId++, key: "", value: "" });
}

function removeExtraRow(id: number) {
  extraRows.value = extraRows.value.filter((row) => row.id !== id);
  syncExtraParams();
}

function setExtraRowKey(id: number, key: string) {
  const row = extraRows.value.find((item) => item.id === id);
  if (!row) return;
  row.key = key;
  syncExtraParams();
}

function setExtraRowValue(id: number, value: string) {
  const row = extraRows.value.find((item) => item.id === id);
  if (!row) return;
  row.value = value;
  syncExtraParams();
}

const draft = reactive<TtsDraft>(readConfig());
extraRows.value = rowsFromMap(draft.extraParams);

watch(
  () => props.config?.tts,
  () => {
    Object.assign(draft, readConfig());
    extraRows.value = rowsFromMap(draft.extraParams);
  },
  { deep: true },
);

const chunkingDescription = computed(() => {
  if (draft.streamChunking === "message") {
    return "Waits for the full reply and sends it in one request. Slower to start, but keeps voice and prosody steady on backends that vary between calls.";
  }
  return "Speaks each sentence as soon as it arrives. Lowest latency; best for hosted providers and models with a fixed voice embedding.";
});

const secretOptions = computed<DropdownOption[]>(() => {
  const opts: DropdownOption[] = [{ id: "", label: "None" }];
  const seen = new Set<string>();
  for (const secret of props.secrets) {
    seen.add(secret.name);
    opts.push({
      id: secret.name,
      label: secret.description
        ? `${secret.name} — ${secret.description}`
        : secret.name,
    });
  }
  // Keep a saved reference visible if the secret was deleted, so opening the
  // panel never silently clears it.
  if (draft.apiKeySecret && !seen.has(draft.apiKeySecret)) {
    opts.push({
      id: draft.apiKeySecret,
      label: `${draft.apiKeySecret} (missing from Secrets)`,
    });
  }
  return opts;
});
</script>

<style scoped>
.field-label {
  display: block;
  font-size: 0.75rem;
  font-weight: 500;
  color: rgb(var(--color-foreground));
}

.field-input {
  width: 100%;
  border-radius: 0.375rem;
  border: 1px solid rgb(var(--color-border) / 0.7);
  background: rgb(var(--color-surface));
  padding: 0.375rem 0.625rem;
  font-size: 0.875rem;
  color: rgb(var(--color-foreground));
}
</style>
