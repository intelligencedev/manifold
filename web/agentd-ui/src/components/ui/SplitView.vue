<template>
  <div
    ref="rootRef"
    :class="[
      'grid h-full min-h-0 min-w-0 overflow-hidden',
      secondary ? columnsClass : '',
    ]"
    :style="rootStyle"
  >
    <aside
      v-if="secondary"
      class="split-view-source min-h-0 min-w-0 overflow-auto border-r border-border bg-muted"
    >
      <slot name="secondary" />
    </aside>
    <div
      v-if="secondary && resizable"
      class="split-view-divider halo-focus relative w-1 shrink-0 cursor-col-resize touch-none bg-transparent hover:bg-accent/30"
      role="separator"
      tabindex="0"
      aria-orientation="vertical"
      :aria-label="dividerLabel"
      :aria-valuemin="minPrimary"
      :aria-valuemax="maxPrimary"
      :aria-valuenow="primarySize"
      @keydown="onKeydown"
      @pointerdown="onPointerDown"
    />
    <section class="min-h-0 min-w-0 overflow-auto"><slot /></section>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from "vue";

const props = withDefaults(
  defineProps<{
    secondary?: boolean;
    resizable?: boolean;
    primarySize?: number;
    minPrimary?: number;
    minSecondary?: number;
    maxPrimary?: number;
    keyboardStep?: number;
    dividerLabel?: string;
  }>(),
  {
    secondary: true,
    resizable: false,
    primarySize: 220,
    minPrimary: 140,
    minSecondary: 240,
    maxPrimary: 640,
    keyboardStep: 16,
    dividerLabel: "Resize panels",
  },
);

const emit = defineEmits<{
  "update:primarySize": [value: number];
}>();

const rootRef = ref<HTMLElement | null>(null);
const dragOrigin = ref<{ x: number; size: number } | null>(null);

// Only the resizable mode owns layout state; the default rendering stays byte
// for byte what non-resizable consumers already depend on.
const columnsClass = computed(() =>
  props.resizable
    ? "grid-cols-[var(--split-primary,220px)_auto_minmax(0,1fr)]"
    : "grid-cols-[var(--split-primary,220px)_minmax(0,1fr)]",
);

const rootStyle = computed(() =>
  props.secondary && props.resizable
    ? { "--split-primary": `${props.primarySize}px` }
    : undefined,
);

function effectiveMax() {
  const width = rootRef.value?.getBoundingClientRect().width ?? 0;
  if (width > 0) {
    return Math.max(
      props.minPrimary,
      Math.min(props.maxPrimary, width - props.minSecondary),
    );
  }
  return Math.max(props.minPrimary, props.maxPrimary);
}

function clampSize(value: number) {
  return Math.round(
    Math.min(effectiveMax(), Math.max(props.minPrimary, value)),
  );
}

function commit(next: number) {
  const clamped = clampSize(next);
  if (clamped === props.primarySize) return;
  emit("update:primarySize", clamped);
}

function onKeydown(event: KeyboardEvent) {
  const step = event.shiftKey ? 1 : props.keyboardStep;
  switch (event.key) {
    case "ArrowLeft":
      event.preventDefault();
      commit(props.primarySize - step);
      break;
    case "ArrowRight":
      event.preventDefault();
      commit(props.primarySize + step);
      break;
    case "Home":
      event.preventDefault();
      commit(props.minPrimary);
      break;
    case "End":
      event.preventDefault();
      commit(effectiveMax());
      break;
    default:
      break;
  }
}

function onPointerMove(event: PointerEvent) {
  const origin = dragOrigin.value;
  if (!origin) return;
  commit(origin.size + (event.clientX - origin.x));
}

function stopDrag() {
  dragOrigin.value = null;
  window.removeEventListener("pointermove", onPointerMove);
  window.removeEventListener("pointerup", stopDrag);
  window.removeEventListener("pointercancel", stopDrag);
}

function onPointerDown(event: PointerEvent) {
  if (!props.resizable) return;
  event.preventDefault();
  (event.currentTarget as HTMLElement | null)?.focus?.();
  dragOrigin.value = { x: event.clientX, size: props.primarySize };
  window.addEventListener("pointermove", onPointerMove);
  window.addEventListener("pointerup", stopDrag);
  window.addEventListener("pointercancel", stopDrag);
}

onBeforeUnmount(stopDrag);
</script>

<style scoped>
/* Mirrors the .split-view-source collapse in assets/orbital.css: once the
   source pane is hidden there is nothing left to resize. */
@media (max-width: 940px) {
  .split-view-divider {
    display: none;
  }

  .split-view-divider ~ section {
    grid-column: 1 / -1;
  }
}
</style>
