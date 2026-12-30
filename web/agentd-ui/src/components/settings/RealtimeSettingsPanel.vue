<template>
  <section class="space-y-6 pb-8">
    <div
      class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border/70 bg-surface-muted/35 p-4"
    >
      <div class="space-y-1">
        <h3 class="text-sm font-semibold text-foreground">
          Default Realtime engine
        </h3>
        <p class="text-xs text-subtle-foreground">
          Choose between Manifold's cascaded voice pipeline (STT → Agent → TTS,
          including Anthropic Claude) or a native full-duplex multimodal model.
          Changes apply on the next call without restarting.
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <span
          v-if="dirty"
          class="text-xs font-medium text-warning"
        >Unsaved changes</span>
        <span
          v-if="saveError"
          role="alert"
          class="text-xs font-medium text-danger"
        >{{ saveError }}</span>
        <span
          v-else-if="saveSuccess"
          role="status"
          class="text-xs font-medium text-success"
        >{{ saveSuccess }}</span>
        <button
          type="button"
          class="rounded border border-border/70 px-3 py-2 text-xs font-semibold hover:border-border disabled:opacity-50"
          :disabled="loading || saving"
          @click="load"
        >
          Reload
        </button>
        <button
          type="button"
          class="rounded bg-accent px-4 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
          :disabled="loading || saving"
          @click="save"
        >
          {{ saving ? "Saving…" : "Save Realtime Settings" }}
        </button>
      </div>
    </div>

    <div
      v-if="loadError"
      role="alert"
      class="rounded-md border border-danger/60 bg-danger/10 p-3 text-sm text-danger"
    >
      {{ loadError }}
    </div>

    <div class="grid gap-4 sm:grid-cols-2">
      <div class="space-y-1">
        <label for="realtime-default-mode" class="field-label">Default mode</label>
        <select
          id="realtime-default-mode"
          v-model="draft.mode"
          class="field-input"
        >
          <option value="cascaded">Cascaded (STT + Agent + TTS)</option>
          <option value="native" :disabled="draft.profiles.length === 0">
            Native Full-Duplex Multimodal
          </option>
        </select>
      </div>

      <div class="space-y-1">
        <label for="realtime-active-profile" class="field-label">
          Default native profile
        </label>
        <select
          id="realtime-active-profile"
          v-model="draft.activeProfileId"
          class="field-input"
          :disabled="draft.profiles.length === 0"
        >
          <option value="">None</option>
          <option
            v-for="profile in draft.profiles"
            :key="profile.id"
            :value="profile.id"
          >
            {{ profile.name || profile.id }} ({{ adapterLabel(profile.adapter) }})
          </option>
        </select>
      </div>
    </div>

    <div class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-semibold text-foreground">
            Full-duplex multimodal profiles
          </h3>
          <p class="text-xs text-subtle-foreground">
            Add local <code>llama.cpp-omni</code> servers (MiniCPM-o) or cloud
            realtime endpoints (OpenAI Realtime, OpenRouter Realtime, Gemini Live).
          </p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button
            v-for="adapter in adapters"
            :key="adapter.id"
            type="button"
            class="rounded border border-border/80 bg-surface px-2.5 py-1.5 text-xs font-medium text-foreground hover:border-accent/60 hover:bg-surface-muted/60"
            @click="addProfileFromAdapter(adapter)"
          >
            + {{ shortAdapterName(adapter.id) }}
          </button>
        </div>
      </div>

      <div
        v-if="draft.profiles.length === 0"
        class="rounded-lg border border-dashed border-border/70 p-6 text-center text-sm text-muted-foreground"
      >
        No native full-duplex profiles yet. Add a preset above (for example
        <strong>+ MiniCPM-o (llama.cpp-omni)</strong>) to configure one.
      </div>

      <article
        v-for="(profile, index) in draft.profiles"
        :key="profile.id"
        class="rounded-lg border border-border/70 bg-surface-muted/25 p-4 space-y-4"
      >
        <header class="flex flex-wrap items-center justify-between gap-2 border-b border-border/50 pb-3">
          <div class="flex items-center gap-2">
            <span class="text-sm font-semibold text-foreground">
              {{ profile.name || "Untitled profile" }}
            </span>
            <span class="rounded-full border border-border/70 px-2 py-0.5 font-mono text-[10px] uppercase text-subtle-foreground">
              {{ adapterLabel(profile.adapter) }}
            </span>
            <span
              v-if="draft.activeProfileId === profile.id"
              class="rounded-full border border-accent/40 bg-accent/10 px-2 py-0.5 text-[10px] font-semibold text-accent"
            >
              Default
            </span>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <button
              type="button"
              class="rounded border border-border/70 px-2.5 py-1 text-xs font-medium hover:border-border disabled:opacity-50"
              :disabled="probingId === profile.id"
              @click="probe(profile)"
            >
              {{ probingId === profile.id ? "Testing…" : "Test connection" }}
            </button>
            <button
              v-if="draft.activeProfileId !== profile.id"
              type="button"
              class="rounded border border-border/70 px-2.5 py-1 text-xs font-medium hover:border-border"
              @click="setActiveProfile(profile.id)"
            >
              Set default
            </button>
            <button
              type="button"
              class="rounded border border-danger/50 px-2.5 py-1 text-xs font-medium text-danger hover:bg-danger/10"
              @click="removeProfile(index)"
            >
              Delete
            </button>
          </div>
        </header>

        <div
          v-if="probeResults[profile.id]"
          class="rounded-md border px-3 py-2 text-xs"
          :class="
            probeResults[profile.id].ok
              ? 'border-success/40 bg-success/10 text-success'
              : 'border-danger/40 bg-danger/10 text-danger'
          "
        >
          <span v-if="probeResults[profile.id].ok">
            Connected ({{ probeResults[profile.id].engine || profile.adapter }},
            {{ probeResults[profile.id].latencyMs }} ms) —
            {{ probeResults[profile.id].detail }}
          </span>
          <span v-else>
            Connection test failed: {{ probeResults[profile.id].error }}
          </span>
        </div>

        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-1">
            <label :for="`rt-name-${index}`" class="field-label">Profile name</label>
            <input
              :id="`rt-name-${index}`"
              v-model="profile.name"
              type="text"
              placeholder="MiniCPM-o 5.5"
              class="field-input"
            />
          </div>

          <div class="space-y-1">
            <label :for="`rt-adapter-${index}`" class="field-label">Protocol adapter</label>
            <select
              :id="`rt-adapter-${index}`"
              v-model="profile.adapter"
              class="field-input"
              @change="applyAdapterDefaults(profile)"
            >
              <option
                v-for="adapter in adapters"
                :key="adapter.id"
                :value="adapter.id"
              >
                {{ adapter.displayName }}
              </option>
            </select>
          </div>

          <div class="space-y-1 sm:col-span-2">
            <label :for="`rt-endpoint-${index}`" class="field-label">WebSocket endpoint</label>
            <input
              :id="`rt-endpoint-${index}`"
              v-model="profile.endpoint"
              type="text"
              placeholder="ws://127.0.0.1:19095/backend"
              class="field-input font-mono text-xs"
            />
          </div>

          <div
            v-if="descriptorFor(profile.adapter)?.capabilities.supportsModelField"
            class="space-y-1"
          >
            <label :for="`rt-model-${index}`" class="field-label">Model ID</label>
            <input
              :id="`rt-model-${index}`"
              v-model="profile.model"
              type="text"
              :placeholder="descriptorFor(profile.adapter)?.defaultModel || ''"
              class="field-input font-mono text-xs"
            />
          </div>

          <div
            v-if="descriptorFor(profile.adapter)?.capabilities.supportsVoiceField"
            class="space-y-1"
          >
            <label :for="`rt-voice-${index}`" class="field-label">Voice</label>
            <input
              :id="`rt-voice-${index}`"
              v-model="profile.voice"
              type="text"
              :placeholder="descriptorFor(profile.adapter)?.defaultVoice || 'alloy'"
              class="field-input"
            />
          </div>

          <div class="space-y-1">
            <label :for="`rt-secret-${index}`" class="field-label">
              API key secret
              <span
                v-if="!descriptorFor(profile.adapter)?.capabilities.requiresCredential"
                class="text-subtle-foreground font-normal"
              >(optional for local servers)</span>
            </label>
            <select
              :id="`rt-secret-${index}`"
              v-model="profile.apiKeySecret"
              class="field-input"
            >
              <option value="">None</option>
              <option
                v-for="secret in secrets"
                :key="secret.name"
                :value="secret.name"
              >
                {{ secret.name }}
              </option>
            </select>
          </div>

          <div class="space-y-1">
            <label :for="`rt-duplex-${index}`" class="field-label">Duplex mode</label>
            <select
              :id="`rt-duplex-${index}`"
              v-model="profile.duplexMode"
              class="field-input"
            >
              <option value="full_duplex">Full duplex (continuous barge-in)</option>
              <option value="half_duplex">Half duplex</option>
            </select>
          </div>

          <div class="space-y-1">
            <label :for="`rt-input-mode-${index}`" class="field-label">Input modality</label>
            <select
              :id="`rt-input-mode-${index}`"
              v-model="profile.inputMode"
              class="field-input"
            >
              <option value="audio">Audio only</option>
              <option value="audio_video">Audio + Camera video frames</option>
            </select>
          </div>

          <div class="space-y-1">
            <label :for="`rt-chunk-ms-${index}`" class="field-label">
              Audio chunk cadence (ms)
            </label>
            <input
              :id="`rt-chunk-ms-${index}`"
              v-model.number="profile.chunkMs"
              type="number"
              min="100"
              max="2000"
              step="50"
              class="field-input"
            />
          </div>

          <div class="space-y-1 sm:col-span-2">
            <label :for="`rt-system-${index}`" class="field-label">
              Full-duplex system prompt
            </label>
            <textarea
              :id="`rt-system-${index}`"
              v-model="profile.systemPrompt"
              rows="3"
              placeholder="You are a voice assistant. Give short spoken answers in English."
              class="field-input"
            ></textarea>
          </div>

          <div class="flex flex-wrap gap-4 sm:col-span-2">
            <label class="flex items-center gap-2 text-xs text-foreground">
              <input v-model="profile.useTts" type="checkbox" class="h-3.5 w-3.5" />
              Use TTS (<code>use_tts</code>)
            </label>
            <label class="flex items-center gap-2 text-xs text-foreground">
              <input v-model="profile.generateAudio" type="checkbox" class="h-3.5 w-3.5" />
              Generate audio (<code>generate_audio</code>)
            </label>
            <label class="flex items-center gap-2 text-xs text-foreground">
              <input v-model="profile.fcDuplex" type="checkbox" class="h-3.5 w-3.5" />
              Function-calling duplex (<code>fc_duplex</code>)
            </label>
            <label class="flex items-center gap-2 text-xs text-foreground">
              <input
                :checked="profile.persistTranscript !== false"
                type="checkbox"
                class="h-3.5 w-3.5"
                @change="profile.persistTranscript = ($event.target as HTMLInputElement).checked"
              />
              Save spoken transcript to Chat
            </label>
          </div>

          <template v-if="descriptorFor(profile.adapter)?.capabilities.supportsBudgets">
            <div class="space-y-1">
              <label :for="`rt-budget-listen-${index}`" class="field-label">
                Non-spoken budgets while listening
              </label>
              <input
                :id="`rt-budget-listen-${index}`"
                :value="formatBudget(profile.nonSpokenBudgetsWhileListening)"
                type="text"
                placeholder="8"
                class="field-input font-mono text-xs"
                @change="
                  profile.nonSpokenBudgetsWhileListening = parseBudget(
                    ($event.target as HTMLInputElement).value,
                  )
                "
              />
            </div>

            <div class="space-y-1">
              <label :for="`rt-budget-speak-${index}`" class="field-label">
                Non-spoken budgets while speaking
              </label>
              <input
                :id="`rt-budget-speak-${index}`"
                :value="formatBudget(profile.nonSpokenBudgetsWhileSpeaking)"
                type="text"
                placeholder="8"
                class="field-input font-mono text-xs"
                @change="
                  profile.nonSpokenBudgetsWhileSpeaking = parseBudget(
                    ($event.target as HTMLInputElement).value,
                  )
                "
              />
            </div>
          </template>

          <div class="space-y-1">
            <label :for="`rt-in-rate-${index}`" class="field-label">Input sample rate (Hz)</label>
            <input
              :id="`rt-in-rate-${index}`"
              v-model.number="profile.inputSampleRate"
              type="number"
              min="8000"
              max="48000"
              step="1000"
              class="field-input"
            />
          </div>

          <div class="space-y-1">
            <label :for="`rt-out-rate-${index}`" class="field-label">Output sample rate (Hz)</label>
            <input
              :id="`rt-out-rate-${index}`"
              v-model.number="profile.outputSampleRate"
              type="number"
              min="8000"
              max="48000"
              step="1000"
              class="field-input"
            />
          </div>

          <div class="space-y-1">
            <label :for="`rt-timeout-${index}`" class="field-label">
              Model load / init timeout (s)
            </label>
            <input
              :id="`rt-timeout-${index}`"
              v-model.number="profile.initTimeoutSeconds"
              type="number"
              min="10"
              max="300"
              class="field-input"
            />
          </div>

          <div class="space-y-3 border-t border-border/50 pt-4 sm:col-span-2">
            <div>
              <h4 class="text-xs font-semibold uppercase tracking-wide text-foreground">
                Tools
              </h4>
              <p class="mt-0.5 text-xs text-subtle-foreground">
                Choose whether this full-duplex profile may invoke Manifold tools.
              </p>
            </div>

            <div class="grid gap-2.5 sm:grid-cols-3">
              <label
                class="min-w-0 flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors"
                :class="
                  effectiveToolPolicy(profile) === 'none'
                    ? 'border-accent/60 bg-surface-muted/60'
                    : 'border-border/60 hover:border-border'
                "
              >
                <input
                  class="mt-0.5 h-4 w-4 shrink-0"
                  type="radio"
                  :name="`rt-tool-policy-${profile.id}`"
                  value="none"
                  :checked="effectiveToolPolicy(profile) === 'none'"
                  @change="setToolPolicy(profile, 'none')"
                />
                <div class="min-w-0">
                  <p class="text-xs font-semibold text-foreground">No tools</p>
                  <p class="text-[11px] text-subtle-foreground">
                    Model will never call Manifold tools.
                  </p>
                </div>
              </label>

              <label
                class="min-w-0 flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors"
                :class="
                  effectiveToolPolicy(profile) === 'any'
                    ? 'border-accent/60 bg-surface-muted/60'
                    : 'border-border/60 hover:border-border'
                "
              >
                <input
                  class="mt-0.5 h-4 w-4 shrink-0"
                  type="radio"
                  :name="`rt-tool-policy-${profile.id}`"
                  value="any"
                  :checked="effectiveToolPolicy(profile) === 'any'"
                  @change="setToolPolicy(profile, 'any')"
                />
                <div class="min-w-0">
                  <p class="text-xs font-semibold text-foreground">Allow any tool</p>
                  <p class="text-[11px] text-subtle-foreground">
                    Every available tool can be invoked.
                  </p>
                </div>
              </label>

              <label
                class="min-w-0 flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors"
                :class="
                  effectiveToolPolicy(profile) === 'allow-list'
                    ? 'border-accent/60 bg-surface-muted/60'
                    : 'border-border/60 hover:border-border'
                "
              >
                <input
                  class="mt-0.5 h-4 w-4 shrink-0"
                  type="radio"
                  :name="`rt-tool-policy-${profile.id}`"
                  value="allow-list"
                  :checked="effectiveToolPolicy(profile) === 'allow-list'"
                  @change="setToolPolicy(profile, 'allow-list')"
                />
                <div class="min-w-0">
                  <p class="text-xs font-semibold text-foreground">Allow list</p>
                  <p class="text-[11px] text-subtle-foreground">
                    Only selected tools will be enabled.
                  </p>
                </div>
              </label>
            </div>

            <label
              v-if="effectiveToolPolicy(profile) !== 'none'"
              class="relative flex cursor-pointer items-center justify-between gap-3 rounded-lg border border-border/60 bg-surface-muted/20 px-3 py-2.5"
            >
              <span class="min-w-0">
                <span class="block text-xs font-semibold text-foreground">
                  Tool search
                </span>
                <span class="block text-[11px] text-subtle-foreground">
                  Expose <code>tool_search</code> so the model can discover and load additional tool schemas on demand.
                </span>
              </span>
              <input
                :id="`rt-tool-search-${index}`"
                v-model="profile.toolSearch"
                type="checkbox"
                class="peer sr-only"
              />
              <span
                aria-hidden="true"
                class="relative h-6 w-11 shrink-0 rounded-full border border-border/70 bg-surface-muted transition-colors after:absolute after:left-0.5 after:top-1/2 after:h-5 after:w-5 after:-translate-y-1/2 after:rounded-full after:bg-foreground after:transition-transform peer-checked:border-accent peer-checked:bg-accent peer-checked:after:translate-x-5"
              ></span>
            </label>

            <div
              v-if="effectiveToolPolicy(profile) === 'allow-list'"
              class="space-y-2.5 rounded-lg border border-border/60 bg-surface p-3"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <p class="text-xs text-muted-foreground">
                  Selected:
                  <span class="font-semibold text-foreground">{{
                    (profile.toolAllowList || []).length
                  }}</span>
                </p>
                <div class="flex items-center gap-2">
                  <button
                    type="button"
                    class="rounded border border-border/60 px-2 py-1 text-[11px] font-medium text-subtle-foreground hover:border-border disabled:opacity-40"
                    :disabled="!toolCatalog.length"
                    @click="selectAllTools(profile)"
                  >
                    Select all
                  </button>
                  <button
                    type="button"
                    class="rounded border border-border/60 px-2 py-1 text-[11px] font-medium text-subtle-foreground hover:border-border disabled:opacity-40"
                    :disabled="!(profile.toolAllowList || []).length"
                    @click="clearTools(profile)"
                  >
                    Clear
                  </button>
                </div>
              </div>

              <div>
                <label :for="`rt-tools-filter-${index}`" class="field-label">
                  Search tools
                </label>
                <input
                  :id="`rt-tools-filter-${index}`"
                  :value="toolSearchQueries[profile.id] || ''"
                  type="text"
                  placeholder="Type to filter by name or description"
                  class="field-input mt-1"
                  @input="
                    toolSearchQueries = {
                      ...toolSearchQueries,
                      [profile.id]: ($event.target as HTMLInputElement).value,
                    }
                  "
                />
              </div>

              <p v-if="toolsLoading" class="text-xs text-subtle-foreground">
                Loading tools…
              </p>
              <p v-else-if="toolsError" class="text-xs text-danger">
                {{ toolsError }}
              </p>
              <div
                v-else
                class="max-h-56 overflow-y-auto overscroll-contain rounded-md border border-border/60 bg-surface-muted/20"
              >
                <div
                  v-if="!filteredToolsFor(profile.id).length"
                  class="px-3 py-2.5 text-xs text-subtle-foreground"
                >
                  No tools match your search.
                </div>
                <label
                  v-for="tool in filteredToolsFor(profile.id)"
                  :key="tool.name"
                  class="flex cursor-pointer items-start gap-2.5 border-t border-border/40 px-3 py-2 first:border-t-0 hover:bg-surface-muted/50"
                >
                  <input
                    class="mt-0.5 h-4 w-4 shrink-0"
                    type="checkbox"
                    :checked="isToolAllowed(profile, tool.name)"
                    @change="
                      toggleProfileTool(
                        profile,
                        tool.name,
                        ($event.target as HTMLInputElement).checked,
                      )
                    "
                  />
                  <div class="min-w-0 flex-1">
                    <p class="break-all text-xs font-medium text-foreground">
                      {{ tool.name }}
                    </p>
                    <p
                      v-if="tool.description"
                      class="mt-0.5 break-words text-[11px] text-subtle-foreground"
                    >
                      {{ tool.description }}
                    </p>
                  </div>
                </label>
              </div>
            </div>
          </div>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import type { NamedSecret } from "@/api/secrets";
