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
      </template>

      <label
        class="flex items-center gap-2 border-t border-border/40 pt-3 text-sm text-foreground"
      >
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
};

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

const ENGINE_DESCRIPTIONS: Record<string, string> = {
  born: "Runs on this machine in pure Go. No endpoint or credential — just a Supertonic model directory.",
  openai:
    "Proxies to any OpenAI-compatible /v1/audio/speech (OpenAI, OpenRouter, a self-hosted server).",
  supertonic:
    "Proxies to the Python Supertonic sidecar; point the base URL at it, e.g. http://127.0.0.1:8890/v1.",
};

const ttsStore = useTtsStore();
const draft = ref<TtsConfig>(readConfig());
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
  };
}

const isBorn = computed(() => draft.value.engine === "born");
const namedSecretsLoading = computed(() => Boolean(props.secretsLoading));
const engineDescription = computed(
  () => ENGINE_DESCRIPTIONS[draft.value.engine] ?? "",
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
    return "No Supertonic model directory found. Download one (onnx/ + voice_styles/) and give its path here.";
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
  if (voiceUnusable) next.voice = bornInfo.value.voices[0] ?? next.voice;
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
