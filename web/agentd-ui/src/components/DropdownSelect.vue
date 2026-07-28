<template>
  <div class="dropdown-select-wrapper" :class="wrapperClass">
    <label v-if="$slots.label || ariaLabel" class="sr-only" :for="id">
      <slot name="label">{{ ariaLabel }}</slot>
    </label>
    <select
      :id="id"
      v-model="selectedValue"
      :disabled="disabled"
      :required="required"
      :aria-label="ariaLabel"
      :title="title"
      :class="[baseClasses, sizeClasses, stateClasses, $attrs.class]"
      @mousedown.stop
      @pointerdown.stop
    >
      <option v-if="placeholder && !modelValue" value="" disabled>
        {{ placeholder }}
      </option>
      <option
        v-for="option in options"
        :key="option.id"
        :value="optionValue(option)"
        :disabled="option.disabled"
        :title="option.label"
      >
        {{ option.label }}
      </option>
    </select>
    <span class="dropdown-select-icon" :class="iconClasses" aria-hidden="true">
      ▼
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed, useAttrs } from "vue";
import type { DropdownOption, DropdownSize } from "@/types/dropdown";

interface Props {
  /** Array of options to display */
  options: DropdownOption[];
  /** Currently selected value */
  modelValue?: any;
  /** Placeholder text when no option is selected */
  placeholder?: string;
  /** Size variant */
  size?: DropdownSize;
  /** Whether the dropdown is disabled */
  disabled?: boolean;
  /** Whether the dropdown is required */
  required?: boolean;
  /** HTML id attribute */
  id?: string;
  /** ARIA label for accessibility */
  ariaLabel?: string;
  /** Title attribute for tooltip */
  title?: string;
}

interface Emits {
  (e: "update:modelValue", value: any): void;
}

const props = withDefaults(defineProps<Props>(), {
  size: "md",
  disabled: false,
  required: false,
});

const emit = defineEmits<Emits>();
const attrs = useAttrs();
const selectedValue = computed({
  get: () => props.modelValue,
  set: (value) => emit("update:modelValue", value),
});

// Compute wrapper classes
const wrapperClass = computed(
  () => "relative inline-flex min-w-0 items-center",
);

// Base classes that apply to all dropdowns (use theme tokens for consistency)
const baseClasses = computed(() =>
  [
    "dropdown-select",
    "appearance-none",
    "w-full",
    "min-w-0",
    "truncate",
    "border",
    "border-[rgb(var(--line-strong))]",
    "bg-surface",
    "text-foreground",
    "font-sans",
    "font-medium",
    "transition-colors",
    "focus-visible:outline",
    "focus-visible:outline-2",
    "focus-visible:outline-offset-2",
    "focus-visible:outline-ring",
  ].join(" "),
);

// Size-specific classes — keep border radius and color consistent; sizes affect spacing only
const sizeClasses = computed(() => {
  switch (props.size) {
    case "xs":
      return "h-7 pl-2 pr-7 py-1 text-xs rounded-[var(--r-control)]";
    case "sm":
      return "h-8 pl-2 pr-7 py-1 text-xs rounded-[var(--r-control)]";
    case "md":
      return "h-9 pl-3 pr-8 py-2 text-sm rounded-[var(--r-control)]";
    case "lg":
      return "h-10 pl-4 pr-9 py-2 text-base rounded-[var(--r-control)]";
    default:
      return "h-9 pl-3 pr-8 py-2 text-sm rounded-[var(--r-control)]";
  }
});

// State-dependent classes
const stateClasses = computed(() => {
  const classes: string[] = [];
  if (props.disabled) {
    classes.push("opacity-60", "cursor-not-allowed", "bg-surface-muted/30");
  } else {
    classes.push("cursor-pointer", "hover:bg-surface-muted");
  }
  return classes.join(" ");
});

// Icon classes
const iconClasses = computed(() => {
  const classes = [
    "pointer-events-none",
    "absolute",
    "top-1/2",
    "-translate-y-1/2",
    "text-subtle-foreground",
  ];

  // Keep a consistent icon offset so the visual feels the same everywhere
  classes.push("right-2.5", "text-[8px]");

  return classes.join(" ");
});

// Get the value to use for an option
function optionValue(option: DropdownOption): any {
  return option.value !== undefined ? option.value : option.id;
}
</script>

<style scoped>
/* Additional theme-aware styles if needed */
.dropdown-select {
  /* Ensure consistent styling across browsers */
  background-image: none;
}

/* Remove default dropdown arrow in IE/Edge */
.dropdown-select::-ms-expand {
  display: none;
}

/* Firefox-specific styles */
@-moz-document url-prefix() {
  .dropdown-select {
    text-indent: 0.01px;
    text-overflow: "";
  }
}
</style>
