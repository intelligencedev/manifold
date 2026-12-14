<template>
  <Teleport to="body">
    <div
      v-if="dialog"
      class="fixed inset-0 z-[90] grid place-items-start bg-[rgb(8_9_12_/_0.6)]"
      role="presentation"
      @mousedown.self="onCancel"
    >
      <div
        ref="panelRef"
        class="mx-auto mt-[22vh] w-[calc(100%-2rem)] max-w-[440px] rounded-lg border border-[rgb(var(--line-strong))] bg-surface p-5"
        role="alertdialog"
        aria-modal="true"
        :aria-label="dialog.title"
        @keydown="onPanelKeydown"
      >
        <h2 class="text-sm font-semibold text-foreground">
          {{ dialog.title }}
        </h2>
        <p class="mt-2 whitespace-pre-line text-sm text-faint-foreground">
          {{ dialog.message }}
        </p>

        <input
          v-if="dialog.kind === 'prompt'"
          ref="inputRef"
          v-model="draft"
          class="mt-3 w-full rounded-md border border-[rgb(var(--line-strong))] bg-input px-3 py-2 text-sm text-foreground outline-none"
          @keydown.enter.prevent="onConfirm"
        />

        <div class="mt-5 flex justify-end gap-2">
          <button
            v-if="dialog.kind !== 'alert'"
            type="button"
            class="halo-focus rounded-md border border-border px-3 py-1.5 text-sm text-foreground transition-colors hover:bg-surface-muted"
            @click="onCancel"
          >
            {{ dialog.cancelLabel }}
          </button>
          <button
            ref="confirmRef"
            type="button"
            class="halo-focus rounded-md border px-3 py-1.5 text-sm transition-colors"
            :class="
              dialog.destructive
                ? 'border-danger/50 bg-[rgb(var(--color-danger)_/_0.10)] text-danger hover:bg-[rgb(var(--color-danger)_/_0.18)]'
                : 'border-[rgb(var(--line-strong))] text-foreground hover:bg-surface-muted'
            "
            @click="onConfirm"
          >
            {{ dialog.confirmLabel }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { nextTick, ref, watch } from "vue";
import { activeDialog, settleActiveDialog } from "@/composables/dialogs";

const dialog = activeDialog;
const draft = ref("");
const panelRef = ref<HTMLElement | null>(null);
const inputRef = ref<HTMLInputElement | null>(null);
const confirmRef = ref<HTMLButtonElement | null>(null);
const previousActive = ref<HTMLElement | null>(null);

watch(
  dialog,
  (current, previous) => {
    if (!current) {
      previousActive.value?.focus?.();
      previousActive.value = null;
      return;
    }
    if (!previous) {
      previousActive.value = document.activeElement as HTMLElement | null;
    }
    draft.value = current.defaultValue;
    void nextTick(() => {
      if (current.kind === "prompt") {
        inputRef.value?.focus();
        inputRef.value?.select();
        return;
      }
      confirmRef.value?.focus();
    });
  },
  { immediate: true },
);

function onConfirm() {
  const current = dialog.value;
  if (!current) return;
  settleActiveDialog(current.kind === "prompt" ? draft.value : true);
}

function onCancel() {
  const current = dialog.value;
  if (!current) return;
  settleActiveDialog(current.kind === "prompt" ? null : false);
}

function focusableElements() {
  const panel = panelRef.value;
  if (!panel) return [];
  return Array.from(
    panel.querySelectorAll<HTMLElement>("button, input"),
  ).filter((el) => !el.hasAttribute("disabled"));
}

function onPanelKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") {
    event.preventDefault();
    onCancel();
    return;
  }
  if (event.key !== "Tab") return;

  const focusable = focusableElements();
  if (focusable.length === 0) return;

  const first = focusable[0];
  const last = focusable[focusable.length - 1];
  const active = document.activeElement;

  if (event.shiftKey && active === first) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && active === last) {
    event.preventDefault();
    first.focus();
  }
}
</script>
