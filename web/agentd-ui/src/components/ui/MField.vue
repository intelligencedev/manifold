<template>
  <component
    :is="as"
    :value="modelValue"
    :type="as === 'input' ? type : undefined"
    :placeholder="placeholder"
    :disabled="disabled"
    :aria-invalid="invalid || undefined"
    class="halo-focus min-h-9 w-full rounded-[var(--r-control)] border border-border bg-input px-3 py-2 font-sans text-sm text-foreground outline-none placeholder:text-faint-foreground disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-danger"
    @input="onInput"
  />
</template>

<script setup lang="ts">
withDefaults(
  defineProps<{
    modelValue?: string | number;
    as?: "input" | "textarea";
    placeholder?: string;
    type?: string;
    disabled?: boolean;
    invalid?: boolean;
  }>(),
  {
    modelValue: "",
    as: "input",
    type: "text",
    disabled: false,
    invalid: false,
  },
);

const emit = defineEmits<{
  "update:modelValue": [value: string];
}>();

function onInput(event: Event) {
  emit("update:modelValue", (event.target as HTMLInputElement).value);
}
</script>
