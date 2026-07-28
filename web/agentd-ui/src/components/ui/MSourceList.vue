<template>
  <div class="min-h-0 overflow-auto p-2">
    <p
      v-if="label"
      class="mb-1 px-2 pt-2 font-mono text-[9px] font-medium uppercase tracking-[0.13em] text-faint-foreground"
    >
      {{ label }}
    </p>
    <div class="space-y-0.5"><slot /></div>
  </div>
</template>

<script setup lang="ts">
defineProps<{ label?: string }>();
</script>
