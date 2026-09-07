<template>
  <div class="skill-state-panel">
    <header class="skill-state-header">
      <div class="skill-state-heading">
        <span class="skill-state-title">Execution state</span>
        <span class="skill-state-subtitle">
          {{ steps.length }} {{ steps.length === 1 ? "step" : "steps" }} ·
          version {{ latest?.version ?? 0 }} ·
          {{ stateKeyCount }} {{ stateKeyCount === 1 ? "key" : "keys" }}
        </span>
      </div>
      <button
        type="button"
        class="skill-state-toggle"
        :aria-expanded="expanded"
        @click="expanded = !expanded"
      >
        {{ expanded ? "collapse ›" : "expand ›" }}
      </button>
    </header>

    <p class="skill-state-note">
      This run keeps an explicit state instead of a conversation history. Each
      step sends only the skill, this state, and the latest observation.
    </p>

    <ol v-if="expanded" class="skill-state-steps">
      <li v-for="entry in decorated" :key="entry.step.step" class="skill-state-step">
        <div class="skill-state-step-head">
          <span class="skill-state-step-index">Step {{ entry.step.step }}</span>
          <span v-if="entry.step.action" class="skill-state-action">{{
            entry.step.action
          }}</span>
          <span v-if="entry.step.done" class="skill-state-done">done</span>
          <span
            v-if="entry.step.attempts && entry.step.attempts > 1"
            class="skill-state-retry"
            :title="`The first ${entry.step.attempts - 1} patch(es) were rejected and not applied`"
          >
            {{ entry.step.attempts }} attempts
          </span>
        </div>

        <ul v-if="entry.changes.length" class="skill-state-changes">
          <li
            v-for="change in entry.changes"
            :key="change.key"
            class="skill-state-change"
            :class="`is-${change.kind}`"
          >
            <span class="skill-state-change-mark">{{
              changeMark(change.kind)
            }}</span>
            <span class="skill-state-change-key">{{ change.key }}</span>
            <span v-if="change.kind !== 'removed'" class="skill-state-change-value">{{
              formatValue(change.value)
            }}</span>
          </li>
        </ul>
        <p v-else class="skill-state-empty">no state change</p>

        <ul v-if="entry.step.diagnostics?.length" class="skill-state-diagnostics">
          <li
            v-for="diag in entry.step.diagnostics"
            :key="`${diag.code}-${diag.path ?? ''}`"
            class="skill-state-diagnostic"
            :class="`is-${diag.severity}`"
          >
            <span class="skill-state-diagnostic-code">{{ diag.code }}</span>
            <span>{{ diag.message }}</span>
          </li>
        </ul>
      </li>
    </ol>

    <details v-if="expanded && latest" class="skill-state-current">
      <summary>Current state</summary>
      <pre>{{ formatState(latest.state) }}</pre>
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";

import {
  previousStateFor,
  summarizePatch,
  type SkillStateChange,
  type SkillStateChangeKind,
} from "@/stores/chatSkillState";
import type { ChatSkillStateStep } from "@/types/chat";

const props = defineProps<{ steps: ChatSkillStateStep[] }>();

const expanded = ref(true);

const latest = computed<ChatSkillStateStep | undefined>(
  () => props.steps[props.steps.length - 1],
);

const stateKeyCount = computed(() =>
  latest.value ? Object.keys(latest.value.state).length : 0,
);

/**
 * Pairs each step with its patch described as a diff. A patch alone does not
 * say whether a key is new or overwritten, so it is compared against the state
 * the step started from.
 */
const decorated = computed(() =>
  props.steps.map((step, index) => ({
    step,
    changes: summarizePatch(step.patch, previousStateFor(props.steps, index)),
  })),
);

function changeMark(kind: SkillStateChangeKind): string {
  if (kind === "added") return "+";
  if (kind === "removed") return "−";
  return "~";
}

function formatValue(value: SkillStateChange["value"]): string {
  if (value === undefined) return "";
  if (typeof value === "string") return value;
  const encoded = JSON.stringify(value);
  if (encoded === undefined) return "";
  return encoded.length > 120 ? `${encoded.slice(0, 117)}…` : encoded;
}

