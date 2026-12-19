<template>
  <header
    data-desktop-drag-region
    class="flex h-[var(--app-toolbar-height)] min-w-0 items-center gap-3 border-b border-border bg-background px-4"
  >
    <MIconButton
      v-if="showSidebarToggle"
      class="lg:hidden"
      aria-label="Toggle sidebar"
      @click="$emit('toggle-sidebar')"
    >
      <svg
        viewBox="0 0 24 24"
        class="h-4 w-4"
        fill="none"
        stroke="currentColor"
        stroke-width="1.5"
      >
        <rect x="3" y="4" width="18" height="16" rx="2" />
        <path d="M9 4v16" />
      </svg>
    </MIconButton>
    <div class="min-w-0 flex-1">
      <h1
        class="truncate text-[13px] font-semibold leading-tight text-foreground"
      >
        <span v-if="workspace" class="mr-2 font-medium text-subtle-foreground"
          >{{ workspace }} <span class="ml-2" aria-hidden="true">/</span></span
        >{{ title }}
      </h1>
      <p
        v-if="scope"
        class="mt-0.5 truncate font-mono text-[9px] uppercase tracking-[0.1em] text-faint-foreground"
      >
        {{ scope }}
      </p>
    </div>
    <div v-if="$slots.actions" class="flex shrink-0 items-center gap-1.5">
      <slot name="actions" />
    </div>
  </header>
</template>

<script setup lang="ts">
import MIconButton from "./MIconButton.vue";

withDefaults(
  defineProps<{
    title: string;
    workspace?: string;
    scope?: string;
    showSidebarToggle?: boolean;
  }>(),
  {
    showSidebarToggle: true,
  },
);
defineEmits<{ "toggle-sidebar": [] }>();
</script>