import { fetchToolCatalog, type ToolCatalogEntry } from "@/api/tools";
import {
  fetchRealtimeSettings,
  saveRealtimeSettings,
  testRealtimeProfile,
  type RealtimeAdapterDescriptor,
  type RealtimeConfig,
  type RealtimeProbeResult,
  type RealtimeProfile,
  type RealtimeToolPolicy,
} from "@/api/realtimeNative";

defineProps<{
  secrets: NamedSecret[];
}>();

const emit = defineEmits<{
  saved: [previous: number, revision: number];
}>();

const revision = ref(0);
const adapters = ref<RealtimeAdapterDescriptor[]>([]);
const baseline = ref<string>("");
const draft = ref<RealtimeConfig>({
  mode: "cascaded",
  activeProfileId: "",
  profiles: [],
});
const loading = ref(false);
const saving = ref(false);
const loadError = ref("");
const saveError = ref("");
const saveSuccess = ref("");
const probingId = ref("");
const probeResults = ref<Record<string, RealtimeProbeResult>>({});
const toolCatalog = ref<ToolCatalogEntry[]>([]);
const toolsLoading = ref(false);
const toolsError = ref("");
const toolSearchQueries = ref<Record<string, string>>({});

const dirty = computed(() => JSON.stringify(draft.value) !== baseline.value);

