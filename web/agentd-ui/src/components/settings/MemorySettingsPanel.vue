<template>
  <div class="space-y-6">
    <!-- Master switch + save -->
    <section
      class="flex flex-wrap items-start justify-between gap-4 rounded-lg border border-border/60 bg-surface-muted/30 px-4 py-4"
    >
      <div class="min-w-0 max-w-2xl space-y-2">
        <h3 class="text-sm font-semibold text-foreground">Agent memory</h3>
        <p class="text-xs leading-relaxed text-subtle-foreground">
          Enabling memory activates evolving memory, beliefs and MAGMA together.
          Each job uses the main model unless you assign a specialist.
          Disabling memory keeps previously saved records on disk.
        </p>
        <label class="inline-flex items-center gap-2 pt-1">
          <input
            id="memory-enabled"
            v-model="memoryEnabled"
            type="checkbox"
            class="h-4 w-4"
          />
          <span class="text-sm text-foreground">Enable memory</span>
        </label>
        <p v-if="memoryEnabled" class="text-xs text-subtle-foreground">
          Configure optional vector search separately under Embeddings.
        </p>
      </div>
      <button
        type="button"
        class="shrink-0 rounded bg-accent px-4 py-2 text-xs font-semibold text-accent-foreground hover:bg-accent/90 disabled:opacity-60"
        :disabled="saving || !validBudget"
        @click="saveAll"
      >
        {{ saving ? "Saving…" : "Save memory settings" }}
      </button>
    </section>

    <!-- Shared retrieval budget -->
    <section
      class="rounded-lg border border-border/60 bg-surface-muted/20 px-4 py-4"
    >
      <header class="mb-3">
        <h3 class="text-sm font-semibold text-foreground">Retrieval budget</h3>
        <p class="mt-1 text-xs text-subtle-foreground">
          The shared limit applies to the combined memory added to a turn.
          Zero-Mem has a separate timeout.
        </p>
        <p v-if="!validBudget" role="alert" class="mt-2 text-sm text-danger-foreground">
          Enter positive whole numbers for the token limit and timeout.
        </p>
        <p v-else role="status" class="mt-2 text-sm">
          Up to {{ draft.retrieval.maxTokensPerPrompt }} estimated tokens per prompt
          · {{ draft.retrieval.timeoutMs }} ms per retrieval
          · {{ draft.retrieval.includeRecent ? "Includes recent activity" : "Excludes recent activity" }}
        </p>
      </header>
      <div class="grid gap-3 sm:grid-cols-3">
        <label class="space-y-1">
          <span class="field-label">Max tokens / prompt</span>
          <input
            id="memory-token-limit"
            v-model.number="draft.retrieval.maxTokensPerPrompt"
            type="number"
            min="1"
            class="field-input"
          />
        </label>
        <label class="space-y-1">
          <span class="field-label">Timeout (ms)</span>
          <input
            id="memory-retrieval-timeout"
            v-model.number="draft.retrieval.timeoutMs"
            type="number"
            min="1"
            class="field-input"
          />
        </label>
        <label class="flex items-end gap-2 pb-2">
          <input
            v-model="draft.retrieval.includeRecent"
            type="checkbox"
            class="h-4 w-4"
          />
          <span class="text-sm text-foreground">Include recent window</span>
        </label>
        <label class="flex items-end gap-2 pb-2">
          <input v-model="draft.retrieval.excludeUserGraph" type="checkbox" class="h-4 w-4" />
          <span class="text-sm text-foreground">Exclude project graph memory from chat</span>
        </label>
      </div>
    </section>

    <!-- Jev-assisted Zero-Mem -->
    <section
      class="rounded-lg border border-border/60 bg-surface-muted/20 px-4 py-4"
    >
      <header class="mb-3">
        <h3 class="text-sm font-semibold text-foreground">
          Zero-Mem semantic selection
        </h3>
        <p class="mt-1 text-xs leading-relaxed text-subtle-foreground">
          Optionally use Jev to profile queries and select evidence while
          preserving the original conversation text. The selected secret is
          stored by name; its value is never written to config.yaml.
        </p>
      </header>
      <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <label class="space-y-1">
          <span class="field-label">Evidence retrieval</span>
          <DropdownSelect
            id="zeromem-retrieval-policy"
            v-model="draft.zeroMem.retrievalPolicy"
            :options="zeroMemRetrievalOptions"
            aria-label="Zero-Mem evidence retrieval policy"
          />
        </label>
        <label v-if="!draft.zeroMem.retrievalPolicy" class="space-y-1">
          <span class="field-label">Semantic selector mode</span>
          <DropdownSelect
            id="zeromem-mode"
            v-model="draft.zeroMem.mode"
            :options="zeroMemModeOptions"
            aria-label="Zero-Mem semantic mode"
          />
        </label>
        <label class="space-y-1">
          <span class="field-label">Provider</span>
          <DropdownSelect
            id="zeromem-provider"
            v-model="draft.zeroMem.provider"
            :options="zeroMemProviderOptions"
            aria-label="Zero-Mem Jev provider"
            @update:model-value="zeroMemProviderChanged"
          />
        </label>
        <label v-if="draft.zeroMem.provider !== 'decisions'" class="space-y-1">
          <span class="field-label">Model</span>
          <input
            v-model="draft.zeroMem.model"
            type="text"
            class="field-input"
            :placeholder="
              draft.zeroMem.provider === 'openrouter'
                ? '~typesafe/jev-latest'
                : 'jev-latest'
            "
          />
        </label>
        <label v-if="draft.zeroMem.provider !== 'decisions'" class="space-y-1 sm:col-span-2 lg:col-span-1">
          <span class="field-label">Manifold secret</span>
          <DropdownSelect
            id="zeromem-api-key-secret"
            v-model="draft.zeroMem.apiKeySecret"
            :options="zeroMemSecretOptions"
            :disabled="namedSecretsLoading"
            aria-label="Named secret for the Zero-Mem Jev API key"
          />
          <p class="text-[11px] text-faint-foreground">
            Create or manage values under Settings → Secrets. New Zero-Mem
            runs use the selected secret after saving.
          </p>
        </label>
        <label class="space-y-1">
          <span class="field-label">Total timeout (ms)</span>
          <input
            v-model.number="draft.zeroMem.timeoutMs"
            type="number"
            min="5000"
            step="500"
            class="field-input"
          />
        </label>
      </div>
    </section>

    <!-- Three memory jobs -->
    <div class="grid gap-4 xl:grid-cols-3">
      <article
        v-for="job in jobs"
        :key="job.key"
        class="flex min-h-0 flex-col rounded-lg border border-border/60 bg-surface-muted/20"
      >
        <header class="border-b border-border/50 px-4 py-3">
          <h3 class="text-sm font-semibold text-foreground">{{ job.title }}</h3>
          <p class="mt-1 text-xs leading-relaxed text-subtle-foreground">
            {{ job.description }}
          </p>
        </header>

        <div class="flex flex-1 flex-col gap-4 p-4">
          <label class="space-y-1">
            <span class="field-label">Specialist</span>
            <select
              v-model="draft.specialists[job.specialistKey]"
              class="field-input"
            >
              <option :value="DEFAULT_MEMORY_SPECIALIST">
                Orchestrator (default)
              </option>
              <option
                v-for="sp in dedicatedSpecialistOptions"
                :key="sp.name"
                :value="sp.name"
              >
                {{ sp.label }}
              </option>
            </select>
            <p class="text-[11px] text-faint-foreground">
              {{ specialistHint(draft.specialists[job.specialistKey]) }}
            </p>
          </label>

          <label class="space-y-1">
            <span class="flex items-center justify-between gap-2">
              <span class="field-label">System instructions</span>
              <button
                v-if="!isBuiltinInstruction(job.instructionKey)"
                type="button"
                class="text-[11px] text-subtle-foreground underline underline-offset-2 hover:text-foreground"
                @click="resetInstruction(job.instructionKey)"
              >
                Reset to built-in
              </button>
            </span>
            <textarea
              v-model="draft.instructions[job.instructionKey]"
              rows="5"
              class="field-input min-h-[7.5rem] resize-y font-mono text-[12px] leading-relaxed"
              :placeholder="job.instructionPlaceholder"
            />
            <p class="text-[11px] text-faint-foreground">
              {{
                isBuiltinInstruction(job.instructionKey)
                  ? "This is the built-in instruction this job runs today. Edit it to store your own; it then overrides the specialist’s system text."
                  : "Edited from the built-in text. Saved as an override, so it wins over the specialist’s system text."
              }}
            </p>
          </label>

          <!-- Job-specific advanced tunables in a flat 2-col grid -->
          <details class="rounded border border-border/40 bg-surface/40">
            <summary
              class="cursor-pointer select-none px-3 py-2 text-xs font-medium text-subtle-foreground hover:text-foreground"
            >
              Advanced {{ job.title.toLowerCase() }} settings
            </summary>
            <div
              class="grid gap-3 border-t border-border/40 p-3 sm:grid-cols-2"
            >
              <template v-if="job.key === 'evolving'">
                <label class="space-y-1 sm:col-span-2">
                  <span class="field-label">Optional model override</span>
                  <input
                    v-model="draft.evolving.model"
                    type="text"
                    class="field-input"
                    placeholder="Only when assigned to the orchestrator"
                  />
                </label>
                <label class="inline-flex items-center gap-2 sm:col-span-2">
                  <input
                    v-model="draft.evolving.enableRAG"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Enable RAG retrieval</span>
                </label>
                <label class="flex items-center gap-2 sm:col-span-2">
                  <input id="memory-shadow" v-model="draft.evolving.shadowWriteClassification" type="checkbox" class="h-4 w-4" />
                  <span class="text-sm">Classify saved episodes and project feedback in shadow mode</span>
                </label>
                <div v-if="draft.evolving.shadowWriteClassification" class="space-y-2 text-sm sm:col-span-2">
                  <p>Classification uses saved episodes and project feedback. Only this computer is allowed by default.</p>
                  <label v-if="evaluationURL" class="flex items-start gap-2">
                    <input id="memory-shadow-remote" v-model="allowEvaluation" type="checkbox" />
                    <span class="break-all">Allow sending these excerpts to {{ evaluationURL }} for evaluation</span>
                  </label>
                </div>
                <label class="flex items-center gap-2">
                  <input v-model="draft.evolving.projectReuse" type="checkbox" class="h-4 w-4" />
                  <span class="text-sm">Reuse verified build checks in this project</span>
                </label>
                <label class="inline-flex items-center gap-2 sm:col-span-2">
                  <input
                    v-model="draft.evolving.reMemEnabled"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Enable ReMem (think–act–refine)</span>
                </label>
                <label class="space-y-1">
                  <span class="field-label">Top K</span>
                  <input
                    v-model.number="draft.evolving.topK"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Window size</span>
                  <input
                    v-model.number="draft.evolving.windowSize"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Max size</span>
                  <input
                    v-model.number="draft.evolving.maxSize"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Max inner steps</span>
                  <input
                    v-model.number="draft.evolving.maxInnerSteps"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Similarity threshold</span>
                  <input
                    v-model.number="draft.evolving.retrievalSimilarityThreshold"
                    type="number"
                    min="0"
                    max="1"
                    step="0.01"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Min rerank score</span>
                  <input
                    v-model.number="draft.evolving.minRerankScore"
                    type="number"
                    min="0"
                    max="1"
                    step="0.01"
                    class="field-input"
                  />
                </label>
                <label class="inline-flex items-center gap-2 sm:col-span-2">
                  <input
                    v-model="draft.evolving.enableSmartPrune"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Smart prune</span>
                </label>
              </template>

              <template v-else-if="job.key === 'belief'">
                <label class="space-y-1 sm:col-span-2">
                  <span class="field-label">Distillation mode</span>
                  <select
                    v-model="draft.belief.distillation.mode"
                    class="field-input"
                  >
                    <option value="simple">simple</option>
                    <option value="llm">llm</option>
                  </select>
                </label>
                <label class="inline-flex items-center gap-2">
                  <input
                    v-model="draft.belief.enableDistillation"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Distillation</span>
                </label>
                <label class="inline-flex items-center gap-2">
                  <input
                    v-model="draft.belief.enableRetrieval"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Retrieval</span>
                </label>
                <label class="inline-flex items-center gap-2 sm:col-span-2">
                  <input
                    v-model="draft.belief.enableConstraintEnforcement"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Constraint enforcement</span>
                </label>
                <label class="space-y-1">
                  <span class="field-label">Max beliefs / prompt</span>
                  <input
                    v-model.number="draft.belief.maxBeliefsPerPrompt"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Max evidence / belief</span>
                  <input
                    v-model.number="draft.belief.maxEvidencePerBelief"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Min candidate confidence</span>
                  <input
                    v-model.number="
                      draft.belief.distillation.minCandidateConfidence
                    "
                    type="number"
                    min="0"
                    max="1"
                    step="0.01"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Auto-apply min confidence</span>
                  <input
                    v-model.number="
                      draft.belief.distillation.autoApplyMinConfidence
                    "
                    type="number"
                    min="0"
                    max="1"
                    step="0.01"
                    class="field-input"
                  />
                </label>
                <label class="inline-flex items-center gap-2 sm:col-span-2">
                  <input
                    v-model="draft.belief.enableRAGEvidence"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">RAG evidence lane</span>
                </label>
              </template>

              <template v-else>
                <label class="space-y-1 sm:col-span-2">
                  <span class="flex items-center justify-between gap-2">
                    <span class="field-label"
                      >Intent classification instructions</span
                    >
                    <button
                      v-if="!isBuiltinInstruction('magmaIntentClassification')"
                      type="button"
                      class="text-[11px] text-subtle-foreground underline underline-offset-2 hover:text-foreground"
                      @click="resetInstruction('magmaIntentClassification')"
                    >
                      Reset to built-in
                    </button>
                  </span>
                  <textarea
                    v-model="draft.instructions.magmaIntentClassification"
                    rows="3"
                    class="field-input resize-y font-mono text-[12px]"
                    placeholder="Empty falls back to the built-in intent classification prompt"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Batch size</span>
                  <input
                    v-model.number="draft.magma.consolidation.batchSize"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Worker count</span>
                  <input
                    v-model.number="draft.magma.consolidation.workerCount"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Default hops</span>
                  <input
                    v-model.number="draft.magma.retrieval.defaultHops"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="space-y-1">
                  <span class="field-label">Default max nodes</span>
                  <input
                    v-model.number="draft.magma.retrieval.defaultMaxNodes"
                    type="number"
                    min="0"
                    class="field-input"
                  />
                </label>
                <label class="inline-flex items-center gap-2">
                  <input
                    v-model="draft.magma.graphs.semantic.enabled"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Semantic graph</span>
                </label>
                <label class="inline-flex items-center gap-2">
                  <input
                    v-model="draft.magma.graphs.temporal.enabled"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Temporal graph</span>
                </label>
                <label class="inline-flex items-center gap-2">
                  <input
                    v-model="draft.magma.graphs.causal.enabled"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Causal graph</span>
                </label>
                <label class="inline-flex items-center gap-2">
                  <input
                    v-model="draft.magma.graphs.entity.enabled"
                    type="checkbox"
                    class="h-4 w-4"
                  />
                  <span class="text-sm">Entity graph</span>
                </label>
              </template>
            </div>
          </details>
        </div>
      </article>
    </div>

    <!-- Transit -->
    <section
      class="rounded-lg border border-border/60 bg-surface-muted/20 px-4 py-4"
    >
      <header class="mb-3 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 class="text-sm font-semibold text-foreground">Transit memory</h3>
          <p class="mt-1 text-xs text-subtle-foreground">
            Shared durable-memory search, listing, batch, and vector limits.
          </p>
        </div>
        <label class="inline-flex items-center gap-2">
          <input
            v-model="draft.transit.enabled"
            type="checkbox"
            class="h-4 w-4"
          />
          <span class="text-sm text-foreground">Enabled</span>
        </label>
      </header>
      <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <label class="space-y-1">
          <span class="field-label">Default search limit</span>
          <input
            v-model.number="draft.transit.defaultSearchLimit"
            type="number"
            min="0"
            class="field-input"
          />
        </label>
        <label class="space-y-1">
          <span class="field-label">Default list limit</span>
          <input
            v-model.number="draft.transit.defaultListLimit"
            type="number"
            min="0"
            class="field-input"
          />
        </label>
        <label class="space-y-1">
          <span class="field-label">Max batch size</span>
          <input
            v-model.number="draft.transit.maxBatchSize"
            type="number"
            min="0"
            class="field-input"
          />
        </label>
        <label class="flex items-end gap-2 pb-2">
          <input
            v-model="draft.transit.enableVectorSearch"
            type="checkbox"
            class="h-4 w-4"
          />
          <span class="text-sm text-foreground">Vector search</span>
        </label>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import {
  listSpecialists,
  type Specialist,
  type AgentdSettings,
} from "@/api/client";
import type { NamedSecret } from "@/api/secrets";
import DropdownSelect from "@/components/DropdownSelect.vue";

