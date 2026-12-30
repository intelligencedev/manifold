<template>
  <div ref="root" class="relative shrink-0">
    <MIconButton
      :pressed="open"
      aria-label="Toggle scratchpad"
      :aria-expanded="open"
      aria-controls="scratchpad-panel"
      @click="toggle"
    >
      <svg
        viewBox="0 0 24 24"
        class="h-4 w-4"
        fill="none"
        stroke="currentColor"
        stroke-width="1.5"
        aria-hidden="true"
      >
        <path d="M6 3.75h9.5l2.75 2.75v13.75H6z" />
        <path d="M15.5 3.75V6.5h2.75M9 10h6M9 14h6M9 18h4" />
      </svg>
    </MIconButton>

    <section
      v-if="open"
      id="scratchpad-panel"
      class="absolute right-0 top-[calc(100%+0.5rem)] z-[70] flex h-[min(28rem,calc(100vh-5rem))] w-[min(24rem,calc(100vw-2rem))] flex-col overflow-hidden rounded-[var(--r-panel)] border border-border bg-surface shadow-lg"
      role="dialog"
      aria-label="Scratchpad"
    >
      <div
        class="flex items-center justify-between border-b border-border px-3 py-2"
      >
        <h2 class="text-[12px] font-semibold text-foreground">Scratchpad</h2>
        <span
          class="font-mono text-[9px] uppercase tracking-[0.1em] text-faint-foreground"
          >Saved locally</span
        >
      </div>
      <textarea
        ref="editor"
        v-model="notes"
        class="min-h-0 flex-1 resize-none overflow-y-auto bg-transparent px-3 py-3 text-[13px] leading-6 text-foreground outline-none placeholder:text-faint-foreground"
        aria-label="Scratchpad notes"
        placeholder="Jot down a thought…"
        spellcheck="false"
      />
    </section>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import MIconButton from "@/components/ui/MIconButton.vue";

const storageKey = "agentd.ui.scratchpad";
const root = ref<HTMLElement>();
const editor = ref<HTMLTextAreaElement>();
const notes = ref("");
const open = ref(false);

function readNotes() {
  try {
    return window.localStorage.getItem(storageKey) ?? "";
  } catch {
    return "";
  }
}

function toggle() {
  open.value = !open.value;
}

function close() {
  open.value = false;
}

function handlePointerDown(event: PointerEvent) {
  if (root.value && !root.value.contains(event.target as Node)) close();
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") close();
}

watch(open, async (isOpen) => {
  if (isOpen) {
    await nextTick();
    editor.value?.focus();
  }
});

watch(notes, (value) => {
  try {
    window.localStorage.setItem(storageKey, value);
  } catch {
    // Keep the scratchpad usable when browser storage is unavailable.
  }
});

onMounted(() => {
  notes.value = readNotes();
  window.addEventListener("pointerdown", handlePointerDown);
  window.addEventListener("keydown", handleKeydown);
});

onBeforeUnmount(() => {
  window.removeEventListener("pointerdown", handlePointerDown);
  window.removeEventListener("keydown", handleKeydown);
});
</script>
