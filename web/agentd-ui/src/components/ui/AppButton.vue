<template>
  <button
    v-bind="forwardedAttrs"
    :type="resolvedType"
    :disabled="isDisabled"
    :aria-busy="loading ? 'true' : undefined"
    :data-loading="loading ? 'true' : undefined"
    :class="classes"
  >
    <span class="relative inline-flex items-center justify-center gap-2">
      <svg
        v-if="loading"
        class="h-[1em] w-[1em] animate-spin"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="2"
        aria-hidden="true"
      >
        <circle class="opacity-25" cx="12" cy="12" r="9" />
        <path class="opacity-80" d="M21 12a9 9 0 0 0-9-9" />
      </svg>
      <slot />
    </span>
  </button>
</template>

<script setup lang="ts">
import { computed, useAttrs } from "vue";

type ButtonType = "button" | "submit" | "reset";

defineOptions({
  inheritAttrs: false,
});

const props = withDefaults(
  defineProps<{
    variant?: "neutral" | "accent" | "run" | "danger" | "ghost";
    size?: "xs" | "sm" | "md";
    loading?: boolean;
    disabled?: boolean;
    pressed?: boolean;
    block?: boolean;
  }>(),
  {
    variant: "neutral",
    size: "md",
    loading: false,
    disabled: false,
    pressed: false,
    block: false,
  },
);

const attrs = useAttrs();

const isDisabled = computed(() => props.disabled || props.loading);

const resolvedType = computed<ButtonType>(() => {
  const type = attrs.type;
  if (type === "submit" || type === "reset") {
    return type;
  }
  return "button";
});

const forwardedAttrs = computed(() => {
  const { class: _class, type: _type, disabled: _disabled, ...rest } = attrs;
  return rest;
});

const classes = computed(() => {
  const base = [
    "group relative inline-flex select-none items-center justify-center overflow-hidden rounded-[var(--r-control)] border font-sans text-[13px] font-semibold transition-[background-color,border-color,color,opacity] duration-150 ease-out",
    "focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
    "disabled:cursor-not-allowed disabled:opacity-55",
  ];

  const sizes = {
    xs: "min-h-7 px-2.5 py-1 text-xs",
    sm: "min-h-8 px-3 py-1.5 text-[13px]",
    md: "min-h-9 px-3.5 py-2 text-sm",
  };

  const variants = {
    neutral:
      "border-[rgb(var(--line-strong))] bg-surface-muted text-foreground hover:bg-input",
    accent:
      "border-accent bg-accent text-[rgb(var(--accent-foreground))] hover:bg-[rgb(var(--accent-hi))]",
    run: "border-live/45 bg-transparent text-live hover:border-live hover:bg-live/5",
    danger:
      "border-danger/50 bg-[rgb(var(--color-danger)_/_0.10)] text-danger hover:bg-[rgb(var(--color-danger)_/_0.18)]",
    ghost:
      "border-transparent bg-transparent text-muted-foreground hover:bg-surface-muted hover:text-foreground",
  };

  return [
    ...base,
    sizes[props.size],
    variants[props.variant],
    props.block ? "w-full" : "",
    props.loading ? "cursor-progress" : "",
    props.pressed ? "border-accent bg-input text-foreground" : "",
    attrs.class,
  ];
});
</script>
