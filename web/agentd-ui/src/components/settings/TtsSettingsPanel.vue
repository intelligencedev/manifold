<template>
  <section class="rounded-md border border-border/60 bg-surface-muted/30">
    <header
      class="flex items-start justify-between gap-4 border-b border-border/50 px-4 py-3"
    >
      <div class="min-w-0">
        <h3 class="text-sm font-semibold text-foreground">Text to speech</h3>
        <p class="mt-1 text-xs text-subtle-foreground">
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
      <div class="space-y-1 sm:max-w-md">
        <label for="tts-engine" class="field-label">Engine</label>
        <div class="flex">
          <DropdownSelect
            id="tts-engine"
            :model-value="draft.engine"
            :options="engineOptions"
            class="w-full"
            aria-label="TTS engine"
            @update:model-value="selectEngine"
          />
        </div>
        <p class="text-xs text-subtle-foreground">
          {{ engineDescription }}
        </p>
      </div>

      <!-- Born: a local model directory and one of the voices it ships. Both
           are filled in from server-side discovery, because nobody remembers a
           model path or a voice id from memory. -->
      <template v-if="isBorn">
        <VoiceAssets v-if="isDesktop()" @changed="loadBornInfo" />
        <div class="space-y-1">
          <label for="tts-model-dir" class="field-label">Model directory</label>
          <input
            id="tts-model-dir"
            v-model="draft.modelDir"
            type="text"
            spellcheck="false"
            class="field-input"
            :placeholder="bornInfo.modelDir || '/path/to/supertonic-models'"
          />
          <p v-if="bornStatus" :class="bornStatusClass">{{ bornStatus }}</p>
          <button
            v-if="canUseDiscoveredDir"
            type="button"
            class="rounded border border-border/70 px-2 py-1 text-xs font-semibold text-subtle-foreground hover:border-border"
            @click="useDiscoveredModelDir"
          >
            Use {{ bornInfo.modelDir }}
          </button>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-1">
            <label for="tts-voice-born" class="field-label">Voice</label>
            <div class="flex">
              <DropdownSelect
                id="tts-voice-born"
                v-model="draft.voice"
                :options="bornVoiceOptions"
                class="w-full"
                aria-label="TTS voice"
                :disabled="bornLoading"
              />
            </div>
            <p class="text-xs text-subtle-foreground">
              Read from the model directory's voice_styles.
            </p>
          </div>
          <div class="space-y-1">
            <label for="tts-lang-born" class="field-label">Language</label>
            <div class="flex">
              <DropdownSelect
                id="tts-lang-born"
                v-model="draft.lang"
                :options="languageOptions"
                class="w-full"
                aria-label="TTS language"
              />
            </div>
          </div>
          <div class="space-y-1">
            <label for="tts-steps" class="field-label">Denoising steps</label>
            <input
              id="tts-steps"
              v-model.number="draft.totalSteps"
              type="number"
              min="1"
              max="20"
              class="field-input"
            />
            <p class="text-xs text-subtle-foreground">
              1-20. Higher is slower and cleaner.
            </p>
          </div>
          <div class="space-y-1">
            <label for="tts-speed" class="field-label">Speed</label>
            <input
              id="tts-speed"
              v-model.number="draft.speed"
              type="number"
              min="0.7"
              max="1.6"
              step="0.05"
              class="field-input"
            />
          </div>
        </div>
      </template>

      <!-- Proxy engines: an endpoint, a credential, and whatever voice/model
           names that backend publishes. -->
      <template v-else>
        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-1">
            <label for="tts-base-url" class="field-label">Base URL</label>
            <input
              id="tts-base-url"
              v-model="draft.baseURL"
              @input="draft.apiKeySecret = ''"
              type="url"
              spellcheck="false"
              class="field-input"
              :placeholder="baseUrlPlaceholder"
            />
          </div>
          <div class="space-y-1">
            <label for="tts-api-key-secret" class="field-label"
              >API key secret</label
            >
            <div class="flex">
              <DropdownSelect
                id="tts-api-key-secret"
                v-model="draft.apiKeySecret"
                :options="secretOptions"
                class="w-full"
                aria-label="Named secret for the TTS API key"
                :disabled="namedSecretsLoading"
              />
            </div>
            <p class="text-xs text-subtle-foreground">
              From Settings &gt; Secrets. A local sidecar needs none.
            </p>
          </div>
          <div class="space-y-1">
            <label for="tts-model" class="field-label">Model</label>
            <input
              id="tts-model"
              v-model="draft.model"
              type="text"
              spellcheck="false"
              class="field-input"
              placeholder="gpt-4o-mini-tts"
            />
          </div>
          <div class="space-y-1">
            <label for="tts-voice" class="field-label">Voice</label>
            <input
              id="tts-voice"
              v-model="draft.voice"
              type="text"
              spellcheck="false"
              class="field-input"
              :placeholder="voicePlaceholder"
            />
            <p class="text-xs text-subtle-foreground">
              Whatever the backend calls it. A wrong name comes back as
              &ldquo;Unsupported speakers&rdquo; listing the valid ones.
            </p>
          </div>
          <div class="space-y-1">
            <label for="tts-lang" class="field-label">Language</label>
            <input
              id="tts-lang"
              v-model="draft.lang"
              type="text"
              spellcheck="false"
              class="field-input"
              placeholder="en"
            />
          </div>
        </div>

        <!-- Request fields OpenAI's own API does not define but self-hosted
             OpenAI-compatible servers do. Every server names and types these
             differently (cfg vs cfg_scale vs guidance_scale, seed, temperature,
             exaggeration), so this stays a pass-through table: promoting any of
             them to a named field would be right for one backend and wrong for
             the next. -->
        <div class="space-y-2 border-t border-border/40 pt-3">
          <div class="flex items-center justify-between gap-3">
            <label class="field-label">Extra request parameters</label>
            <button
              type="button"
              class="rounded border border-border/70 px-2 py-1 text-xs font-semibold text-subtle-foreground hover:border-border"
              aria-label="Add extra request parameter"
              @click="addExtraParam"
            >
              Add parameter
            </button>
          </div>
          <p
            v-if="!extraParamRows.length"
            class="text-xs text-faint-foreground"
          >
            None. Add e.g. <code>cfg</code> or <code>seed</code> if this backend
            accepts them.
          </p>
          <div
            v-for="(row, index) in extraParamRows"
            :key="row.id"
            class="flex items-start gap-2"
          >
            <input
              :value="row.key"
              type="text"
              spellcheck="false"
              class="field-input min-w-0 flex-1"
              placeholder="cfg"
              :aria-label="`Extra parameter ${index + 1} name`"
              @input="
                updateExtraParamKey(
                  row.id,
                  ($event.target as HTMLInputElement).value,
                )
              "
            />
            <input
              :value="row.value"
              type="text"
              spellcheck="false"
              class="field-input min-w-0 flex-1"
              placeholder="1.3"
              :aria-label="`Extra parameter ${index + 1} value`"
              @input="
                updateExtraParamValue(
                  row.id,
                  ($event.target as HTMLInputElement).value,
                )
              "
            />
            <button
              type="button"
              class="shrink-0 rounded border border-border/70 px-2 py-1 text-xs text-subtle-foreground hover:border-border"
              :aria-label="`Remove extra parameter ${index + 1}`"
              @click="removeExtraParam(row.id)"
            >
              Remove
            </button>
          </div>
          <p class="text-xs text-subtle-foreground">
            Sent verbatim in the speech request. Numbers, <code>true</code>,
            <code>false</code> and JSON are sent as those types; anything else
            as a string. Fields this panel already sets (voice, model, language,
            response format) cannot be overridden here.
          </p>
        </div>
      </template>

      <div class="space-y-1 border-t border-border/40 pt-3 sm:max-w-md">
        <label for="tts-chunking" class="field-label">Speech chunking</label>
        <div class="flex">
          <DropdownSelect
            id="tts-chunking"
            v-model="draft.streamChunking"
            :options="chunkingOptions"
            class="w-full"
            aria-label="How assistant text is split into speech requests"
          />
        </div>
        <p class="text-xs text-subtle-foreground">
          {{ chunkingDescription }}
        </p>
      </div>

      <label class="flex items-center gap-2 text-sm text-foreground">
        <input
          v-model="draft.defaultEnabled"
          type="checkbox"
          class="h-4 w-4 shrink-0"
        />
        <span>Speak new conversations by default</span>
      </label>

      <!-- The last thing the speech backend actually did. Without it a failed
           utterance is indistinguishable from an assistant with nothing to
           say. -->
      <div
        class="rounded-md border border-border/70 bg-surface-muted/40 p-3 text-xs"
        :class="
          ttsStore.engineStatus === 'error'
            ? 'text-danger-foreground'
            : 'text-subtle-foreground'
        "
      >
        Last speech attempt:
        <span class="font-medium">{{ ttsStore.statusLabel }}</span>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";

