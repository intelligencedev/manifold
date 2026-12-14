<script setup lang="ts">
import DropdownSelect from "@/components/DropdownSelect.vue";
import PanelGroup from "./PanelGroup.vue";

defineProps<{
  fieldError: (field: string) => string | null;
  harnessPrerequisitesPreview: string;
}>();
const emit = defineEmits<{ touch: [field: string]; editPrerequisites: [] }>();

const harnessModeOptions = [
  { id: "legacy", label: "Legacy", value: "legacy" },
  { id: "guarded_chat", label: "Guarded chat", value: "guarded_chat" },
  { id: "workflow", label: "Workflow", value: "workflow" },
];

const enabled = defineModel<boolean>("enabled", { required: true });
const mode = defineModel<"legacy" | "guarded_chat" | "workflow">("mode", {
  required: true,
});
const maxRetriesPerStep = defineModel<string>("maxRetriesPerStep", {
  required: true,
  set: (v: string | number) => String(v),
});
const maxToolErrors = defineModel<string>("maxToolErrors", {
  required: true,
  set: (v: string | number) => String(v),
});
const rescueEnabled = defineModel<boolean>("rescueEnabled", { required: true });
const terminalTools = defineModel<string>("terminalTools", { required: true });
const requiredSteps = defineModel<string>("requiredSteps", { required: true });
const compactEnabled = defineModel<boolean>("compactEnabled", {
  required: true,
});
const compactKeepRecentSteps = defineModel<string>("compactKeepRecentSteps", {
  required: true,
  set: (v: string | number) => String(v),
});
const compactPhaseThresholds = defineModel<string>("compactPhaseThresholds", {
  required: true,
});
</script>