defineOptions({ name: "MemorySettingsPanel" });

const props = defineProps<{
  settings: AgentdSettings;
  saving?: boolean;
  namedSecrets?: NamedSecret[];
  namedSecretsLoading?: boolean;
}>();

const emit = defineEmits<{
  save: [
    payload: {
      configPatch: Record<string, unknown>;
    },
  ];
}>();

// Mirrors config.DefaultMemorySpecialist: every memory job is assigned the
// orchestrator unless a dedicated specialist is chosen.
const DEFAULT_MEMORY_SPECIALIST = "orchestrator";

type SpecialistKey = "evolving" | "beliefDistillation" | "magmaConsolidation";
type InstructionKey =
  | "evolving"
  | "beliefDistillation"
  | "magmaConsolidation"
  | "magmaIntentClassification";

type MemoryDraft = {
  retrieval: {
    maxTokensPerPrompt: number;
    timeoutMs: number;
    includeRecent: boolean;
    excludeUserGraph: boolean;
  };
  specialists: Record<SpecialistKey, string>;
  instructions: Record<InstructionKey, string>;
  evolving: Record<string, any>;
  belief: Record<string, any>;
  magma: Record<string, any>;
  transit: Record<string, any>;
  zeroMem: Record<string, any>;
};

const jobs = [
  {
    key: "evolving" as const,
    title: "Evolving",
    description:
      "Search–synthesis–evolve loop, optional ReMem, pruning, and retrieval.",
    specialistKey: "evolving" as SpecialistKey,
    instructionKey: "evolving" as InstructionKey,
    instructionPlaceholder:
      "Empty falls back to the built-in evolving / ReMem prompt",
  },
  {
    key: "belief" as const,
    title: "Belief",
    description:
      "Distill durable beliefs from runs and enforce constraints on later turns.",
    specialistKey: "beliefDistillation" as SpecialistKey,
    instructionKey: "beliefDistillation" as InstructionKey,
    instructionPlaceholder:
      "Empty falls back to the built-in belief distillation prompt",
  },
  {
    key: "magma" as const,
    title: "MAGMA",
    description:
      "Multi-graph consolidation and intent classification over memory events.",
    specialistKey: "magmaConsolidation" as SpecialistKey,
    instructionKey: "magmaConsolidation" as InstructionKey,
    instructionPlaceholder:
      "Empty falls back to the built-in MAGMA extraction prompt",
  },
];