import { fetchTtsBornInfo, type TtsBornInfo } from "@/api/tts";
import VoiceAssets from "./VoiceAssets.vue";
import { isDesktop } from "@/lib/native";
import type { NamedSecret } from "@/api/secrets";
import DropdownSelect from "@/components/DropdownSelect.vue";
import { availableLanguages } from "@/lib/tts/supertonic/constants";
import { useTtsStore } from "@/stores/tts";

type TtsConfig = {
  engine: string;
  modelDir: string;
  baseURL: string;
  apiKeySecret: string;
  model: string;
  voice: string;
  lang: string;
  totalSteps: number;
  speed: number;
  defaultEnabled: boolean;
  streamChunking: string;
  extraParams: Record<string, unknown>;
};

/**
 * One editable extra-parameter row. Rows carry a stable id and hold their value
 * as raw text: a map keyed by name would reorder or collide while a name is
 * being typed, and re-serializing the value on every keystroke would fight the
 * user (typing "1." parses to 1, erasing the dot).
 */
type ExtraParamRow = { id: number; key: string; value: string };

const props = defineProps<{
  config: Record<string, unknown>;
  secrets: NamedSecret[];
  secretsLoading?: boolean;
  saving?: boolean;
}>();

defineEmits<{ save: [group: string, value: unknown] }>();

