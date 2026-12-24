<template>
  <figure class="rich-block my-3 overflow-hidden rounded-lg border border-border bg-surface">
    <figcaption
      class="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-surface-muted/40 px-3 py-1.5 text-xs"
    >
      <div class="flex items-center gap-2">
        <span class="font-medium text-foreground">{{ label }}</span>
        <span v-if="saveError" role="alert" class="text-[11px] text-danger">
          {{ saveError }}
        </span>
        <span v-else-if="notice" class="text-[11px] text-warning">{{ notice }}</span>
      </div>
      <div class="flex items-center gap-1">
        <div
          v-if="canPreview"
          role="group"
          :aria-label="`${label} view mode`"
          class="mr-1 inline-flex rounded border border-border/70 bg-surface p-0.5"
        >
          <button
            type="button"
            class="rounded px-2 py-0.5 text-[11px] font-medium transition"
            :class="
              mode === 'preview'
                ? 'bg-accent text-accent-foreground'
                : 'text-subtle-foreground hover:text-foreground'
            "
            :aria-pressed="mode === 'preview'"
            @click="$emit('update:mode', 'preview')"
          >
            {{ previewLabel }}
          </button>
          <button
            type="button"
            class="rounded px-2 py-0.5 text-[11px] font-medium transition"
            :class="
              mode === 'source'
                ? 'bg-accent text-accent-foreground'
                : 'text-subtle-foreground hover:text-foreground'
            "
            :aria-pressed="mode === 'source'"
            @click="$emit('update:mode', 'source')"
          >
            Source
          </button>
        </div>
        <button
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-0.5 text-[11px] text-muted-foreground transition hover:text-foreground"
          @click="copySource"
        >
          {{ copied ? "Copied" : "Copy" }}
        </button>
        <button
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-0.5 text-[11px] text-muted-foreground transition hover:text-foreground disabled:opacity-50"
          :disabled="saving"
          @click="saveFile"
        >
          {{ saving ? "Saving…" : saved ? "Saved" : "Save" }}
        </button>
        <button
          v-if="canPreview && mode === 'preview'"
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-0.5 text-[11px] text-muted-foreground transition hover:text-foreground"
          @click="openModal"
        >
          Open larger
        </button>
      </div>
    </figcaption>

    <div v-if="mode === 'preview' && canPreview" class="rich-block-body overflow-x-auto p-3">
      <slot name="preview" />
    </div>
    <pre
      v-else
      class="m-0 max-h-96 overflow-auto bg-surface p-3 text-xs leading-relaxed text-foreground"
    ><code>{{ source }}</code></pre>

    <dialog
      ref="lightbox"
      class="rich-pop-dialog m-auto max-h-[90vh] w-[min(68rem,94vw)] overflow-auto rounded-lg border border-border bg-surface p-4 text-foreground shadow-xl backdrop:bg-black/60"
      :aria-label="`${label} preview`"
      @click="onBackdropClick"
      @close="lightboxOpen = false"
    >
      <div class="mb-3 flex items-center justify-between gap-2">
        <strong class="text-sm">{{ label }}</strong>
        <button
          type="button"
          class="rounded border border-border/70 px-2.5 py-1 text-xs text-muted-foreground hover:text-foreground"
          @click="lightbox?.close()"
        >
          Close
        </button>
      </div>
      <div v-if="lightboxOpen" class="overflow-auto">
        <slot name="expanded">
          <slot name="preview" />
        </slot>
      </div>
    </dialog>
  </figure>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref } from "vue";
import { writeClipboardText } from "@/lib/desktopClipboard";
import { saveTextFile } from "@/lib/desktopSaveFile";

const props = withDefaults(
  defineProps<{
    label: string;
    source: string;
    filename: string;
    mimeType: string;
    mode: "preview" | "source";
    canPreview?: boolean;
    previewLabel?: string;
    notice?: string;
  }>(),
  {
    canPreview: true,
    previewLabel: "Picture",
    notice: "",
  },
);

defineEmits<{
  "update:mode": [mode: "preview" | "source"];
}>();

const copied = ref(false);
const saving = ref(false);
const saved = ref(false);
const saveError = ref("");
const lightbox = ref<HTMLDialogElement>();
const lightboxOpen = ref(false);
let copyTimer: ReturnType<typeof setTimeout> | undefined;
let saveTimer: ReturnType<typeof setTimeout> | undefined;

async function copySource() {
  const ok = await writeClipboardText(props.source);
  if (!ok) return;
  copied.value = true;
  if (copyTimer) clearTimeout(copyTimer);
  copyTimer = setTimeout(() => {
    copied.value = false;
  }, 1500);
}

async function saveFile() {
  if (saving.value) return;
  saving.value = true;
  saveError.value = "";
  try {
    const outcome = await saveTextFile({
      filename: props.filename,
      content: props.source,
      mimeType: props.mimeType,
    });
    if (outcome === "saved") {
      saved.value = true;
      if (saveTimer) clearTimeout(saveTimer);
      saveTimer = setTimeout(() => {
        saved.value = false;
      }, 1800);
    }
  } catch (err) {
    saveError.value =
      err instanceof Error && err.message
        ? err.message
        : "Could not save file.";
  } finally {
    saving.value = false;
  }
}

function openModal() {
  lightboxOpen.value = true;
  lightbox.value?.showModal();
}

function onBackdropClick(event: MouseEvent) {
  if (event.target === lightbox.value) {
    lightbox.value?.close();
  }
}

onBeforeUnmount(() => {
  if (copyTimer) clearTimeout(copyTimer);
  if (saveTimer) clearTimeout(saveTimer);
});
</script>
