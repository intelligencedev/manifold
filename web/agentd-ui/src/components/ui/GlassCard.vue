<template>
  <component :is="as" :class="classes">
    <slot />
  </component>
</template>

<script setup lang="ts">
import { computed } from "vue";

type GlassCardTag = keyof HTMLElementTagNameMap;

const props = defineProps<{
  as?: GlassCardTag;
  padded?: boolean;
  interactive?: boolean;
  subtle?: boolean;
  flat?: boolean;
}>();

const classes = computed(() => [
  "relative w-full text-foreground transition-colors duration-150",
  props.flat ? "" : "halo-surface border border-border bg-surface",
  props.interactive && !props.flat ? "hover:border-accent hover:bg-muted" : "",
  props.subtle && !props.flat ? "bg-muted" : "",
  props.padded === false ? "p-0" : "p-4",
]);

const as = computed(() => props.as || "div");
</script>