// Born's defaults, applied when switching to it so the engine is usable without
// looking any of them up. They mirror the ranges bornTTSOptions accepts.
const BORN_DEFAULTS = { lang: "en", totalSteps: 5, speed: 1.05 } as const;

const engineOptions = [
  { id: "born", label: "Local (born) — in-process, no network", value: "born" },
  {
    id: "openai",
    label: "OpenAI-compatible endpoint",
    value: "openai",
  },
  {
    id: "supertonic",
    label: "Supertonic sidecar",
    value: "supertonic",
  },
];

const chunkingOptions = [
  {
    id: "sentence",
    label: "Sentence by sentence (starts speaking sooner)",
    value: "sentence",
  },
  {
    id: "message",
    label: "Whole message at once (one voice throughout)",
    value: "message",
  },
];

const CHUNKING_DESCRIPTIONS: Record<string, string> = {
  sentence:
    "Each sentence is spoken as it arrives. Right for engines whose voice is a fixed style (born, supertonic).",
  message:
    "Waits for the complete reply, then sends it as one request. Needed for backends that re-generate the voice per request, where sentences otherwise drift between voices — speech starts only once the reply is finished.",
};

const ENGINE_DESCRIPTIONS: Record<string, string> = {
  born: "Runs on this machine in pure Go. No endpoint or credential — just a Supertonic model directory.",
  openai:
    "Proxies to any OpenAI-compatible /v1/audio/speech (OpenAI, OpenRouter, a self-hosted server).",
  supertonic:
    "Use an existing Supertonic provider. For local playback, select the built-in engine.",
};

const ttsStore = useTtsStore();
const draft = ref<TtsConfig>(readConfig());
// Declared before the rows it numbers: readExtraParamRows() runs during setup.
let nextExtraParamID = 0;
const extraParamRows = ref<ExtraParamRow[]>(readExtraParamRows());
const bornInfo = ref<TtsBornInfo>({
  modelDir: "",
  source: "",
  voices: [],
  ready: false,
});
const bornLoading = ref(false);

watch(() => props.config, resetDraft, { deep: true });

function resetDraft() {
  draft.value = readConfig();
  extraParamRows.value = readExtraParamRows();
}

