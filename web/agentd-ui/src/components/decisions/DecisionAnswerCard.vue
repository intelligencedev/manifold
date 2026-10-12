<template>
  <article class="rounded-3 border border-border bg-surface p-4">
    <div class="flex items-start justify-between gap-3">
      <div>
        <h3 class="font-mono text-sm font-medium">{{ answer.name }}</h3>
        <p
          class="mt-1 text-xl font-semibold"
          :class="answer.error ? 'text-warning' : 'text-foreground'"
        >
          {{
            answer.error
              ? answer.type === "refusal"
                ? "Refused"
                : "Question error"
              : answer.value
          }}
        </p>
      </div>
      <span
        class="rounded-3 border border-border px-2 py-1 font-mono text-[10px] text-muted-foreground"
        >{{ answer.type }}</span
      >
    </div>
    <p v-if="answer.error" class="mt-2 text-sm text-warning">
      {{ answer.error }}
    </p>
    <div v-else class="mt-4 space-y-2">
      <div v-for="(p, i) in answer.probabilities" :key="i">
        <div class="mb-1 flex justify-between gap-3 text-xs">
          <span class="break-words text-muted-foreground">{{ p.label }}</span
          ><span class="shrink-0 font-mono"
            >{{ (p.probability * 100).toFixed(1) }}%</span
          >
        </div>
        <div class="h-1.5 overflow-hidden rounded-full bg-muted">
          <div
            class="h-full rounded-full bg-accent"
            :style="{
              width: `${Math.max(0, Math.min(1, p.probability)) * 100}%`,
            }"
          />
        </div>
      </div>
      <p
        v-if="answer.confidence !== undefined"
        class="pt-1 text-xs text-subtle-foreground"
      >
        Provider confidence: {{ (answer.confidence * 100).toFixed(1) }}%
      </p>
    </div>
  </article>
</template>

<script setup lang="ts">
import type { DecisionAnswer } from "@/lib/decisions";
defineProps<{ answer: DecisionAnswer }>();
</script>