function descriptorFor(adapterId: string): RealtimeAdapterDescriptor | undefined {
  return adapters.value.find((a) => a.id === adapterId);
}

function adapterLabel(adapterId: string): string {
  return descriptorFor(adapterId)?.displayName || adapterId;
}

function shortAdapterName(adapterId: string): string {
  switch (adapterId) {
    case "llamacpp_omni":
      return "MiniCPM-o (llama.cpp-omni)";
    case "openai_realtime":
      return "OpenAI Realtime";
    case "openrouter_realtime":
      return "OpenRouter Realtime";
    case "gemini_live":
      return "Gemini Live";
    default:
      return adapterId;
  }
}

function formatBudget(values?: number[]): string {
  if (!values || values.length === 0) return "8";
  return values.join(", ");
}

function parseBudget(raw: string): number[] {
  const nums = raw
    .split(",")
    .map((s) => Number.parseInt(s.trim(), 10))
    .filter((n) => Number.isFinite(n) && n >= 0 && n <= 1024);
  return nums.length > 0 ? nums : [8];
}

function effectiveToolPolicy(profile: RealtimeProfile): RealtimeToolPolicy {
  if (
    profile.toolPolicy === "none" ||
    profile.toolPolicy === "any" ||
    profile.toolPolicy === "allow-list"
  ) {
    return profile.toolPolicy;
  }
  return profile.toolAllowList && profile.toolAllowList.length > 0
    ? "allow-list"
    : "none";
}

