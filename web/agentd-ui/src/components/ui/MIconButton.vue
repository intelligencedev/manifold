<template>
  <button
    type="button"
    :class="[
      'inline-grid shrink-0 place-items-center rounded-[var(--r-control)] border border-transparent text-muted-foreground transition-colors duration-150',
      'hover:border-border hover:bg-surface-muted hover:text-foreground',
      'focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
      size === 'sm' ? 'h-7 w-7' : 'h-8 w-8',
      pressed ? 'border-accent/35 bg-accent/10 text-foreground' : '',
    ]"
    :aria-pressed="pressed || undefined"
  >
    <slot />
  </button>
</template>

<script setup lang="ts">
withDefaults(
  defineProps<{
    size?: "sm" | "md";
    pressed?: boolean;
  }>(),
  { size: "md", pressed: false },
);
</script>
