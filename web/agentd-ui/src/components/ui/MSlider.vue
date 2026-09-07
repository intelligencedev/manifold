<template>
  <div
    ref="rootRef"
    class="halo-focus relative select-none touch-none"
    :class="[
      orientation === 'horizontal' ? 'h-4 w-full' : 'h-full w-4',
      disabled ? 'cursor-not-allowed opacity-50' : 'cursor-pointer',
    ]"
    role="slider"
    :tabindex="disabled ? -1 : 0"
    :aria-label="label"
    :aria-valuemin="min"
    :aria-valuemax="max"
    :aria-valuenow="modelValue"
    :aria-valuetext="valueText"
    :aria-orientation="orientation"
    :aria-disabled="disabled ? 'true' : undefined"
    :data-orientation="orientation"
    @keydown="onKeydown"
    @pointerdown="onPointerDown"
  >
    <div
      aria-hidden="true"
      class="absolute rounded-[var(--r-chip)] border border-border bg-muted"
      :class="
        orientation === 'horizontal'
          ? 'inset-x-0 top-1/2 h-1.5 -translate-y-1/2'
          : 'inset-y-0 left-1/2 w-1.5 -translate-x-1/2'
      "
    >
      <div
        class="absolute rounded-[var(--r-chip)] bg-accent"
        :style="fillStyle"
      />
    </div>
    <div
      aria-hidden="true"
      class="absolute h-3 w-3 rounded-full border border-[rgb(var(--line-strong))] bg-surface"
      :style="thumbStyle"
    />
  </div>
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
    orientation?: "horizontal" | "vertical";
    disabled?: boolean;
    format?: (value: number) => string;
  }>(),
  {
    min: 0,
    max: 1,
    step: 0.01,
    fineStep: undefined,
    orientation: "horizontal",
    disabled: false,
    format: undefined,
  },
);

const emit = defineEmits<{
  "update:modelValue": [value: number];
}>();

const rootRef = ref<HTMLElement | null>(null);

const fineStepSize = computed(() => props.fineStep ?? props.step / 10);
const largeStepSize = computed(() => {
  const span = props.max - props.min;
  return span > 0 ? Math.max(props.step, span / 10) : props.step;
});

const ratio = computed(() => {
  const span = props.max - props.min;
  if (span <= 0) return 0;
  return clamp((props.modelValue - props.min) / span, 0, 1);
});

const valueText = computed(() =>
  props.format ? props.format(props.modelValue) : String(props.modelValue),
);

const fillStyle = computed(() =>
  props.orientation === "horizontal"
    ? { left: "0", top: "0", bottom: "0", width: `${ratio.value * 100}%` }
    : { left: "0", right: "0", bottom: "0", height: `${ratio.value * 100}%` },
);

const thumbStyle = computed(() =>
  props.orientation === "horizontal"
    ? {
        left: `calc(${ratio.value * 100}% - 6px)`,
        top: "50%",
        transform: "translateY(-50%)",
      }
    : {
        bottom: `calc(${ratio.value * 100}% - 6px)`,
        left: "50%",
        transform: "translateX(-50%)",
      },
);

function clamp(value: number, low: number, high: number) {
  return Math.min(high, Math.max(low, value));
}

function decimalsOf(value: number) {
  const text = String(value);
  const dot = text.indexOf(".");
  return dot < 0 ? 0 : text.length - dot - 1;
}

function quantize(raw: number, stepSize: number) {
  const size = stepSize > 0 ? stepSize : 1;
  const snapped = props.min + Math.round((raw - props.min) / size) * size;
  const decimals = Math.min(
    10,
    Math.max(decimalsOf(size), decimalsOf(props.min)),
  );
  return Number(clamp(snapped, props.min, props.max).toFixed(decimals));
}

function commit(next: number) {
  if (props.disabled) return;
  if (next === props.modelValue) return;
  emit("update:modelValue", next);
}

function onKeydown(event: KeyboardEvent) {
  if (props.disabled) return;
  const stepSize = event.shiftKey ? fineStepSize.value : props.step;
  let next: number;

  switch (event.key) {
    case "ArrowRight":
    case "ArrowUp":
      next = props.modelValue + stepSize;
      break;
    case "ArrowLeft":
    case "ArrowDown":
      next = props.modelValue - stepSize;
      break;
    case "PageUp":
      next = props.modelValue + largeStepSize.value;
      break;
    case "PageDown":
      next = props.modelValue - largeStepSize.value;
      break;
    case "Home":
      next = props.min;
      break;
    case "End":
      next = props.max;
      break;
    default:
      return;
  }

  event.preventDefault();
  commit(quantize(next, stepSize));
}

function valueFromPointer(event: PointerEvent) {
  const root = rootRef.value;
  if (!root) return null;
  const rect = root.getBoundingClientRect();
  const span = props.max - props.min;
  if (span <= 0) return null;

  if (props.orientation === "horizontal") {
    if (rect.width <= 0) return null;
    const next = clamp((event.clientX - rect.left) / rect.width, 0, 1);
    return quantize(props.min + next * span, props.step);
  }

  if (rect.height <= 0) return null;
  const next = clamp((rect.bottom - event.clientY) / rect.height, 0, 1);
  return quantize(props.min + next * span, props.step);
}

function onPointerMove(event: PointerEvent) {
  const next = valueFromPointer(event);
  if (next !== null) commit(next);
}

function stopDrag() {
  window.removeEventListener("pointermove", onPointerMove);
  window.removeEventListener("pointerup", stopDrag);
  window.removeEventListener("pointercancel", stopDrag);
}

function onPointerDown(event: PointerEvent) {
  if (props.disabled) return;
  rootRef.value?.focus?.();
  const next = valueFromPointer(event);
  if (next !== null) commit(next);
  window.addEventListener("pointermove", onPointerMove);
  window.addEventListener("pointerup", stopDrag);
  window.addEventListener("pointercancel", stopDrag);
}

onBeforeUnmount(stopDrag);
</script>