const memoryEnabled = ref(false);
const specialists = ref<Specialist[]>([]);
const zeroMemBaseline = ref("");
const draft = reactive<MemoryDraft>(emptyDraft());
const validBudget = computed(() =>
  [draft.retrieval.maxTokensPerPrompt, draft.retrieval.timeoutMs].every(
    (n) => Number.isInteger(n) && n > 0 && n <= 2147483647,
  ),
);
const evaluationURL = ref("");
const allowEvaluation = ref(false);
function remoteEvaluator(raw: unknown): string {
  if (typeof raw !== "string") return "";
  try {
    const url = new URL(raw);
    if (url.protocol !== "https:" || url.username || url.password || url.search || url.hash) return "";
    if (url.hostname === "localhost" || url.hostname.startsWith("[") || /^\d+\./.test(url.hostname)) return "";
    return raw;
  } catch {
    return "";
  }
}

const zeroMemRetrievalOptions = [
  { id: "existing", label: "Use existing configuration", value: "" },
  { id: "retrieval-only", label: "Retrieval only", value: "retrieval-only" },
  { id: "shadow", label: "Shadow relevance check", value: "shadow" },
  { id: "active", label: "Active relevance check", value: "active" },
];

const zeroMemModeOptions = [
  { id: "off", label: "Off", value: "off" },
  { id: "shadow", label: "Shadow (measure only)", value: "shadow" },
  { id: "active", label: "Active (rerank evidence)", value: "active" },
];