function savedExtraParams(): Record<string, unknown> {
  const source = (props.config?.tts ?? {}) as Record<string, unknown>;
  return isPlainObject(source.extraParams) ? source.extraParams : {};
}

function readExtraParamRows(): ExtraParamRow[] {
  return Object.entries(savedExtraParams()).map(([key, value]) => ({
    id: nextExtraParamID++,
    key,
    value: formatExtraParamValue(value),
  }));
}

/**
 * Rebuilds draft.extraParams from the rows. Unnamed rows are skipped rather
 * than saved under "", so a half-typed row never reaches the backend; a
 * duplicate name keeps the last row, matching how the object would collapse
 * anyway.
 */
function syncExtraParams() {
  const next: Record<string, unknown> = {};
  for (const row of extraParamRows.value) {
    const key = row.key.trim();
    if (key) next[key] = parseExtraParamValue(row.value);
  }
  draft.value.extraParams = next;
}

function addExtraParam() {
  extraParamRows.value = [
    ...extraParamRows.value,
    { id: nextExtraParamID++, key: "", value: "" },
  ];
}

function removeExtraParam(id: number) {
  extraParamRows.value = extraParamRows.value.filter((row) => row.id !== id);
  syncExtraParams();
}

function updateExtraParamKey(id: number, key: string) {
  const row = extraParamRows.value.find((candidate) => candidate.id === id);
  if (!row) return;
  row.key = key;
  syncExtraParams();
}

function updateExtraParamValue(id: number, value: string) {
  const row = extraParamRows.value.find((candidate) => candidate.id === id);
  if (!row) return;
  row.value = value;
  syncExtraParams();
}