<template>
  <PanelGroup
    title="Forge harness"
    helper="Use guarded loop behavior for this specialist."
  >
    <div class="flex flex-col gap-4">
      <label
        class="flex items-center justify-between gap-3 rounded border border-border/60 bg-surface-muted/20 px-3 py-2"
      >
        <span class="min-w-0">
          <span class="block text-sm font-medium text-foreground">
            Harness
          </span>
          <span class="block text-xs text-subtle-foreground">
            Toggle guarded loop behavior for this specialist.
          </span>
        </span>
        <input
          id="sp-harness-enabled"
          v-model="enabled"
          type="checkbox"
          class="peer sr-only"
        />
        <span
          aria-hidden="true"
          class="relative h-6 w-11 shrink-0 rounded-full border border-border/70 bg-surface-muted transition-colors after:absolute after:left-0.5 after:top-1/2 after:h-5 after:w-5 after:-translate-y-1/2 after:rounded-full after:bg-foreground after:transition-transform peer-checked:border-accent peer-checked:bg-accent peer-checked:after:translate-x-5"
        ></span>
      </label>

      <div v-if="enabled" class="grid gap-3 md:grid-cols-3">
        <div class="flex flex-col gap-1">
          <label
            for="sp-harness-mode"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Mode</label
          >
          <DropdownSelect
            id="sp-harness-mode"
            v-model="mode"
            :options="harnessModeOptions"
            class="w-full text-sm"
            @update:modelValue="emit('touch', 'harnessMode')"
          />
          <p
            v-if="fieldError('harnessMode')"
            class="text-xs text-danger-foreground"
          >
            {{ fieldError("harnessMode") }}
          </p>
        </div>

        <div class="flex flex-col gap-1">
          <label
            for="sp-harness-max-retries"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Validation retries</label
          >
          <input
            id="sp-harness-max-retries"
            v-model="maxRetriesPerStep"
            type="number"
            min="1"
            step="1"
            class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
            @blur="emit('touch', 'harnessMaxRetriesPerStep')"
          />
          <p
            v-if="fieldError('harnessMaxRetriesPerStep')"
            class="text-xs text-danger-foreground"
          >
            {{ fieldError("harnessMaxRetriesPerStep") }}
          </p>
        </div>

        <div class="flex flex-col gap-1">
          <label
            for="sp-harness-max-tool-errors"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Tool error limit</label
          >
          <input
            id="sp-harness-max-tool-errors"
            v-model="maxToolErrors"
            type="number"
            min="1"
            step="1"
            class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
            @blur="emit('touch', 'harnessMaxToolErrors')"
          />
          <p
            v-if="fieldError('harnessMaxToolErrors')"
            class="text-xs text-danger-foreground"
          >
            {{ fieldError("harnessMaxToolErrors") }}
          </p>
        </div>
      </div>

      <label
        v-if="enabled"
        class="flex items-start justify-between gap-3 rounded border border-border/60 bg-surface-muted/20 px-3 py-2"
      >
        <span class="min-w-0">
          <span class="block text-sm font-medium text-foreground">
            Rescue embedded tool calls
          </span>
          <span class="block text-xs text-subtle-foreground">
            Recover when a model writes tool JSON in plain text.
          </span>
        </span>
        <input
          v-model="rescueEnabled"
          type="checkbox"
          class="mt-1 h-4 w-4 shrink-0"
        />
      </label>

      <div v-if="enabled" class="grid gap-3 md:grid-cols-2">
        <div class="flex flex-col gap-1">
          <label
            for="sp-harness-terminal-tools"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Terminal tools</label
          >
          <textarea
            id="sp-harness-terminal-tools"
            v-model="terminalTools"
            rows="3"
            class="w-full resize-y rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
            placeholder="agent_response"
            @blur="emit('touch', 'harnessTerminalTools')"
          ></textarea>
          <p class="text-xs text-subtle-foreground">
            One per line or comma-separated.
          </p>
          <p
            v-if="fieldError('harnessTerminalTools')"
            class="text-xs text-danger-foreground"
          >
            {{ fieldError("harnessTerminalTools") }}
          </p>
        </div>

        <div class="flex flex-col gap-1">
          <label
            for="sp-harness-required-steps"
            class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
            >Required steps</label
          >
          <textarea
            id="sp-harness-required-steps"
            v-model="requiredSteps"
            rows="3"
            class="w-full resize-y rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
            placeholder="search"
            @blur="emit('touch', 'harnessRequiredSteps')"
          ></textarea>
          <p class="text-xs text-subtle-foreground">
            Workflow mode requires these tools before terminal tools.
          </p>
        </div>
      </div>

      <div
        v-if="enabled"
        class="rounded border border-border/60 bg-surface-muted/20 p-3"
      >
        <div class="flex items-start justify-between gap-3">
          <div class="min-w-0">
            <p class="text-sm font-medium text-foreground">
              Tool prerequisites
            </p>
            <p class="text-xs text-subtle-foreground">
              Require prior successful tool calls before selected tools.
            </p>
          </div>
          <button
            id="sp-harness-prerequisites"
            type="button"
            class="shrink-0 rounded border border-border/60 bg-surface px-3 py-1 text-xs font-semibold text-subtle-foreground hover:border-border"
            @click="emit('editPrerequisites')"
          >
            Edit JSON…
          </button>
        </div>
        <pre
          class="mt-3 max-h-40 overflow-auto rounded border border-border/50 bg-surface px-3 py-2 text-xs text-subtle-foreground"
          >{{ harnessPrerequisitesPreview }}</pre
        >
        <p
          v-if="fieldError('harnessPrerequisites')"
          class="mt-2 text-xs text-danger-foreground"
        >
          {{ fieldError("harnessPrerequisites") }}
        </p>
      </div>

      <div
        v-if="enabled"
        class="flex flex-col gap-3 rounded border border-border/60 bg-surface-muted/20 p-3"
      >
        <label class="inline-flex items-center justify-between gap-3">
          <span class="min-w-0">
            <span class="block text-sm font-medium text-foreground">
              Harness compaction
            </span>
            <span class="block text-xs text-subtle-foreground">
              Compact long in-run tool histories inside the harness.
            </span>
          </span>
          <input
            v-model="compactEnabled"
            type="checkbox"
            class="h-4 w-4 shrink-0"
          />
        </label>

        <div v-if="compactEnabled" class="grid gap-3 md:grid-cols-2">
          <div class="flex flex-col gap-1">
            <label
              for="sp-harness-compact-keep"
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >Keep recent steps</label
            >
            <input
              id="sp-harness-compact-keep"
              v-model="compactKeepRecentSteps"
              type="number"
              min="1"
              step="1"
              class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
              @blur="emit('touch', 'harnessCompactKeepRecentSteps')"
            />
            <p
              v-if="fieldError('harnessCompactKeepRecentSteps')"
              class="text-xs text-danger-foreground"
            >
              {{ fieldError("harnessCompactKeepRecentSteps") }}
            </p>
          </div>

          <div class="flex flex-col gap-1">
            <label
              for="sp-harness-phase-thresholds"
              class="font-mono text-[11px] uppercase tracking-[0.12em] text-faint-foreground"
              >Phase thresholds</label
            >
            <input
              id="sp-harness-phase-thresholds"
              v-model="compactPhaseThresholds"
              type="text"
              class="w-full rounded border border-border/60 bg-surface-muted/40 px-3 py-2 text-sm"
              placeholder="0.60, 0.75, 0.90"
              @blur="emit('touch', 'harnessCompactPhaseThresholds')"
            />
            <p
              v-if="fieldError('harnessCompactPhaseThresholds')"
              class="text-xs text-danger-foreground"
            >
              {{ fieldError("harnessCompactPhaseThresholds") }}
            </p>
          </div>
        </div>
      </div>
      <div
        v-if="!enabled"
        class="rounded border border-border/60 bg-surface-muted/20 px-3 py-2 text-sm text-subtle-foreground"
      >
        This specialist will use the legacy agent loop.
      </div>
    </div>
  </PanelGroup>
</template>