const zeroMemProviderOptions = [
  { id: "decisions", label: "Decisions defaults", value: "decisions" },
  { id: "typesafe", label: "TypeSafe direct", value: "typesafe" },
  { id: "openrouter", label: "OpenRouter", value: "openrouter" },
  { id: "vercel", label: "Vercel AI Gateway", value: "vercel" },
];

const zeroMemSecretOptions = computed(() => {
  const options = [
    { id: "", label: "None (use environment/config key)", value: "" },
    ...(props.namedSecrets ?? [])
      .filter((secret) => secret.name)
      .map((secret) => ({
        id: secret.name,
        label: secret.description
          ? `${secret.name} — ${secret.description}`
          : secret.name,
        value: secret.name,
      })),
  ];
  const selected = String(draft.zeroMem.apiKeySecret || "").trim();
  if (selected && !options.some((option) => option.value === selected)) {
    options.push({
      id: selected,
      label: `${selected} (missing secret)`,
      value: selected,
    });
  }
  return options;
});

const specialistOptions = computed(() =>
  specialists.value
    .filter((sp) => sp.name && !sp.paused)
    .map((sp) => ({
      name: sp.name,
      label: sp.model
        ? `${sp.name} · ${sp.provider || "provider"} / ${sp.model}`
        : sp.name,
      system: sp.system || "",
    }))
    .sort((a, b) => a.name.localeCompare(b.name)),
);

