<template>
  <!-- Phase 0 ships the workstation's shape, not its panels. Each placeholder
       names the panel that will occupy the slot and the phase that fills it, so
       the layout can be reviewed and the roadmap stays visible in the product
       rather than only in the plan. -->
  <div
    class="flex min-w-0 flex-col justify-center gap-1 bg-surface p-4"
    :aria-label="`${title} panel placeholder`"
    role="group"
  >
    <div class="flex items-baseline gap-2">
      <h2 class="text-sm font-semibold text-foreground">{{ title }}</h2>
      <span
        class="font-mono text-[10px] uppercase tracking-[0.12em] text-faint-foreground"
      >
        arrives in {{ phase }}
      </span>
    </div>
    <p class="text-xs text-subtle-foreground">{{ note }}</p>
  </div>
</template>

<script setup lang="ts">
defineProps<{ title: string; phase: string; note: string }>();
</script>