function setToolPolicy(profile: RealtimeProfile, policy: RealtimeToolPolicy) {
  profile.toolPolicy = policy;
  if (policy !== "none") {
    profile.fcDuplex = true;
  }
  if (policy !== "allow-list") {
    profile.toolAllowList = [];
  }
}

function isToolAllowed(profile: RealtimeProfile, name: string): boolean {
  return Boolean(profile.toolAllowList?.includes(name));
}

function toggleProfileTool(
  profile: RealtimeProfile,
  name: string,
  allowed: boolean,
) {
  const next = new Set(profile.toolAllowList || []);
  if (allowed) next.add(name);
  else next.delete(name);
  profile.toolAllowList = Array.from(next).sort((a, b) => a.localeCompare(b));
}

function selectAllTools(profile: RealtimeProfile) {
  profile.toolAllowList = toolCatalog.value
    .map((t) => t.name)
    .sort((a, b) => a.localeCompare(b));
}

function clearTools(profile: RealtimeProfile) {
  profile.toolAllowList = [];
}

function filteredToolsFor(profileId: string): ToolCatalogEntry[] {
  const q = (toolSearchQueries.value[profileId] || "").trim().toLowerCase();
  if (!q) return toolCatalog.value;
  return toolCatalog.value.filter(
    (t) =>
      t.name.toLowerCase().includes(q) ||
      (t.description || "").toLowerCase().includes(q),
  );
}