// The orchestrator is rendered as a fixed first option, so it is excluded here
// to avoid a duplicate entry when the specialist list includes it.
const dedicatedSpecialistOptions = computed(() =>
  specialistOptions.value.filter((sp) => !isOrchestrator(sp.name)),
);

function isOrchestrator(name: string): boolean {
  return name.trim().toLowerCase() === DEFAULT_MEMORY_SPECIALIST;
}

watch(
  () => props.settings,
  (settings) => {
    hydrate(settings);
  },
  { immediate: true, deep: true },
);

void loadSpecialists();

async function loadSpecialists() {
  try {
    specialists.value = await listSpecialists();
  } catch (error) {
    console.warn("Failed to load specialists for memory settings", error);
    specialists.value = [];
  }
}

function emptyDraft(): MemoryDraft {
  return {
    retrieval: {
      maxTokensPerPrompt: 2200,
      timeoutMs: 700,
      includeRecent: true,
      excludeUserGraph: false,
    },
    specialists: {
      evolving: DEFAULT_MEMORY_SPECIALIST,
      beliefDistillation: DEFAULT_MEMORY_SPECIALIST,
      magmaConsolidation: DEFAULT_MEMORY_SPECIALIST,
    },
    instructions: {
      evolving: "",
      beliefDistillation: "",
      magmaConsolidation: "",
      magmaIntentClassification: "",
    },
    evolving: {
      model: "",
      enableRAG: true,
      projectReuse: false,
      shadowWriteClassification: false,
      reMemEnabled: false,
      topK: 4,
      windowSize: 20,
      maxSize: 2000,
      maxInnerSteps: 3,
      retrievalSimilarityThreshold: 0.35,
      minRerankScore: 0.3,
      enableSmartPrune: true,
    },
    belief: {
      enableDistillation: true,
      enableRetrieval: true,
      enableConstraintEnforcement: true,
      maxBeliefsPerPrompt: 5,
      maxEvidencePerBelief: 3,
      enableRAGEvidence: false,
      distillation: {
        mode: "llm",
        maxCandidatesPerEpisode: 5,
        minCandidateConfidence: 0.55,
        autoApplyMinConfidence: 0.65,
      },
    },
    magma: {
      consolidation: {
        batchSize: 10,
        workerCount: 2,
        maxQueueSize: 1000,
      },
      retrieval: {
        defaultHops: 2,
        defaultMaxNodes: 10,
      },
      graphs: {
        semantic: { enabled: true },
        temporal: { enabled: true },
        causal: { enabled: true },
        entity: { enabled: true },
      },
    },
    transit: {
      enabled: true,
      defaultSearchLimit: 10,
      defaultListLimit: 100,
      maxBatchSize: 100,
      enableVectorSearch: true,
    },
    zeroMem: {
      retrievalPolicy: "",
      mode: "off",
      provider: "typesafe",
      model: "jev-latest",
      apiKeySecret: "",
      timeoutMs: 10000,
      maxRetries: 0,
      candidateLimit: 32,
      maxPairs: 8,
      maxQuestions: 64,
      maxConcurrent: 4,
      maxTextBytes: 2000,
      minConfidence: 0.55,
      correctionConfidence: 0.8,
      questionVersion: "zeromem-v2",
      thresholdProfile: "phase1-default",
    },
  };
}