function readConfig(): TtsConfig {
  const source = (props.config?.tts ?? {}) as Record<string, unknown>;
  const text = (key: string) =>
    typeof source[key] === "string" ? (source[key] as string) : "";
  const engine = text("engine") || "openai";
  return {
    engine,
    modelDir: text("modelDir"),
    baseURL: text("baseURL"),
    apiKeySecret: text("apiKeySecret"),
    model: text("model"),
    voice: text("voice"),
    lang: text("lang"),
    totalSteps: Number(source.totalSteps) || 0,
    speed: Number(source.speed) || 0,
    defaultEnabled: Boolean(source.defaultEnabled),
    streamChunking:
      source.streamChunking === "message" ? "message" : "sentence",
    extraParams: isPlainObject(source.extraParams) ? source.extraParams : {},
  };
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** Renders a stored value back into the text the user would have typed. */
function formatExtraParamValue(value: unknown): string {
  return typeof value === "string" ? value : (JSON.stringify(value) ?? "");
}

/**
 * Types a typed-in value the way the backend expects it: a server wanting an
 * integer seed rejects "42". JSON covers numbers, booleans, null, arrays and
 * objects; anything else is meant as a string.
 */
function parseExtraParamValue(text: string): unknown {
  const trimmed = text.trim();
  if (!trimmed) return "";
  try {
    return JSON.parse(trimmed);
  } catch {
    return text;
  }
}

const isBorn = computed(() => draft.value.engine === "born");
const namedSecretsLoading = computed(() => Boolean(props.secretsLoading));
const engineDescription = computed(
  () => ENGINE_DESCRIPTIONS[draft.value.engine] ?? "",
);
const chunkingDescription = computed(
  () => CHUNKING_DESCRIPTIONS[draft.value.streamChunking] ?? "",
);
const baseUrlPlaceholder = computed(() =>
  draft.value.engine === "supertonic"
    ? "http://127.0.0.1:8890/v1"
    : "https://api.openai.com/v1",
);
const voicePlaceholder = computed(() =>
  draft.value.engine === "supertonic" ? "M1" : "alloy",
);

const languageOptions = computed(() =>
  availableLanguages.map((code) => ({ id: code, label: code, value: code })),
);

const bornVoiceOptions = computed(() => {
  const options = bornInfo.value.voices.map((voice) => ({
    id: voice,
    label: voice,
    value: voice,
  }));
  // A voice the model directory does not ship stays selectable rather than
  // being silently swapped: dropping it would rewrite config on save.
  const selected = draft.value.voice.trim();
  if (selected && !options.some((option) => option.value === selected)) {
    options.unshift({
      id: selected,
      label: `${selected} (not in this model directory)`,
      value: selected,
    });
  }
  if (!options.length) {
    options.push({ id: "", label: "No voices found", value: "" });
  }
  return options;
});

const secretOptions = computed(() => {
  const options = [
    { id: "", label: "None", value: "" },
    ...props.secrets
      .filter((secret) => secret.name)
      .map((secret) => ({
        id: secret.name,
        label: secret.description
          ? `${secret.name} — ${secret.description}`
          : secret.name,
        value: secret.name,
      })),
  ];
  const selected = draft.value.apiKeySecret.trim();
  if (selected && !options.some((option) => option.value === selected)) {
    options.push({
      id: selected,
      label: `${selected} (missing secret)`,
      value: selected,
    });
  }
  return options;
});

const canUseDiscoveredDir = computed(
  () =>
    bornInfo.value.ready &&
    Boolean(bornInfo.value.modelDir) &&
    draft.value.modelDir.trim() !== bornInfo.value.modelDir,
);

const bornStatus = computed(() => {
  if (bornLoading.value) return "Looking for a model directory…";
  if (bornInfo.value.problem) return bornInfo.value.problem;
  if (!bornInfo.value.ready) {
    return "No Supertonic model directory found. Download voices or choose an existing folder.";
  }
  const count = bornInfo.value.voices.length;
  return bornInfo.value.source === "discovered"
    ? `Found a model directory with ${count} voices at ${bornInfo.value.modelDir}.`
    : `${count} voices available.`;
});

const bornStatusClass = computed(() =>
  !bornLoading.value && (bornInfo.value.problem || !bornInfo.value.ready)
    ? "text-xs text-danger-foreground"
    : "text-xs text-subtle-foreground",
);

function useDiscoveredModelDir() {
  draft.value.modelDir = bornInfo.value.modelDir;
  applyBornDefaults({ replaceForeignVoice: true });
}

/**
 * Fills in what born needs and the operator cannot be expected to recall: the
 * model path found on disk, a voice that directory ships, and the
 * language/step/speed defaults. Only blank fields are filled, so opening the
 * panel never rewrites a saved value.
 *
 * `replaceForeignVoice` is for an explicit switch *to* born, where the voice on
 * record belongs to the engine being left behind ("alloy" means nothing to
 * born). Merely opening the panel does not take that liberty: an unrecognized
 * voice stays put and the dropdown flags it instead.
 */
function applyBornDefaults({ replaceForeignVoice = false } = {}) {
  const next = draft.value;
  if (!next.modelDir.trim() && bornInfo.value.ready) {
    next.modelDir = bornInfo.value.modelDir;
  }
  const voiceUnusable =
    !next.voice.trim() ||
    (replaceForeignVoice && !bornInfo.value.voices.includes(next.voice));
  if (voiceUnusable) next.voice = bornInfo.value.voices[0] ?? "M1";
  if (!next.lang.trim()) next.lang = BORN_DEFAULTS.lang;
  if (!next.totalSteps) next.totalSteps = BORN_DEFAULTS.totalSteps;
  if (!next.speed) next.speed = BORN_DEFAULTS.speed;
}

async function selectEngine(engine: string) {
  draft.value.engine = engine;
  if (engine !== "born") return;
  await loadBornInfo();
  applyBornDefaults({ replaceForeignVoice: true });
}

async function loadBornInfo() {
  bornLoading.value = true;
  try {
    bornInfo.value = await fetchTtsBornInfo();
  } catch (error) {
    console.warn("Failed to inspect the born model directory:", error);
    bornInfo.value = {
      modelDir: "",
      source: "",
      voices: [],
      ready: false,
      problem: "Could not reach the server to look for a model directory.",
    };
  } finally {
    bornLoading.value = false;
  }
}

// Already on born: fill the blanks on open too, not only when the engine is
// re-picked. Opening a born config with an empty model directory and saving it
// unchanged is exactly how you end up with a server that 503s on every
// utterance, which reaches the user as silence in chat.
if (draft.value.engine === "born") {
  void loadBornInfo().then(() => applyBornDefaults());
}
</script>
