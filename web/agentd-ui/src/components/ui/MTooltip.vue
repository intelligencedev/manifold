<template>
  <span
    class="relative inline-flex"
    :aria-describedby="visible ? tooltipId : undefined"
    @mouseenter="schedule"
    @mouseleave="hide"
    @focusin="show"
    @focusout="hide"
    @keydown="onKeydown"
  >
    <slot />
    <span
      v-if="visible"
      :id="tooltipId"
      role="tooltip"
      class="pointer-events-none absolute z-50 w-max max-w-[240px] whitespace-pre-line rounded-[var(--r-control)] border border-[rgb(var(--line-strong))] bg-surface px-2 py-1 font-sans text-xs text-foreground"
      :class="placementClass"
      >{{ content }}</span
    >
  </span>
</template>

<script lang="ts">
type Placement = "top" | "bottom" | "left" | "right";

let tooltipSeq = 0;

function nextTooltipId() {
  tooltipSeq += 1;
  return `m-tooltip-${tooltipSeq}`;
}
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";

const props = withDefaults(
  defineProps<{
    content: string;
    placement?: Placement;
    delay?: number;
    disabled?: boolean;
  }>(),
  { placement: "top", delay: 200, disabled: false },
);

const tooltipId = nextTooltipId();

const visible = ref(false);
const timer = ref<ReturnType<typeof setTimeout> | null>(null);

const placementClass = computed(() => {
  switch (props.placement) {
    case "bottom":
      return "left-1/2 top-full mt-1.5 -translate-x-1/2";
    case "left":
      return "right-full top-1/2 mr-1.5 -translate-y-1/2";
    case "right":
      return "left-full top-1/2 ml-1.5 -translate-y-1/2";
    default:
      return "bottom-full left-1/2 mb-1.5 -translate-x-1/2";
  }
});

function clearTimer() {
  if (timer.value !== null) {
    clearTimeout(timer.value);
    timer.value = null;
  }
}

function show() {
  if (props.disabled || !props.content) return;
  clearTimer();
  visible.value = true;
}

function schedule() {
  if (props.disabled || !props.content) return;
  if (props.delay <= 0) {
    show();
    return;
  }
  clearTimer();
  timer.value = setTimeout(() => {
    timer.value = null;
    visible.value = true;
  }, props.delay);
}

function hide() {
  clearTimer();
  visible.value = false;
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === "Escape" && visible.value) {
    event.stopPropagation();
    hide();
  }
}

onBeforeUnmount(clearTimer);

defineExpose({ show, hide });
</script>
