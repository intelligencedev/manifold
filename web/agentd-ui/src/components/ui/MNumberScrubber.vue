<template>
  <input
    ref="inputRef"
    type="text"
    inputmode="decimal"
    role="spinbutton"
    class="data halo-focus min-h-7 w-full rounded-[var(--r-control)] border border-border bg-input px-2 py-1 text-right text-xs tabular-nums text-foreground outline-none disabled:cursor-not-allowed disabled:opacity-50"
    :class="disabled ? '' : 'cursor-ew-resize focus:cursor-text'"
    :value="editing ? draft : displayValue"
    :aria-label="label"
    :aria-valuemin="min"
    :aria-valuemax="max"
    :aria-valuenow="modelValue"
    :aria-valuetext="displayValue"
    :disabled="disabled"
    @pointerdown="onPointerDown"
    @focus="onFocus"
    @blur="onBlur"
    @input="onInput"
    @keydown="onKeydown"
  />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";

const props = withDefaults(
  defineProps<{
    modelValue: number;
    label: string;
    min?: number;
    max?: number;
    step?: number;
    fineStep?: number;
    precision?: number;
    unit?: string;
    disabled?: boolean;
  }>(),
  {
    min: Number.NEGATIVE_INFINITY,
    max: Number.POSITIVE_INFINITY,
    step: 1,
    fineStep: undefined,
    precision: 0,
    unit: "",
    disabled: false,
  },
);

const emit = defineEmits<{
  "update:modelValue": [value: number];
}>();

const inputRef = ref<HTMLInputElement | null>(null);
const editing = ref(false);
const draft = ref("");
const dragOrigin = ref<{ x: number; value: number } | null>(null);
const dragFine = ref(false);

const fineStepSize = computed(() => props.fineStep ?? props.step / 10);

const displayValue = computed(() => {
  const text = props.modelValue.toFixed(props.precision);
  return props.unit ? `${text}${props.unit}` : text;
});

function clamp(value: number) {
  return Math.min(props.max, Math.max(props.min, value));
}

function round(value: number) {
  return Number(
    clamp(value).toFixed(Math.min(10, Math.max(0, props.precision))),
  );
}

function commit(next: number) {
  if (props.disabled) return;
  const rounded = round(next);
  if (rounded === props.modelValue || Number.isNaN(rounded)) return;
  emit("update:modelValue", rounded);
}

function onFocus() {
  if (props.disabled) return;
  editing.value = true;
  draft.value = String(props.modelValue);
}

function onBlur() {
  applyDraft();
  editing.value = false;
}

function applyDraft() {
  if (!editing.value) return;
  const parsed = Number.parseFloat(draft.value);
  if (Number.isFinite(parsed)) commit(parsed);
}

function onInput(event: Event) {
  draft.value = (event.target as HTMLInputElement).value;
}

function onKeydown(event: KeyboardEvent) {
  if (props.disabled) return;
  const stepSize = event.shiftKey ? fineStepSize.value : props.step;

  if (event.key === "Enter") {
    event.preventDefault();
    applyDraft();
    draft.value = String(props.modelValue);
    return;
  }
  if (event.key === "Escape") {
    event.preventDefault();
    draft.value = String(props.modelValue);
    inputRef.value?.blur?.();
    return;
  }
  if (event.key === "ArrowUp" || event.key === "ArrowDown") {
    event.preventDefault();
    const delta = event.key === "ArrowUp" ? stepSize : -stepSize;
    const parsed = editing.value ? Number.parseFloat(draft.value) : Number.NaN;
    const base = Number.isFinite(parsed) ? parsed : props.modelValue;
    const next = round(base + delta);
    commit(next);
    draft.value = String(next);
  }
}

function onPointerMove(event: PointerEvent) {
  const origin = dragOrigin.value;
  if (!origin) return;
  const stepSize = dragFine.value ? fineStepSize.value : props.step;
  const steps = Math.round((event.clientX - origin.x) / 4);
  const next = round(origin.value + steps * stepSize);
  draft.value = String(next);
  commit(next);
}

function stopDrag() {
  dragOrigin.value = null;
  window.removeEventListener("pointermove", onPointerMove);
  window.removeEventListener("pointerup", stopDrag);
  window.removeEventListener("pointercancel", stopDrag);
}

function onPointerDown(event: PointerEvent) {
  if (props.disabled || editing.value) return;
  dragFine.value = event.shiftKey;
  dragOrigin.value = { x: event.clientX, value: props.modelValue };
  window.addEventListener("pointermove", onPointerMove);
  window.addEventListener("pointerup", stopDrag);
  window.addEventListener("pointercancel", stopDrag);
}

onBeforeUnmount(stopDrag);
</script>
