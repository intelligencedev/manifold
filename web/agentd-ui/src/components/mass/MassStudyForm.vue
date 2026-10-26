<template>
  <form
    class="flex min-h-0 flex-col gap-4 overflow-y-auto rounded-lg border border-border/70 bg-surface p-4"
    @submit.prevent="submit"
  >
    <div>
      <h2 class="text-lg font-semibold text-foreground">New MASS study</h2>
      <p class="mt-1 text-sm text-subtle-foreground">
        Bind each loop role to an existing specialist, the default model, or a
        custom model name. Studies persist under your agentd workdir.
      </p>
    </div>

    <div class="grid grid-cols-2 gap-3">
      <label class="block">
        <span
          class="text-xs font-semibold uppercase tracking-[0.12em] text-subtle-foreground"
          >Study ID</span
        >
        <input
          v-model="form.id"
          class="mt-1 min-h-[38px] w-full rounded-md border border-border bg-background px-3 text-sm outline-none transition focus:border-accent"
          placeholder="study-1"
          required
        />
      </label>
      <label class="block">
        <span
          class="text-xs font-semibold uppercase tracking-[0.12em] text-subtle-foreground"
          >Task ID</span
        >
        <input
          v-model="form.taskId"
          class="mt-1 min-h-[38px] w-full rounded-md border border-border bg-background px-3 text-sm outline-none transition focus:border-accent"
          placeholder="task-1"
        />
      </label>
    </div>

    <label class="block">
      <span
        class="text-xs font-semibold uppercase tracking-[0.12em] text-subtle-foreground"
        >Task prompt</span
      >
      <textarea
        v-model="form.prompt"
        rows="3"
        class="mt-1 w-full rounded-md border border-border bg-background px-3 py-2 text-sm outline-none transition focus:border-accent"
        placeholder="The non-verifiable research task the team must solve"
        required
      ></textarea>
    </label>

    <section>
      <div class="flex items-center justify-between">
        <h3 class="text-sm font-semibold text-foreground">Loop model roles</h3>
        <RouterLink
          class="text-xs font-semibold text-accent hover:underline"
          to="/specialists"
          >Configure a new specialist →</RouterLink
        >
      </div>
      <div class="mt-2 grid grid-cols-2 gap-3">
        <MassRoleBinding
          v-for="role in roleFields"
          :key="role.key"
          v-model="form.bindings[role.key]"
          :label="role.label"
          :specialists="specialistNames"
          :allow-empty="role.allowEmpty"
        />
      </div>
    </section>

    <details class="rounded-md border border-border/70 bg-background/60 p-3">
      <summary class="cursor-pointer text-sm font-semibold text-foreground">
        Advanced configuration
      </summary>
      <div class="mt-3 grid grid-cols-3 gap-3">
        <label v-for="field in numberFields" :key="field.key" class="block">
          <span class="text-xs text-subtle-foreground">{{ field.label }}</span>
          <input
            v-model.number="form[field.key]"
            type="number"
            :step="field.step"
            class="mt-1 min-h-[34px] w-full rounded-md border border-border bg-background px-2 text-sm outline-none transition focus:border-accent"
          />
        </label>
        <label class="block">
          <span class="text-xs text-subtle-foreground">Hop policy</span>
          <DropdownSelect
            v-model="form.hopPolicy"
            :options="hopPolicyOptions"
            size="sm"
            class="mt-1 w-full"
            aria-label="Hop policy"
          />
        </label>
      </div>
      <div class="mt-3 flex flex-wrap gap-4">
        <label class="flex items-center gap-2 text-sm text-foreground">
          <input v-model="form.fixedReferenceMode" type="checkbox" />
          Fixed reference mode
        </label>
        <label class="flex items-center gap-2 text-sm text-foreground">
          <input v-model="form.requireExternalAudit" type="checkbox" />
          Require external audit
        </label>
        <label class="flex items-center gap-2 text-sm text-foreground">
          <input v-model="form.humanReviewOnRegression" type="checkbox" />
          Human review on regression
        </label>
      </div>
    </details>

    <MassDecisionSettings v-if="decision" v-model="decision" :disabled="busy" />

    <div class="flex items-center gap-3">
      <button
        class="min-h-[38px] rounded-md bg-accent px-4 text-sm font-semibold text-accent-foreground transition hover:bg-accent/90 disabled:opacity-50"
        type="submit"
        :disabled="busy"
      >
        {{ busy ? "Creating…" : "Create study" }}
      </button>
      <button
        class="min-h-[38px] rounded-md border border-border px-4 text-sm font-semibold transition hover:bg-surface-muted"
        type="button"
        @click="emit('cancel')"
      >
        Cancel
      </button>
      <p v-if="error" class="text-sm text-destructive">{{ error }}</p>
    </div>
  </form>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from "vue";
import { RouterLink } from "vue-router";
import DropdownSelect from "@/components/DropdownSelect.vue";
import MassDecisionSettings from "@/components/mass/MassDecisionSettings.vue";
import MassRoleBinding from "@/components/mass/MassRoleBinding.vue";
import type { MassCreateStudyRequest, MassPipelineConfig } from "@/api/mass";
import type { DropdownOption } from "@/types/dropdown";

