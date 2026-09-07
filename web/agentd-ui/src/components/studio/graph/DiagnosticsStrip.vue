<template>
  <div
    class="flex shrink-0 items-center gap-2 border-t border-border bg-surface-muted px-2 py-1"
    role="status"
    aria-live="polite"
    :aria-label="summary"
  >
    <span
      class="shrink-0 font-mono text-[10px]"
      :class="badgeClass"
      aria-hidden="true"
      >{{ badge }}</span
    >

    <p
      v-if="entries.length === 0"
      class="truncate text-[11px] text-faint-foreground"
    >
      No problems
    </p>

    <!-- The first entry is always visible; the rest are behind a toggle. The
         strip is one line of a workstation window, and a list that grows to
         fill it pushes the canvas out of the way exactly when the user is
         trying to fix what it is complaining about. -->
    <button
      v-else
      type="button"
      class="min-w-0 flex-1 truncate text-left text-[11px] transition-colors hover:text-foreground"
      :class="severityClass(entries[0].severity)"
      :title="entries[0].message"
      @click="select(entries[0])"
    >
      {{ entries[0].message }}
    </button>

    <button
      v-if="entries.length > 1"
      type="button"
      class="shrink-0 rounded-1 px-1 font-mono text-[10px] text-muted-foreground hover:text-foreground"
      :aria-expanded="expanded"
      :aria-label="
        expanded ? 'Hide all problems' : `Show all ${entries.length} problems`
      "
      @click="expanded = !expanded"
    >
      {{ expanded ? "▾" : "▸" }} {{ entries.length }}
    </button>
  </div>

  <ul
    v-if="expanded && entries.length > 1"
    class="max-h-40 shrink-0 overflow-y-auto border-t border-border bg-surface"
    aria-label="All problems"
  >
    <li v-for="entry in entries" :key="entry.id">
      <button
        type="button"
        class="w-full px-2 py-1 text-left text-[11px] transition-colors hover:bg-surface-muted"
        :class="severityClass(entry.severity)"
        @click="select(entry)"
      >
        {{ entry.message }}
      </button>
    </li>
  </ul>
</template>

<script setup lang="ts">
// Everything wrong with the project, in one place.
//
// Four sources that know nothing about each other — the graph validator, the
// engine's compiler, the engine's runtime and the sync layer — merged into one
// list. Four places to check is a user who checks none.
import { computed, ref } from "vue";

import {
  collectDiagnostics,
  worstSeverity,
  type DiagnosticSources,
  type StripEntry,
  type StripSeverity,
} from "@/lib/studio/graph";

const props = defineProps<{ sources: DiagnosticSources }>();
const emit = defineEmits<{ select: [StripEntry] }>();

const expanded = ref(false);
const entries = computed(() => collectDiagnostics(props.sources));
const worst = computed(() => worstSeverity(entries.value));

const badge = computed(() => {
  switch (worst.value) {
    case "error":
      return "ERR";
    case "warning":
      return "WARN";
    case "info":
      return "INFO";
    default:
      return "OK";
  }
});

const badgeClass = computed(() =>
  worst.value === "error"
    ? "text-danger"
    : worst.value === "warning"
      ? "text-warning"
      : "text-live",
);

const summary = computed(() =>
  entries.value.length === 0
    ? "No problems"
    : `${entries.value.length} ${entries.value.length === 1 ? "problem" : "problems"}`,
);

function severityClass(severity: StripSeverity): string {
  return severity === "error"
    ? "text-danger"
    : severity === "warning"
      ? "text-warning"
      : "text-muted-foreground";
}

/** Clicking a problem selects what it is about, so it can be fixed. */
function select(entry: StripEntry): void {
  emit("select", entry);
}
</script>