async function loadToolCatalog() {
  toolsLoading.value = true;
  toolsError.value = "";
  try {
    const entries = await fetchToolCatalog();
    toolCatalog.value = Array.isArray(entries)
      ? [...entries].sort((a, b) => a.name.localeCompare(b.name))
      : [];
  } catch (err) {
    toolsError.value =
      err instanceof Error ? err.message : "Could not load available tools.";
  } finally {
    toolsLoading.value = false;
  }
}

function cloneConfig(cfg: RealtimeConfig): RealtimeConfig {
  return JSON.parse(JSON.stringify(cfg)) as RealtimeConfig;
}

async function load() {
  loading.value = true;
  loadError.value = "";
  saveError.value = "";
  saveSuccess.value = "";
  try {
    const res = await fetchRealtimeSettings();
    revision.value = res.revision;
    adapters.value = res.adapters || [];
    const normalized: RealtimeConfig = {
      mode: res.config?.mode === "native" ? "native" : "cascaded",
      activeProfileId: res.config?.activeProfileId || "",
      profiles: (res.config?.profiles || []).map((p) => ({
        ...p,
        apiKeySecret: p.apiKeySecret || "",
        duplexMode: p.duplexMode || "full_duplex",
        inputMode: p.inputMode || "audio",
        persistTranscript: p.persistTranscript !== false,
        toolPolicy:
          p.toolPolicy ||
          (p.toolAllowList && p.toolAllowList.length > 0 ? "allow-list" : "none"),
        toolSearch: Boolean(p.toolSearch),
        toolAllowList: Array.isArray(p.toolAllowList) ? [...p.toolAllowList] : [],
      })),
    };
    draft.value = cloneConfig(normalized);
    baseline.value = JSON.stringify(draft.value);
  } catch (err) {
    loadError.value =
      err instanceof Error ? err.message : "Could not load realtime settings.";
  } finally {
    loading.value = false;
  }
}

