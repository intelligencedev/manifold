<template>
  <aside
    v-if="open"
    class="inspector-pane h-full min-h-0 w-[var(--inspector-width,300px)] overflow-auto border-l border-border bg-muted p-4"
  >
    <header class="mb-4 flex h-8 items-center gap-2">
      <h2 class="min-w-0 flex-1 truncate text-sm font-semibold text-foreground">
        {{ title }}
      </h2>
      <slot name="actions" />
    </header>
    <slot />
  </aside>
</template>

<script setup lang="ts">
withDefaults(defineProps<{ open?: boolean; title: string }>(), { open: true });
</script>
