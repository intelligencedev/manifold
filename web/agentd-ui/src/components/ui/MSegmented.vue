<template>
  <div
    class="inline-flex items-center gap-px rounded-[var(--r-control)] border border-border bg-muted p-0.5"
  >
    <button
      v-for="option in options"
      :key="option.value"
      type="button"
      :class="[
        'halo-focus min-h-7 rounded-[3px] border border-transparent px-2.5 py-1 font-sans text-xs font-medium text-muted-foreground transition-colors',
        option.value === modelValue
          ? 'border-border bg-surface text-foreground'
          : 'hover:bg-surface-muted hover:text-foreground',
      ]"
      @click="$emit('update:modelValue', option.value)"
    >
      {{ option.label }}
    </button>
  </div>
</template>

<script setup lang="ts">
defineEmits<{
  "update:modelValue": [value: string];
}>();

defineProps<{
  modelValue: string;
  options: Array<{ value: string; label: string }>;
}>();
</script>
