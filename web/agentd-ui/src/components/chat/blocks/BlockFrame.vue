<template>
  <figure class="rich-block my-3 overflow-hidden rounded-lg border border-border bg-surface">
    <figcaption
      class="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-surface-muted/40 px-3 py-1.5 text-xs"
    >
      <div class="flex items-center gap-2">
        <span class="font-medium text-foreground">{{ label }}</span>
        <span v-if="notice" class="text-[11px] text-warning">{{ notice }}</span>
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
          class="rounded border border-border/70 bg-surface px-2 py-0.5 text-[11px] text-muted-foreground transition hover:text-foreground"
          @click="saveFile"
        >
          Save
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
      class="m-auto max-h-[90vh] w-[min(68rem,94vw)] overflow-auto rounded-lg border border-border bg-surface p-4 text-foreground shadow-xl backdrop:bg-black/60"
      :aria-label="`${label} preview`"
      @click="onBackdropClick"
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
      <div class="overflow-auto">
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
const lightbox = ref<HTMLDialogElement>();
let copyTimer: ReturnType<typeof setTimeout> | undefined;

async function copySource() {
  const ok = await writeClipboardText(props.source);
  if (!ok) return;
  copied.value = true;
  if (copyTimer) clearTimeout(copyTimer);
  copyTimer = setTimeout(() => {
    copied.value = false;
  }, 1500);
}

function saveFile() {
  const blob = new Blob([props.source], { type: props.mimeType });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = props.filename;
  anchor.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function openModal() {
  lightbox.value?.showModal();
}

function onBackdropClick(event: MouseEvent) {
  if (event.target === lightbox.value) {
    lightbox.value?.close();
  }
}

onBeforeUnmount(() => {
  if (copyTimer) clearTimeout(copyTimer);
});
</script>
