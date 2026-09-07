<template>
  <div ref="rootRef" class="relative inline-flex" @keydown="onKeydown">
    <div
      ref="triggerRef"
      class="inline-flex"
      data-popover-trigger=""
      @click="toggle"
      @keydown.enter.prevent="toggle"
    >
      <slot name="trigger" :open="isOpen" />
    </div>
    <div
      v-if="isOpen"
      ref="panelRef"
      class="absolute z-50 min-w-[200px] rounded-[var(--r-card)] border border-[rgb(var(--line-strong))] bg-surface p-3"
      :class="placementClass"
      role="dialog"
      tabindex="-1"
      :aria-label="label"
      @keydown="onPanelKeydown"
    >
      <slot :close="close" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";

const props = withDefaults(
  defineProps<{
    open?: boolean;
    placement?: "bottom" | "top" | "left" | "right";
    label?: string;
    disabled?: boolean;
  }>(),
  {
    open: undefined,
    placement: "bottom",
    label: "Popover",
    disabled: false,
  },
);

const emit = defineEmits<{
  "update:open": [value: boolean];
}>();

const rootRef = ref<HTMLElement | null>(null);
const triggerRef = ref<HTMLElement | null>(null);
const panelRef = ref<HTMLElement | null>(null);
const uncontrolled = ref(false);

const isOpen = computed(() => props.open ?? uncontrolled.value);

const placementClass = computed(() => {
  switch (props.placement) {
    case "top":
      return "bottom-full left-0 mb-1.5";
    case "left":
      return "right-full top-0 mr-1.5";
    case "right":
      return "left-full top-0 ml-1.5";
    default:
      return "left-0 top-full mt-1.5";
  }
});

function setOpen(next: boolean) {
  uncontrolled.value = next;
  emit("update:open", next);
}

function toggle() {
  if (props.disabled) return;
  setOpen(!isOpen.value);
}

function close() {
  if (!isOpen.value) return;
  setOpen(false);
  triggerRef.value?.querySelector<HTMLElement>(focusableSelector)?.focus?.();
}

const focusableSelector =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

function focusable(): HTMLElement[] {
  const panel = panelRef.value;
  if (!panel) return [];
  return Array.from(panel.querySelectorAll<HTMLElement>(focusableSelector));
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === "Escape" && isOpen.value) {
    event.preventDefault();
    event.stopPropagation();
    close();
  }
}

function onPanelKeydown(event: KeyboardEvent) {
  if (event.key !== "Tab") return;
  const items = focusable();
  if (items.length === 0) {
    event.preventDefault();
    return;
  }
  const first = items[0];
  const last = items[items.length - 1];
  const active = document.activeElement;

  if (event.shiftKey && (active === first || active === panelRef.value)) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && active === last) {
    event.preventDefault();
    first.focus();
  }
}

function onDocumentPointerDown(event: Event) {
  const root = rootRef.value;
  if (!root) return;
  if (root.contains(event.target as Node)) return;
  close();
}

watch(
  isOpen,
  (open) => {
    if (open) {
      document.addEventListener("pointerdown", onDocumentPointerDown, true);
      void nextTick(() => {
        const items = focusable();
        (items[0] ?? panelRef.value)?.focus?.();
      });
      return;
    }
    document.removeEventListener("pointerdown", onDocumentPointerDown, true);
  },
  { immediate: true },
);

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
});

defineExpose({ close });
</script>
