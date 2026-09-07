<template>
  <div class="contents" @contextmenu="onContextMenu">
    <slot />
  </div>
  <div
    v-if="open"
    ref="menuRef"
    class="fixed z-[80] min-w-[176px] rounded-[var(--r-card)] border border-[rgb(var(--line-strong))] bg-surface p-1"
    :style="{ left: `${position.x}px`, top: `${position.y}px` }"
    role="menu"
    tabindex="-1"
    :aria-label="label"
    :aria-activedescendant="
      activeIndex >= 0 ? `${menuId}-item-${activeIndex}` : undefined
    "
    @keydown="onKeydown"
  >
    <template v-for="(item, index) in items" :key="item.id">
      <div
        v-if="item.separatorBefore && index > 0"
        role="separator"
        class="my-1 h-px bg-border"
      />
      <button
        :id="`${menuId}-item-${index}`"
        type="button"
        role="menuitem"
        class="halo-focus flex w-full items-center rounded-[var(--r-control)] px-2 py-1.5 text-left font-sans text-xs transition-colors"
        :class="[
          item.disabled
            ? 'cursor-not-allowed text-faint-foreground'
            : item.danger
              ? 'text-destructive hover:bg-surface-muted'
              : 'text-foreground hover:bg-surface-muted',
          index === activeIndex && !item.disabled ? 'bg-surface-muted' : '',
        ]"
        :aria-disabled="item.disabled ? 'true' : undefined"
        :data-active="index === activeIndex ? 'true' : undefined"
        @click="activate(index)"
        @mousemove="onHover(index)"
      >
        {{ item.label }}
      </button>
    </template>
  </div>
</template>

<script lang="ts">
export type ContextMenuItem = {
  id: string;
  label: string;
  disabled?: boolean;
  danger?: boolean;
  separatorBefore?: boolean;
};

let menuSeq = 0;

export function nextContextMenuId() {
  menuSeq += 1;
  return `m-context-menu-${menuSeq}`;
}
</script>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref } from "vue";

const props = withDefaults(
  defineProps<{
    items: ContextMenuItem[];
    label?: string;
    disabled?: boolean;
  }>(),
  { label: "Context menu", disabled: false },
);

const emit = defineEmits<{
  select: [id: string];
  "update:open": [value: boolean];
}>();

const menuId = nextContextMenuId();
const open = ref(false);
const menuRef = ref<HTMLElement | null>(null);
const position = ref({ x: 0, y: 0 });
const activeIndex = ref(-1);

function enabledIndexes() {
  return props.items
    .map((item, index) => (item.disabled ? -1 : index))
    .filter((index) => index >= 0);
}

function onContextMenu(event: MouseEvent) {
  if (props.disabled || props.items.length === 0) return;
  event.preventDefault();
  position.value = { x: event.clientX, y: event.clientY };
  open.value = true;
  activeIndex.value = enabledIndexes()[0] ?? -1;
  emit("update:open", true);
  document.addEventListener("pointerdown", onDocumentPointerDown, true);
  void nextTick(() => menuRef.value?.focus?.());
}

function close() {
  if (!open.value) return;
  open.value = false;
  activeIndex.value = -1;
  emit("update:open", false);
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
}

function onDocumentPointerDown(event: Event) {
  const menu = menuRef.value;
  if (menu && menu.contains(event.target as Node)) return;
  close();
}

function onHover(index: number) {
  if (props.items[index]?.disabled) return;
  activeIndex.value = index;
}

function activate(index: number) {
  const item = props.items[index];
  if (!item || item.disabled) return;
  emit("select", item.id);
  close();
}

function move(delta: number) {
  const enabled = enabledIndexes();
  if (enabled.length === 0) return;
  const current = enabled.indexOf(activeIndex.value);
  const next =
    current < 0 ? 0 : (current + delta + enabled.length) % enabled.length;
  activeIndex.value = enabled[next];
}

function onKeydown(event: KeyboardEvent) {
  switch (event.key) {
    case "ArrowDown":
      event.preventDefault();
      move(1);
      break;
    case "ArrowUp":
      event.preventDefault();
      move(-1);
      break;
    case "Home":
      event.preventDefault();
      activeIndex.value = enabledIndexes()[0] ?? -1;
      break;
    case "End": {
      event.preventDefault();
      const enabled = enabledIndexes();
      activeIndex.value = enabled[enabled.length - 1] ?? -1;
      break;
    }
    case "Enter":
    case " ":
      event.preventDefault();
      activate(activeIndex.value);
      break;
    case "Escape":
      event.preventDefault();
      event.stopPropagation();
      close();
      break;
    default:
      break;
  }
}

onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", onDocumentPointerDown, true);
});

defineExpose({ close });
</script>