function addProfileFromAdapter(adapter: RealtimeAdapterDescriptor) {
  const suffix = Math.random().toString(36).slice(2, 7);
  const profile: RealtimeProfile = {
    id: `${adapter.id}-${suffix}`,
    name: shortAdapterName(adapter.id),
    adapter: adapter.id,
    endpoint: adapter.defaultEndpoint,
    model: adapter.defaultModel || "",
    voice: adapter.defaultVoice || "",
    apiKeySecret: "",
    duplexMode: "full_duplex",
    inputMode: "audio",
    useTts: true,
    generateAudio: true,
    fcDuplex: true,
    systemPrompt: adapter.defaultSystemPrompt,
    inputSampleRate: adapter.defaultInputSampleRate,
    outputSampleRate: adapter.defaultOutputSampleRate,
    chunkMs: adapter.defaultChunkMs,
    initTimeoutSeconds: adapter.defaultInitTimeoutSeconds,
    persistTranscript: true,
    nonSpokenBudgetsWhileListening: adapter.capabilities.supportsBudgets ? [8] : undefined,
    nonSpokenBudgetsWhileSpeaking: adapter.capabilities.supportsBudgets ? [8] : undefined,
    toolPolicy: "none",
    toolSearch: false,
    toolAllowList: [],
  };
  draft.value.profiles.push(profile);
  if (!draft.value.activeProfileId) {
    draft.value.activeProfileId = profile.id;
  }
  saveSuccess.value = "";
}

