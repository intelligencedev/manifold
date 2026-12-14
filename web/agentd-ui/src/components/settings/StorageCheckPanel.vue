<template>
  <section
    aria-labelledby="storage-check-heading"
    class="max-w-xl space-y-4 text-sm text-foreground"
  >
    <h3 id="storage-check-heading" class="font-semibold">Storage check</h3>
    <p>
      Manifold checks the file and tests search locally. It leaves your data
      unchanged. The check can take up to 30 seconds.
    </p>
    <div class="flex flex-wrap gap-2">
      <AppButton
        size="sm"
        variant="accent"
        :disabled="!!busy"
        @click="run('profile')"
        >Check Storage</AppButton
      >
      <AppButton size="sm" :disabled="!!busy" @click="run('copy')"
        >Check a Copy…</AppButton
      >
    </div>
    <div role="status" aria-atomic="true">
      <p v-if="busy">
        {{ busy === "save" ? "Saving report…" : "Checking storage…" }}
      </p>
      <div
        v-else-if="result"
        class="space-y-2 rounded-md border border-border/70 bg-surface-muted/50 p-4"
      >
        <p class="font-semibold">
          {{ result.source === "profile" ? "Active profile" : "Selected copy" }}
        </p>
        <p>{{ result.message }}</p>
        <p v-if="result.summary" class="text-subtle-foreground">
          {{ result.summary }}
        </p>
        <p v-if="saved">Report saved.</p>
      </div>
    </div>
    <p v-if="error" role="alert" class="text-danger-foreground">{{ error }}</p>
    <p class="text-xs text-subtle-foreground">
      The JSON report includes check results and file statistics. It excludes
      database contents, private paths and raw errors.
    </p>
    <AppButton size="sm" :disabled="!!busy || !result" @click="run('save')"
      >Save Report…</AppButton
    >
  </section>
</template>

<script setup lang="ts">
import AppButton from "@/components/ui/AppButton.vue";
import { useStorageCheck } from "@/composables/useStorageCheck";

const { busy, result, saved, error, run } = useStorageCheck();
</script>