function zeroMemProviderChanged(provider: unknown) {
  const value = String(provider || "").trim().toLowerCase();
  const currentModel = String(draft.zeroMem.model || "").trim();
  if (value === "openrouter" && (!currentModel || currentModel === "jev-latest")) {
    draft.zeroMem.model = "~typesafe/jev-latest";
  } else if (value !== "openrouter" && currentModel === "~typesafe/jev-latest") {
    draft.zeroMem.model = "jev-latest";
  }
}

function hydrate(settings: AgentdSettings) {
  memoryEnabled.value = !!settings.memoryEnabled;
  const server = (settings.serverConfig || {}) as Record<string, any>;
  const memory = asObject(pickKey(server, "memory"));
  const evolving = mergeObjects(
    asObject(pickKey(server, "evolvingMemory")),
    asObject(memory.evolving),
  );
  const belief = mergeObjects(
    asObject(pickKey(server, "beliefMemory")),
    asObject(memory.belief),
  );
  const magma = mergeObjects(
    asObject(pickKey(server, "magma")),
    asObject(memory.magma),
  );
  const transit = asObject(pickKey(server, "transit"));
  const zeroMem = asObject(pickKey(memory, "zeroMem"));
  const specialistsCfg = asObject(memory.specialists);
  const instructionsCfg = asObject(memory.instructions);
  const retrieval = asObject(memory.retrieval);
  const promptDefaults = asObject(settings.memoryPromptDefaults);

  const next = emptyDraft();
  next.retrieval = {
    maxTokensPerPrompt: num(
      retrieval.maxTokensPerPrompt,
      next.retrieval.maxTokensPerPrompt,
    ),
    timeoutMs: num(retrieval.timeoutMs, next.retrieval.timeoutMs),
    includeRecent: bool(retrieval.includeRecent, next.retrieval.includeRecent),
    excludeUserGraph: bool(retrieval.excludeUserGraph, false),
  };
  next.specialists = {
    evolving: specialistOrDefault(specialistsCfg.evolving),
    beliefDistillation: specialistOrDefault(specialistsCfg.beliefDistillation),
    magmaConsolidation: specialistOrDefault(specialistsCfg.magmaConsolidation),
  };
  // Show the built-in prompt when no override is configured, so the text boxes
  // reveal what actually runs instead of sitting blank. Editing one turns it
  // into a stored override on save.
  next.instructions = {
    evolving: str(instructionsCfg.evolving) || str(promptDefaults.evolving),
    beliefDistillation:
      str(instructionsCfg.beliefDistillation) ||
      str(promptDefaults.beliefDistillation),
    magmaConsolidation:
      str(
        instructionsCfg.magmaConsolidation ||
          magma?.consolidation?.prompts?.consolidationExtraction,
      ) || str(promptDefaults.magmaConsolidation),
    magmaIntentClassification:
      str(
        instructionsCfg.magmaIntentClassification ||
          magma?.consolidation?.prompts?.intentClassification,
      ) || str(promptDefaults.magmaIntentClassification),
  };
  // Preserve full server objects so unknown/advanced keys round-trip on save.
  next.evolving = cloneWithout({ ...next.evolving, ...evolving }, [
    "llmClient",
    "provider",
  ]);
  next.belief = cloneWithout(
    {
      ...next.belief,
      ...belief,
      distillation: {
        ...next.belief.distillation,
        ...asObject(belief.distillation),
      },
      retrieval: {
        ...asObject(next.belief.retrieval),
        ...asObject(belief.retrieval),
      },
      lifecycle: {
        ...asObject(next.belief.lifecycle),
        ...asObject(belief.lifecycle),
      },
      enforcement: {
        ...asObject(next.belief.enforcement),
        ...asObject(belief.enforcement),
      },
    },
    ["llmClient"],
  );
  const magmaConsolidation = cloneWithout(
    {
      ...next.magma.consolidation,
      ...asObject(magma.consolidation),
    },
    ["llmClient", "prompts"],
  );
  next.magma = {
    ...magma,
    consolidation: magmaConsolidation,
    retrieval: {
      ...next.magma.retrieval,
      ...asObject(magma.retrieval),
    },
    graphs: {
      semantic: {
        enabled: true,
        ...asObject(asObject(magma.graphs).semantic),
      },
      temporal: {
        enabled: true,
        ...asObject(asObject(magma.graphs).temporal),
      },
      causal: {
        enabled: true,
        ...asObject(asObject(magma.graphs).causal),
      },
      entity: {
        enabled: true,
        ...asObject(asObject(magma.graphs).entity),
      },
    },
    lifecycle: asObject(magma.lifecycle),
  };
  next.transit = {
    ...next.transit,
    ...transit,
  };
  next.zeroMem = {
    ...next.zeroMem,
    ...zeroMem,
    mode: str(pickKey(zeroMem, "mode")) || next.zeroMem.mode,
    provider: str(pickKey(zeroMem, "provider")) || next.zeroMem.provider,
    model:
      str(pickKey(zeroMem, "model")) ||
      (String(pickKey(zeroMem, "provider") || next.zeroMem.provider)
        .trim()
        .toLowerCase() === "openrouter"
        ? "~typesafe/jev-latest"
        : next.zeroMem.model),
    apiKeySecret: str(pickKey(zeroMem, "apiKeySecret")),
  };

  Object.assign(draft.retrieval, next.retrieval);
  Object.assign(draft.specialists, next.specialists);
  Object.assign(draft.instructions, next.instructions);
  replaceObject(draft.evolving, next.evolving);
  evaluationURL.value = remoteEvaluator(asObject(pickKey(server, "decisions")).endpoint);
  allowEvaluation.value = !!evaluationURL.value &&
    Array.isArray(evolving.shadowWriteAllowedEndpoints) &&
    evolving.shadowWriteAllowedEndpoints.includes(evaluationURL.value);
  replaceObject(draft.belief, next.belief);
  replaceObject(draft.magma, next.magma);
  replaceObject(draft.transit, next.transit);
  replaceObject(draft.zeroMem, next.zeroMem);
  zeroMemBaseline.value = serializeZeroMem(next.zeroMem);
}