function applyAdapterDefaults(profile: RealtimeProfile) {
  const desc = descriptorFor(profile.adapter);
  if (!desc) return;
  profile.endpoint = desc.defaultEndpoint;
  profile.model = desc.defaultModel || "";
  profile.voice = desc.defaultVoice || "";
  profile.inputSampleRate = desc.defaultInputSampleRate;
  profile.outputSampleRate = desc.defaultOutputSampleRate;
  profile.chunkMs = desc.defaultChunkMs;
  profile.initTimeoutSeconds = desc.defaultInitTimeoutSeconds;
  if (desc.capabilities.supportsBudgets) {
    profile.nonSpokenBudgetsWhileListening = profile.nonSpokenBudgetsWhileListening?.length
      ? profile.nonSpokenBudgetsWhileListening
      : [8];
    profile.nonSpokenBudgetsWhileSpeaking = profile.nonSpokenBudgetsWhileSpeaking?.length
      ? profile.nonSpokenBudgetsWhileSpeaking
      : [8];
  } else {
    profile.nonSpokenBudgetsWhileListening = undefined;
    profile.nonSpokenBudgetsWhileSpeaking = undefined;
  }
}

function setActiveProfile(id: string) {
  draft.value.activeProfileId = id;
  draft.value.mode = "native";
}

function removeProfile(index: number) {
  const removed = draft.value.profiles[index];
  draft.value.profiles.splice(index, 1);
  if (removed && draft.value.activeProfileId === removed.id) {
    draft.value.activeProfileId = draft.value.profiles[0]?.id || "";
    if (!draft.value.activeProfileId) {
      draft.value.mode = "cascaded";
    }
  }
}

async function probe(profile: RealtimeProfile) {
  probingId.value = profile.id;
  try {
    const res = await testRealtimeProfile({ profile: sanitizeProfile(profile) });
    probeResults.value = { ...probeResults.value, [profile.id]: res };
  } catch (err) {
    const msg =
      (err as { response?: { data?: { error?: string } }; message?: string })
        ?.response?.data?.error ||
      (err instanceof Error ? err.message : "Connection test failed.");
    probeResults.value = {
      ...probeResults.value,
      [profile.id]: { ok: false, latencyMs: 0, error: msg },
    };
  } finally {
    probingId.value = "";
  }
}

