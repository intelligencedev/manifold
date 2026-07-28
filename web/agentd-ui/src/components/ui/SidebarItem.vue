<template>
  <component
    :is="to ? RouterLink : 'button'"
    :to="to"
    :type="to ? undefined : 'button'"
    :class="[
      'group flex h-8 w-full items-center gap-2.5 rounded-[var(--r-control)] border px-2 text-left text-[12px] transition-colors',
      active
        ? 'border-accent/25 bg-accent/10 text-foreground'
        : 'border-transparent text-muted-foreground hover:bg-surface-muted hover:text-foreground',
      collapsed ? 'justify-center px-0' : '',
    ]"
  >
    <span class="grid h-5 w-5 shrink-0 place-items-center"
      ><slot name="icon"
    /></span>
    <span v-if="!collapsed" class="min-w-0 flex-1 truncate"><slot /></span>
    <slot v-if="!collapsed" name="suffix" />
  </component>
</template>

<script setup lang="ts">
import { RouterLink, type RouteLocationRaw } from "vue-router";

defineProps<{
  to?: RouteLocationRaw;
  active?: boolean;
  collapsed?: boolean;
}>();
</script>
