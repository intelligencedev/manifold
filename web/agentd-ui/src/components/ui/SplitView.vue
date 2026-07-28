<template>
  <div
    :class="[
      'grid h-full min-h-0 min-w-0 overflow-hidden',
      secondary ? 'grid-cols-[var(--split-primary,220px)_minmax(0,1fr)]' : '',
    ]"
  >
    <aside
      v-if="secondary"
      class="split-view-source min-h-0 min-w-0 overflow-auto border-r border-border bg-muted"
    >
      <slot name="secondary" />
    </aside>
    <section class="min-h-0 min-w-0 overflow-auto"><slot /></section>
  </div>
</template>

<script setup lang="ts">
withDefaults(defineProps<{ secondary?: boolean }>(), { secondary: true });
</script>