interface MassRoleBindingValue {
  mode: "default" | "specialist" | "custom";
  specialist: string;
  model: string;
}

const props = defineProps<{
  specialists: string[];
  defaults: MassPipelineConfig;
  busy?: boolean;
}>();

const emit = defineEmits<{
  create: [req: MassCreateStudyRequest];
  cancel: [];
}>();

const roleFields = [
  { key: "executor", label: "Executor", allowEmpty: true },
  { key: "optimizer", label: "Optimizer", allowEmpty: true },
  { key: "evaluator", label: "Evaluator", allowEmpty: true },
  {
    key: "externalJudge",
    label: "External judge (audit-only)",
    allowEmpty: true,
  },
] as const;

const emptyBinding = (): MassRoleBindingValue => ({
  mode: "default",
  specialist: "",
  model: "",
});

const form = reactive({
  id: "study-1",
  taskId: "task-1",
  prompt: "",
  bindings: {
    executor: emptyBinding(),
    optimizer: emptyBinding(),
    evaluator: emptyBinding(),
    externalJudge: emptyBinding(),
  } as Record<(typeof roleFields)[number]["key"], MassRoleBindingValue>,
  maxIterations: props.defaults.search.maxIterations,
  comparisonsPerMatch: props.defaults.search.comparisonsPerMatch,
  stepDecay: props.defaults.search.stepDecay,
  initialTemperature: props.defaults.search.initialTemperature,
  maxOptimizerRetries: props.defaults.search.maxOptimizerRetries,
  seedsPerTask: props.defaults.collect.seedsPerTask,
  maxConcurrency: props.defaults.collect.maxConcurrency,
  trainPerTask: props.defaults.select.trainPerTask,
  valPerTask: props.defaults.select.valPerTask,
  fixedReferenceMode: props.defaults.search.fixedReferenceMode,
  hopPolicy: props.defaults.search.hopPolicy || "nudge",
  requireExternalAudit: props.defaults.requireExternalAudit,
  humanReviewOnRegression: props.defaults.humanReviewOnRegression,
});

const numberFields = computed(
  () =>
    [
      { key: "maxIterations", label: "Max iterations", step: 1 },
      { key: "comparisonsPerMatch", label: "Comparisons / match", step: 1 },
      { key: "stepDecay", label: "Step decay", step: 0.05 },
      { key: "initialTemperature", label: "Initial temperature", step: 0.1 },
      { key: "maxOptimizerRetries", label: "Optimizer retries", step: 1 },
      { key: "seedsPerTask", label: "Seeds / task", step: 1 },
      { key: "maxConcurrency", label: "Collect concurrency", step: 1 },
      { key: "trainPerTask", label: "Train / task", step: 1 },
      { key: "valPerTask", label: "Val / task", step: 1 },
    ] as const,
);

const hopPolicyOptions: DropdownOption[] = [
  {
    id: "nudge",
    label: "nudge (record violations as feedback)",
    value: "nudge",
  },
  { id: "hard_fail", label: "hard_fail (block the run)", value: "hard_fail" },
];

const specialistNames = computed(() => props.specialists);
const error = ref("");
const decision = ref(
  props.defaults.decision ? { ...props.defaults.decision } : undefined,
);

function bindingPayload(b: MassRoleBindingValue) {
  switch (b.mode) {
    case "specialist":
      return b.specialist ? { specialist: b.specialist } : undefined;
    case "custom":
      return b.model ? { model: b.model } : undefined;
    default:
      return undefined;
  }
}

function submit() {
  error.value = "";
  if (!form.id.trim() || !form.prompt.trim()) {
    error.value = "Study ID and task prompt are required.";
    return;
  }
  const req: MassCreateStudyRequest = {
    id: form.id.trim(),
    task: { id: form.taskId.trim() || "task-1", prompt: form.prompt.trim() },
    config: {
      decision: decision.value,
      search: {
        maxIterations: form.maxIterations,
        comparisonsPerMatch: form.comparisonsPerMatch,
        stepDecay: form.stepDecay,
        initialTemperature: form.initialTemperature,
        fixedReferenceMode: form.fixedReferenceMode,
        hopPolicy: form.hopPolicy,
        maxOptimizerRetries: form.maxOptimizerRetries,
      },
      collect: {
        seedsPerTask: form.seedsPerTask,
        maxConcurrency: form.maxConcurrency,
        seedBase: 0,
      },
      select: {
        trainPerTask: form.trainPerTask,
        valPerTask: form.valPerTask,
      },
      budget: {
        spentTokens: 0,
        spentCostUsd: 0,
      },
      requireExternalAudit: form.requireExternalAudit,
      humanReviewOnRegression: form.humanReviewOnRegression,
    },
    models: {
      executor: bindingPayload(form.bindings.executor),
      optimizer: bindingPayload(form.bindings.optimizer),
      evaluator: bindingPayload(form.bindings.evaluator),
      externalJudge: bindingPayload(form.bindings.externalJudge),
    },
  };
  emit("create", req);
}
</script>
