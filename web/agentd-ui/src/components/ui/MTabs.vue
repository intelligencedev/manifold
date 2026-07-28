<template>
  <div class="flex min-h-9 items-end border-b border-border" role="tablist">
    <button
      v-for="tab in tabs"
      :key="tab.value"
      type="button"
      role="tab"
      :aria-selected="tab.value === modelValue"
      :class="[
        'halo-focus min-h-8 border-b-2 px-3 py-1.5 text-[13px] font-medium transition-colors',
        tab.value === modelValue
          ? 'border-accent text-foreground'
          : 'border-transparent text-muted-foreground hover:text-foreground',
      ]"
      @click="$emit('update:modelValue', tab.value)"
    >
      {{ tab.label }}
    </button>
  </div>
</template>

<script setup lang="ts">
defineEmits<{
  "update:modelValue": [value: string];
}>();

defineProps<{
  modelValue: string;
  tabs: Array<{ value: string; label: string }>;
}>();
</script>