function saveAll() {
  if (!validBudget.value || props.saving) return;
  const memoryPayload = {
    enabled: memoryEnabled.value,
    retrieval: { ...draft.retrieval },
    specialists: {
      evolving: specialistOrDefault(draft.specialists.evolving),
      beliefDistillation: specialistOrDefault(
        draft.specialists.beliefDistillation,
      ),
      magmaConsolidation: specialistOrDefault(
        draft.specialists.magmaConsolidation,
      ),
    },
    instructions: {
      evolving: draft.instructions.evolving,
      beliefDistillation: draft.instructions.beliefDistillation,
      magmaConsolidation: draft.instructions.magmaConsolidation,
      magmaIntentClassification: draft.instructions.magmaIntentClassification,
    },
    evolving: {
      ...cloneWithout(draft.evolving, ["llmClient", "provider"]),
      shadowWriteAllowedEndpoints:
        memoryEnabled.value && draft.evolving.shadowWriteClassification && allowEvaluation.value && evaluationURL.value
          ? [evaluationURL.value]
          : [],
    },
    belief: cloneWithout(draft.belief, ["llmClient"]),
    magma: {
      consolidation: cloneWithout(draft.magma.consolidation || {}, [
        "llmClient",
        "prompts",
      ]),
      retrieval: { ...(draft.magma.retrieval || {}) },
      graphs: { ...(draft.magma.graphs || {}) },
      lifecycle: { ...(draft.magma.lifecycle || {}) },
    },
    ...(serializeZeroMem(draft.zeroMem) !== zeroMemBaseline.value
      ? { zeroMem: cloneWithout(draft.zeroMem, ["apiKey"]) }
      : {}),
  };

  emit("save", {
    configPatch: {
      memory: memoryPayload,
      evolvingMemory: memoryPayload.evolving,
      beliefMemory: memoryPayload.belief,
      magma: memoryPayload.magma,
      transit: { ...draft.transit },
    },
  });
}

