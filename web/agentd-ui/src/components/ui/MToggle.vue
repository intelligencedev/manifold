<template>
  <button
    type="button"
    role="switch"
    class="halo-focus inline-flex h-5 w-9 shrink-0 items-center rounded-full border p-[2px] transition-colors duration-150"
    :class="[
      modelValue
        ? 'border-accent bg-accent'
        : 'border-[rgb(var(--line-strong))] bg-muted',
      disabled ? 'cursor-not-allowed opacity-50' : 'cursor-pointer',
    ]"
    :aria-checked="modelValue ? 'true' : 'false'"
    :aria-label="label"
    :disabled="disabled"
    @click="toggle"
    @keydown="onKeydown"
  >
    <span
      aria-hidden="true"
      class="h-3.5 w-3.5 rounded-full border border-[rgb(var(--line-strong))] transition-transform duration-150"
      :class="
        modelValue
          ? 'translate-x-4 bg-[rgb(var(--color-accent-foreground))]'
          : 'translate-x-0 bg-surface'
      "
    />
  </button>
</template>

<script setup lang="ts">
const props = withDefaults(
  defineProps<{
    modelValue: boolean;
    label: string;
    disabled?: boolean;
  }>(),
  { disabled: false },
);

const emit = defineEmits<{
  "update:modelValue": [value: boolean];
}>();

function toggle() {
  if (props.disabled) return;
  emit("update:modelValue", !props.modelValue);
}

function onKeydown(event: KeyboardEvent) {
  if (event.key !== " " && event.key !== "Enter" && event.key !== "Spacebar") {
    return;
  }
  // Claim the native activation so the browser does not fire a second click.
  event.preventDefault();
  toggle();
}
</script>
