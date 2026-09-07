<template>
  <div class="inline-flex flex-col items-center gap-1">
    <div
      ref="rootRef"
      class="halo-focus relative select-none touch-none rounded-full"
      :class="disabled ? 'cursor-not-allowed opacity-50' : 'cursor-ns-resize'"
      :style="{ width: `${size}px`, height: `${size}px` }"
      role="slider"
      :tabindex="disabled ? -1 : 0"
      :aria-label="label"
      :aria-valuemin="min"
      :aria-valuemax="max"
      :aria-valuenow="modelValue"
      :aria-valuetext="valueText"
      aria-orientation="vertical"
      :aria-disabled="disabled ? 'true' : undefined"
      data-orientation="vertical"
      @keydown="onKeydown"
      @pointerdown="onPointerDown"
      @dblclick="onDoubleClick"
    >
      <svg
        class="h-full w-full"
        :viewBox="`0 0 ${VIEW} ${VIEW}`"
        fill="none"
        aria-hidden="true"
      >
        <circle
          :cx="CENTER"
          :cy="CENTER"
          :r="RADIUS"
          stroke="rgb(var(--color-border))"
          stroke-width="4"
        />
        <path
          :d="arcPath"
          stroke="rgb(var(--color-accent))"
          stroke-width="4"
          stroke-linecap="round"
        />
        <line
          :x1="CENTER"
          :y1="CENTER"
          :x2="pointer.x"
          :y2="pointer.y"
          stroke="rgb(var(--color-foreground))"
          stroke-width="3"
          stroke-linecap="round"
        />
      </svg>
    </div>
    <span
      v-if="showValue"
      class="data text-[10px] tabular-nums text-muted-foreground"
      >{{ valueText }}</span
    >
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";

const VIEW = 48;
const CENTER = VIEW / 2;
const RADIUS = 18;
const SWEEP = 270;
const START = 135;

const props = withDefaults(
  defineProps<{
    modelValue: number;
    label: string;
    min?: number;
    max?: number;
    step?: number;
    fineStep?: number;
    default?: number;
    size?: number;
    unit?: string;
    curve?: "linear" | "log";
    disabled?: boolean;
    showValue?: boolean;
    format?: (value: number) => string;
  }>(),
  {
    min: 0,
    max: 1,
    step: 0.01,
    fineStep: undefined,
    default: undefined,
    size: 44,
    unit: "",
    curve: "linear",
    disabled: false,
    showValue: false,
    format: undefined,
  },
);

const emit = defineEmits<{
  "update:modelValue": [value: number];
}>();

const rootRef = ref<HTMLElement | null>(null);
const dragOrigin = ref<{ y: number; value: number } | null>(null);
const dragFine = ref(false);

const fineStepSize = computed(() => props.fineStep ?? props.step / 10);
const largeStepSize = computed(() => {
  const span = props.max - props.min;
  return span > 0 ? Math.max(props.step, span / 10) : props.step;
});
const resetValue = computed(() => props.default ?? props.min);

const ratio = computed(() => toRatio(props.modelValue));

const valueText = computed(() => {
  if (props.format) return props.format(props.modelValue);
  return props.unit
    ? `${props.modelValue} ${props.unit}`
    : String(props.modelValue);
});

const pointer = computed(() => {
  const angle = ((START + ratio.value * SWEEP) * Math.PI) / 180;
  return {
    x: CENTER + Math.cos(angle) * (RADIUS - 4),
    y: CENTER + Math.sin(angle) * (RADIUS - 4),
  };
});

const arcPath = computed(() => {
  const end = START + ratio.value * SWEEP;
  const from = polar(START);
  const to = polar(end);
  const large = ratio.value * SWEEP > 180 ? 1 : 0;
  return `M ${from.x} ${from.y} A ${RADIUS} ${RADIUS} 0 ${large} 1 ${to.x} ${to.y}`;
});

function polar(degrees: number) {
  const radians = (degrees * Math.PI) / 180;
  return {
    x: CENTER + Math.cos(radians) * RADIUS,
    y: CENTER + Math.sin(radians) * RADIUS,
  };
}

function clamp(value: number, low: number, high: number) {
  return Math.min(high, Math.max(low, value));
}

function decimalsOf(value: number) {
  const text = String(value);
  const dot = text.indexOf(".");
  return dot < 0 ? 0 : text.length - dot - 1;
}

// Log curves need a strictly positive domain; fall back to linear otherwise so
// DAW params such as filter cutoff can share one component.
const isLog = computed(
  () => props.curve === "log" && props.min > 0 && props.max > props.min,
);

function toRatio(value: number) {
  const span = props.max - props.min;
  if (span <= 0) return 0;
  if (isLog.value) {
    const low = Math.log(props.min);
    const high = Math.log(props.max);
    return clamp(
      (Math.log(clamp(value, props.min, props.max)) - low) / (high - low),
      0,
      1,
    );
  }
  return clamp((value - props.min) / span, 0, 1);
}

function fromRatio(next: number) {
  const bounded = clamp(next, 0, 1);
  if (isLog.value) {
    const low = Math.log(props.min);
    const high = Math.log(props.max);
    return Math.exp(low + bounded * (high - low));
  }
  return props.min + bounded * (props.max - props.min);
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

function onDoubleClick(event: MouseEvent) {
  if (props.disabled) return;
  event.preventDefault();
  commit(quantize(resetValue.value, props.step));
}

function onPointerMove(event: PointerEvent) {
  const origin = dragOrigin.value;
  if (!origin) return;
  // Up increases: screen Y grows downwards.
  const travel = (origin.y - event.clientY) / 140;
  const scale = dragFine.value ? 0.25 : 1;
  const next = fromRatio(toRatio(origin.value) + travel * scale);
  commit(quantize(next, dragFine.value ? fineStepSize.value : props.step));
}

function stopDrag() {
  dragOrigin.value = null;
  window.removeEventListener("pointermove", onPointerMove);
  window.removeEventListener("pointerup", stopDrag);
  window.removeEventListener("pointercancel", stopDrag);
}

function onPointerDown(event: PointerEvent) {
  if (props.disabled) return;
  rootRef.value?.focus?.();
  dragFine.value = event.shiftKey;
  dragOrigin.value = { y: event.clientY, value: props.modelValue };
  window.addEventListener("pointermove", onPointerMove);
  window.addEventListener("pointerup", stopDrag);
  window.addEventListener("pointercancel", stopDrag);
}

onBeforeUnmount(stopDrag);
</script>
