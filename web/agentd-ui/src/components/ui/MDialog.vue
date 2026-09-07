<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[90] grid place-items-start bg-[rgb(8_9_12_/_0.6)]"
      role="presentation"
      @mousedown.self="requestClose"
    >
      <div
        ref="panelRef"
        class="mx-auto mt-[22vh] w-[calc(100%-2rem)] rounded-lg border border-[rgb(var(--line-strong))] bg-surface p-5"
        :class="sizeClass"
        role="dialog"
        aria-modal="true"
        tabindex="-1"
        :aria-label="title"
        @keydown="onPanelKeydown"
      >
        <h2 class="text-sm font-semibold text-foreground">{{ title }}</h2>
        <div class="mt-2 text-sm text-faint-foreground">
          <slot :close="requestClose" />
        </div>
        <div v-if="$slots.footer" class="mt-5 flex justify-end gap-2">
          <slot name="footer" :close="requestClose" />
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    size?: "sm" | "md" | "lg";
  }>(),
  { size: "md" },
);

const emit = defineEmits<{
  "update:open": [value: boolean];
  close: [];
}>();

const panelRef = ref<HTMLElement | null>(null);
const previousActive = ref<HTMLElement | null>(null);

const sizeClass = computed(
  () =>
    ({
      sm: "max-w-[380px]",
      md: "max-w-[560px]",
      lg: "max-w-[820px]",
    })[props.size],
);

const focusableSelector =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

function focusable(): HTMLElement[] {
  const panel = panelRef.value;
  if (!panel) return [];
  return Array.from(panel.querySelectorAll<HTMLElement>(focusableSelector));
}

function requestClose() {
  if (!props.open) return;
  emit("update:open", false);
  emit("close");
}

function onPanelKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    requestClose();
    return;
  }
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

function restoreFocus() {
  previousActive.value?.focus?.();
  previousActive.value = null;
}

watch(
  () => props.open,
  (open) => {
    if (!open) {
      restoreFocus();
      return;
    }
    previousActive.value = document.activeElement as HTMLElement | null;
    void nextTick(() => {
      const items = focusable();
      (items[0] ?? panelRef.value)?.focus?.();
    });
  },
  { immediate: true },
);

onBeforeUnmount(() => {
  if (props.open) restoreFocus();
});
</script>
