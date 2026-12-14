<script setup lang="ts">
defineProps<{ validBudget: boolean }>();
const maxTokensPerPrompt = defineModel<number>("maxTokensPerPrompt", {
  required: true,
});
const timeoutMs = defineModel<number>("timeoutMs", { required: true });
const includeRecent = defineModel<boolean>("includeRecent", { required: true });
const excludeUserGraph = defineModel<boolean>("excludeUserGraph", {
  required: true,
});

function numericValue(event: Event) {
  return (event.target as HTMLInputElement).valueAsNumber;
}
</script>
<template>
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
      <p
        v-if="!validBudget"
        role="alert"
        class="mt-2 text-sm text-danger-foreground"
      >
        Enter positive whole numbers for the token limit and timeout.
      </p>
      <p v-else role="status" class="mt-2 text-sm">
        Up to {{ maxTokensPerPrompt }} estimated tokens per prompt ·
        {{ timeoutMs }} ms per retrieval ·
        {{
          includeRecent
            ? "Includes recent activity"
            : "Excludes recent activity"
        }}
      </p>
    </header>
    <div class="grid gap-3 sm:grid-cols-3">
      <label class="space-y-1">
        <span class="field-label">Max tokens / prompt</span>
        <input
          id="memory-token-limit"
          :value="Number.isNaN(maxTokensPerPrompt) ? null : maxTokensPerPrompt"
          @input="maxTokensPerPrompt = numericValue($event)"
          type="number"
          min="1"
          class="field-input"
        />
      </label>
      <label class="space-y-1">
        <span class="field-label">Timeout (ms)</span>
        <input
          id="memory-retrieval-timeout"
          :value="Number.isNaN(timeoutMs) ? null : timeoutMs"
          @input="timeoutMs = numericValue($event)"
          type="number"
          min="1"
          class="field-input"
        />
      </label>
      <label class="flex items-end gap-2 pb-2">
        <input v-model="includeRecent" type="checkbox" class="h-4 w-4" />
        <span class="text-sm text-foreground">Include recent window</span>
      </label>
      <label class="flex items-end gap-2 pb-2">
        <input v-model="excludeUserGraph" type="checkbox" class="h-4 w-4" />
        <span class="text-sm text-foreground"
          >Exclude project graph memory from chat</span
        >
      </label>
    </div>
  </section>
</template>
