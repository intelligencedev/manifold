<template>
  <div class="rounded-md border border-border/70 bg-background/60 p-3">
    <div class="flex items-center justify-between">
      <span class="text-xs font-semibold uppercase tracking-[0.12em] text-subtle-foreground">
        {{ label }}
      </span>
      <span
        v-if="!allowEmpty && !hasBinding"
        class="text-xs font-semibold text-destructive"
        >required</span
      >
    </div>
    <DropdownSelect
      :model-value="modelValue.mode"
      :options="modeOptions"
      size="sm"
      class="mt-2 w-full"
      :aria-label="`${label} binding mode`"
      @update:model-value="onMode"
    />
    <DropdownSelect
      v-if="modelValue.mode === 'specialist'"
      :model-value="modelValue.specialist"
      :options="specialistOptions"
      size="sm"
      class="mt-2 w-full"
      :placeholder="specialists.length ? 'Select specialist' : 'No specialists configured'"
      :aria-label="`${label} specialist`"
      @update:model-value="onSpecialist"
    />
    <input
      v-else-if="modelValue.mode === 'custom'"
      :value="modelValue.model"
      class="mt-2 min-h-[34px] w-full rounded-md border border-border bg-background px-2 text-sm outline-none transition focus:border-accent"
      :placeholder="`${label} model name`"
      @input="onModel"
    />
    <p v-else class="mt-2 text-xs text-subtle-foreground">
      Uses the primary model from Settings > Models.
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed } from "vue";
import DropdownSelect from "@/components/DropdownSelect.vue";
import type { DropdownOption } from "@/types/dropdown";

interface BindingValue {
  mode: "default" | "specialist" | "custom";
  specialist: string;
  model: string;
}

const props = defineProps<{
  label: string;
  specialists: string[];
  modelValue: BindingValue;
  allowEmpty?: boolean;
}>();

const emit = defineEmits<{ "update:modelValue": [value: BindingValue] }>();

const modeOptions: DropdownOption[] = [
  { id: "default", label: "Default model", value: "default" },
  { id: "specialist", label: "Existing specialist", value: "specialist" },
  { id: "custom", label: "Custom model", value: "custom" },
];

const specialistOptions = computed<DropdownOption[]>(() =>
  props.specialists.map((name) => ({ id: name, label: name, value: name })),
);

const hasBinding = computed(
  () =>
    props.modelValue.mode === "default" ||
    (props.modelValue.mode === "specialist" && !!props.modelValue.specialist) ||
    (props.modelValue.mode === "custom" && !!props.modelValue.model),
);

function onMode(mode: unknown) {
  emit("update:modelValue", {
    ...props.modelValue,
    mode: (mode as BindingValue["mode"]) ?? "default",
  });
}

function onSpecialist(name: unknown) {
  emit("update:modelValue", {
    ...props.modelValue,
    specialist: String(name ?? ""),
  });
}

function onModel(event: Event) {
  emit("update:modelValue", {
    ...props.modelValue,
    model: (event.target as HTMLInputElement).value,
  });
}
</script>