function builtinInstruction(key: InstructionKey): string {
  return str(props.settings?.memoryPromptDefaults?.[key]);
}

function isBuiltinInstruction(key: InstructionKey): boolean {
  const builtin = builtinInstruction(key);
  if (!builtin) return true;
  return draft.instructions[key].trim() === builtin.trim();
}

function resetInstruction(key: InstructionKey) {
  draft.instructions[key] = builtinInstruction(key);
}

function specialistOrDefault(value: unknown): string {
  const trimmed = str(value).trim();
  return trimmed || DEFAULT_MEMORY_SPECIALIST;
}

function specialistHint(name: string): string {
  const trimmed = name.trim();
  if (!trimmed || isOrchestrator(trimmed)) {
    return "Runs on the orchestrator’s provider, model, and credentials. Built-in job instructions apply unless overridden above.";
  }
  const sp = specialistOptions.value.find((item) => item.name === trimmed);
  if (!sp) {
    return `Specialist “${trimmed}” is not loaded (paused or missing).`;
  }
  if (sp.system) {
    return "Specialist system text will be used unless instructions above are set.";
  }
  return "Specialist has no system text; built-in job defaults apply unless overridden.";
}

function pickKey(obj: Record<string, any>, key: string): unknown {
  if (obj[key] !== undefined) return obj[key];
  const normalized = normalizeKey(key);
  const match = Object.keys(obj).find((k) => normalizeKey(k) === normalized);
  return match ? obj[match] : undefined;
}

function normalizeKey(key: string): string {
  return key.toLowerCase().replaceAll(/[_-]/g, "");
}

function asObject(value: unknown): Record<string, any> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, any>)
    : {};
}

function mergeObjects(
  a: Record<string, any>,
  b: Record<string, any>,
): Record<string, any> {
  return { ...a, ...b };
}

function replaceObject(target: Record<string, any>, next: Record<string, any>) {
  for (const key of Object.keys(target)) {
    delete target[key];
  }
  Object.assign(target, JSON.parse(JSON.stringify(next ?? {})));
}

function cloneWithout(value: Record<string, any>, keys: string[]) {
  const clone = JSON.parse(JSON.stringify(value ?? {}));
  for (const key of keys) {
    delete clone[key];
  }
  return clone;
}

function serializeZeroMem(value: Record<string, any>): string {
  return JSON.stringify(cloneWithout(value, ["apiKey"]));
}

function str(value: unknown): string {
  return typeof value === "string" ? value : value == null ? "" : String(value);
}

function num(value: unknown, fallback: number): number {
  const n = Number(value);
  return Number.isFinite(n) ? n : fallback;
}

function bool(value: unknown, fallback: boolean): boolean {
  return typeof value === "boolean" ? value : fallback;
}
</script>

<!-- No scoped .field-input/.field-label styles here: the shared definitions in
     assets/tailwind.css own these. The scoped copies referenced --border /
     --surface-muted / --foreground, which this theme does not define (the
     variables are --color-*), so the border and background declarations were
     invalid and the inputs rendered with no visible edge. -->