function formatState(state: Record<string, unknown>): string {
  return JSON.stringify(state, null, 2);
}
</script>

<style scoped>
.skill-state-panel {
  border: 1px solid var(--color-border, #2a2a2a);
  border-radius: 0.5rem;
  background: color-mix(in srgb, var(--color-surface-muted, #1a1a1a) 55%, transparent);
  padding: 0.65rem 0.75rem;
  font-size: 0.75rem;
}

.skill-state-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.75rem;
}

.skill-state-heading {
  display: flex;
  flex-direction: column;
  gap: 0.1rem;
  min-width: 0;
}

.skill-state-title {
  font-weight: 600;
  color: var(--color-foreground, #eee);
}

.skill-state-subtitle,
.skill-state-note,
.skill-state-empty {
  color: var(--color-subtle-foreground, #999);
}

.skill-state-subtitle {
  font-size: 0.7rem;
}

.skill-state-note {
  margin: 0.35rem 0 0;
  font-size: 0.7rem;
  line-height: 1.35;
}

.skill-state-toggle {
  flex: none;
  border: none;
  background: none;
  color: var(--color-subtle-foreground, #999);
  cursor: pointer;
  font-size: 0.7rem;
}

.skill-state-toggle:hover {
  color: var(--color-foreground, #eee);
}

.skill-state-steps {
  list-style: none;
  margin: 0.6rem 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.skill-state-step {
  border-left: 2px solid var(--color-border, #2a2a2a);
  padding-left: 0.6rem;
}

.skill-state-step-head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.4rem;
}

.skill-state-step-index {
  font-weight: 600;
  color: var(--color-foreground, #eee);
}

.skill-state-action,
.skill-state-done,
.skill-state-retry {
  border-radius: 0.25rem;
  padding: 0 0.3rem;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.68rem;
}

.skill-state-action {
  background: color-mix(in srgb, var(--color-accent, #6ea8fe) 18%, transparent);
  color: var(--color-foreground, #eee);
}

.skill-state-done {
  background: color-mix(in srgb, #3fb950 22%, transparent);
  color: var(--color-foreground, #eee);
}

.skill-state-retry {
  background: color-mix(in srgb, #d29922 22%, transparent);
  color: var(--color-foreground, #eee);
}

.skill-state-changes,
.skill-state-diagnostics {
  list-style: none;
  margin: 0.3rem 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}

.skill-state-change {
  display: flex;
  align-items: baseline;
  gap: 0.35rem;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 0.7rem;
  min-width: 0;
}

.skill-state-change-mark {
  width: 0.75rem;
  flex: none;
  text-align: center;
}

.skill-state-change.is-added .skill-state-change-mark {
  color: #3fb950;
}

.skill-state-change.is-removed .skill-state-change-mark {
  color: #f85149;
}

.skill-state-change.is-changed .skill-state-change-mark {
  color: #d29922;
}

.skill-state-change-key {
  color: var(--color-foreground, #eee);
  flex: none;
}

.skill-state-change-value {
  color: var(--color-subtle-foreground, #999);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.skill-state-empty {
  margin: 0.3rem 0 0;
  font-size: 0.7rem;
  font-style: italic;
}

.skill-state-diagnostic {
  display: flex;
  gap: 0.35rem;
  font-size: 0.68rem;
  line-height: 1.35;
}

.skill-state-diagnostic-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  flex: none;
}

.skill-state-diagnostic.is-warning {
  color: #d29922;
}

.skill-state-diagnostic.is-error {
  color: #f85149;
}

.skill-state-current {
  margin-top: 0.6rem;
}

.skill-state-current summary {
  cursor: pointer;
  color: var(--color-subtle-foreground, #999);
  font-size: 0.7rem;
}

.skill-state-current pre {
  margin: 0.35rem 0 0;
  max-height: 16rem;
  overflow: auto;
  border-radius: 0.35rem;
  background: color-mix(in srgb, var(--color-surface-muted, #1a1a1a) 80%, transparent);
  padding: 0.5rem;
  font-size: 0.68rem;
  line-height: 1.4;
}
</style>