function sanitizeProfile(profile: RealtimeProfile): RealtimeProfile {
  const desc = descriptorFor(profile.adapter);
  const out: RealtimeProfile = {
    id: profile.id.trim(),
    name: profile.name.trim(),
    adapter: profile.adapter,
    endpoint: profile.endpoint.trim(),
    useTts: Boolean(profile.useTts),
    generateAudio: Boolean(profile.generateAudio),
    fcDuplex: Boolean(profile.fcDuplex),
    duplexMode: profile.duplexMode || "full_duplex",
    inputMode: profile.inputMode || "audio",
    systemPrompt: profile.systemPrompt || "",
    inputSampleRate: Number(profile.inputSampleRate) || desc?.defaultInputSampleRate || 16000,
    outputSampleRate: Number(profile.outputSampleRate) || desc?.defaultOutputSampleRate || 24000,
    chunkMs: Number(profile.chunkMs) || desc?.defaultChunkMs || 1000,
    initTimeoutSeconds: Number(profile.initTimeoutSeconds) || desc?.defaultInitTimeoutSeconds || 120,
    persistTranscript: profile.persistTranscript !== false,
  };
  if (profile.model?.trim()) out.model = profile.model.trim();
  if (profile.voice?.trim()) out.voice = profile.voice.trim();
  if (profile.apiKeySecret?.trim()) out.apiKeySecret = profile.apiKeySecret.trim();
  if (desc?.capabilities.supportsBudgets) {
    out.nonSpokenBudgetsWhileListening = profile.nonSpokenBudgetsWhileListening?.length
      ? profile.nonSpokenBudgetsWhileListening
      : [8];
    out.nonSpokenBudgetsWhileSpeaking = profile.nonSpokenBudgetsWhileSpeaking?.length
      ? profile.nonSpokenBudgetsWhileSpeaking
      : [8];
  }
  const policy = effectiveToolPolicy(profile);
  out.toolPolicy = policy;
  out.toolSearch = policy !== "none" && Boolean(profile.toolSearch);
  if (policy === "allow-list" && profile.toolAllowList?.length) {
    out.toolAllowList = profile.toolAllowList.map((t) => t.trim()).filter(Boolean);
  }
  return out;
}

async function save() {
  saving.value = true;
  saveError.value = "";
  saveSuccess.value = "";
  try {
    const payload: RealtimeConfig = {
      mode: draft.value.profiles.length === 0 ? "cascaded" : draft.value.mode,
      activeProfileId: draft.value.activeProfileId || "",
      profiles: draft.value.profiles.map(sanitizeProfile),
    };
    const previousRev = revision.value;
    const res = await saveRealtimeSettings(previousRev, payload);
    revision.value = res.revision;
    draft.value = cloneConfig({
      mode: res.config.mode === "native" ? "native" : "cascaded",
      activeProfileId: res.config.activeProfileId || "",
      profiles: (res.config.profiles || []).map((p) => ({
        ...p,
        apiKeySecret: p.apiKeySecret || "",
        duplexMode: p.duplexMode || "full_duplex",
        inputMode: p.inputMode || "audio",
        persistTranscript: p.persistTranscript !== false,
        toolPolicy:
          p.toolPolicy ||
          (p.toolAllowList && p.toolAllowList.length > 0 ? "allow-list" : "none"),
        toolSearch: Boolean(p.toolSearch),
        toolAllowList: Array.isArray(p.toolAllowList) ? [...p.toolAllowList] : [],
      })),
    });
    baseline.value = JSON.stringify(draft.value);
    saveSuccess.value = "Saved";
    emit("saved", previousRev, res.revision);
  } catch (err) {
    saveError.value =
      (err as { response?: { data?: { error?: string } }; message?: string })
        ?.response?.data?.error ||
      (err instanceof Error ? err.message : "Could not save realtime settings.");
  } finally {
    saving.value = false;
  }
}

onMounted(() => {
  void load();
  void loadToolCatalog();
});
</script>

<style scoped>
.field-label {
  display: block;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: rgb(var(--color-subtle-foreground));
}
.field-input {
  width: 100%;
  border-radius: 0.375rem;
  border: 1px solid rgb(var(--color-border));
  background: rgb(var(--color-input));
  padding: 0.45rem 0.65rem;
  font-size: 0.875rem;
  color: rgb(var(--color-foreground));
}
</style>
