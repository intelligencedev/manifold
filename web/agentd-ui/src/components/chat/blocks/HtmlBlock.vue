<template>
  <figure
    v-if="interactive"
    class="rich-block my-3 overflow-hidden rounded-lg border border-border bg-surface"
  >
    <div
      class="flex flex-wrap items-center justify-between gap-3 bg-surface-muted/40 px-3.5 py-2.5"
    >
      <div class="min-w-0">
        <div class="flex items-center gap-2">
          <span class="truncate text-sm font-semibold text-foreground">
            {{ artifactTitle }}
          </span>
          <span
            class="rounded border border-border/70 bg-surface px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide text-subtle-foreground"
          >
            Interactive HTML
          </span>
        </div>
        <p v-if="saveError" role="alert" class="mt-0.5 text-xs text-danger">
          {{ saveError }}
        </p>
        <p v-else class="mt-0.5 text-xs text-muted-foreground">
          {{
            !closed
              ? "Streaming artifact…"
              : oversize
                ? "This artifact is too large (limit 200 KB)."
                : "Runs in an isolated offline sandbox with a Stop button."
          }}
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-if="canPreview"
          type="button"
          class="rounded border border-accent bg-accent px-2.5 py-1 text-xs font-medium text-accent-foreground transition hover:opacity-90"
          @click="openInteractiveArtifact"
        >
          Open Artifact
        </button>
        <button
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-1 text-xs text-muted-foreground transition hover:text-foreground"
          :aria-pressed="showSource"
          @click="showSource = !showSource"
        >
          {{ showSource ? "Hide code" : "Code" }}
        </button>
        <button
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-1 text-xs text-muted-foreground transition hover:text-foreground"
          @click="copyInteractiveSource"
        >
          {{ copied ? "Copied" : "Copy" }}
        </button>
        <button
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-1 text-xs text-muted-foreground transition hover:text-foreground disabled:opacity-50"
          :disabled="saving"
          @click="saveInteractiveFile"
        >
          {{ saving ? "Saving…" : saved ? "Saved" : "Save" }}
        </button>
      </div>
    </div>

    <pre
      v-if="showSource || !closed || oversize"
      class="m-0 max-h-80 overflow-auto border-t border-border/70 bg-surface p-3 text-xs leading-relaxed text-foreground"
    ><code>{{ source }}</code></pre>

    <dialog
      ref="fallbackDialog"
      class="rich-pop-dialog m-auto h-[85vh] w-[min(72rem,94vw)] overflow-hidden rounded-lg border border-border bg-surface p-0 text-foreground shadow-xl backdrop:bg-black/60"
      :aria-label="artifactTitle"
      @close="fallbackOpen = false"
    >
      <ChatArtifactPane
        v-if="fallbackOpen"
        :artifact="artifactPayload"
        @close="closeFallbackDialog"
      />
    </dialog>
  </figure>

  <BlockFrame
    v-else
    label="HTML preview"
    preview-label="Preview"
    :source="source"
    filename="preview.html"
    mime-type="text/html;charset=utf-8"
    :mode="canPreview ? mode : 'source'"
    :can-preview="canPreview"
    :notice="notice"
    @update:mode="mode = $event"
  >
    <template #preview>
      <div class="space-y-2">
        <!--
          Security invariant: NEVER combine allow-scripts with allow-same-origin.
          allow-same-origin lets Manifold measure contentDocument height safely
          only because scripts are disabled in this frame.
        -->
        <iframe
          ref="frameEl"
          :srcdoc="srcdoc"
          sandbox="allow-same-origin"
          referrerpolicy="no-referrer"
          :title="title"
          :style="{ height: `${frameHeight}px` }"
          class="block w-full rounded border border-border/50 bg-transparent"
          @load="measureHeight"
        ></iframe>
        <div
          v-if="hasScript && canPreview"
          class="flex items-center justify-between gap-2 rounded border border-border/60 bg-surface-muted/40 px-2.5 py-1.5 text-xs"
        >
          <span class="text-muted-foreground">
            Scripts are disabled inline. Open in the isolated Artifact pane to
            run interactively.
          </span>
          <button
            type="button"
            class="shrink-0 rounded border border-accent/60 bg-accent/10 px-2 py-0.5 text-[11px] font-medium text-accent transition hover:bg-accent/20"
            @click="openInteractiveArtifact"
          >
            Run in Artifact pane
          </button>
        </div>
        <div v-if="links.length" class="flex flex-wrap gap-x-3 gap-y-1 text-xs">
          <span class="text-subtle-foreground">Links:</span>
          <a
            v-for="link in links"
            :key="link.href"
            :href="link.href"
            target="_blank"
            rel="noopener noreferrer"
            class="text-accent underline"
          >
            {{ link.label }}
          </a>
        </div>
      </div>

      <dialog
        ref="fallbackDialog"
        class="m-auto h-[85vh] w-[min(72rem,94vw)] overflow-hidden rounded-lg border border-border bg-surface p-0 text-foreground shadow-xl backdrop:bg-black/60"
        :aria-label="artifactTitle"
        @close="fallbackOpen = false"
      >
        <ChatArtifactPane
          v-if="fallbackOpen"
          :artifact="artifactPayload"
          @close="closeFallbackDialog"
        />
      </dialog>
    </template>
  </BlockFrame>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import BlockFrame from "./BlockFrame.vue";
import ChatArtifactPane from "@/components/chat/ChatArtifactPane.vue";
import {
  HTML_PREVIEW_MAX_BYTES,
  buildHtmlPreviewDocument,
  extractArtifactTitle,
  extractHtmlLinks,
  htmlContainsScript,
} from "@/lib/render/htmlPreview";
import { writeClipboardText } from "@/lib/desktopClipboard";
import { saveTextFile } from "@/lib/desktopSaveFile";
import { useArtifactStore } from "@/stores/artifacts";
import { useThemeStore } from "@/stores/theme";

const props = defineProps<{
  source: string;
  closed: boolean;
  preview: boolean;
  interactive?: boolean;
}>();

const themeStore = useThemeStore();
const artifactStore = useArtifactStore();
const mode = ref<"preview" | "source">(props.preview ? "preview" : "source");
const showSource = ref(false);
const copied = ref(false);
const saving = ref(false);
const saved = ref(false);
const saveError = ref("");
const fallbackDialog = ref<HTMLDialogElement>();
const fallbackOpen = ref(false);
const frameEl = ref<HTMLIFrameElement | null>(null);
const frameHeight = ref(180);
let observer: ResizeObserver | undefined;
let mutationObserver: MutationObserver | undefined;
let copyTimer: ReturnType<typeof setTimeout> | undefined;
let saveTimer: ReturnType<typeof setTimeout> | undefined;

const artifactTitle = computed(() => extractArtifactTitle(props.source));
const artifactPayload = computed(() => ({
  id: `${artifactTitle.value}:${props.source.length}`,
  title: artifactTitle.value,
  source: props.source,
}));

const oversize = computed(
  () => new TextEncoder().encode(props.source).byteLength > HTML_PREVIEW_MAX_BYTES,
);
const hasScript = computed(() => htmlContainsScript(props.source));
const canPreview = computed(() => props.closed && !oversize.value);
const title = computed(() =>
  hasScript.value ? "HTML preview (scripts disabled)" : "HTML preview",
);
const notice = computed(() => {
  if (!props.closed) return "Streaming…";
  if (oversize.value) return "This HTML preview is too large (limit 200 KB).";
  if (hasScript.value) return "This page has a script. Manifold did not run it.";
  return "";
});

const srcdoc = computed(() => {
  // Depend on resolvedThemeId so theme switches rebuild baked-in rgb() colors.
  void themeStore.resolvedThemeId;
  const styles =
    typeof window !== "undefined" && typeof getComputedStyle === "function"
      ? getComputedStyle(document.documentElement)
      : undefined;
  return buildHtmlPreviewDocument(props.source, styles);
});

const links = computed(() => extractHtmlLinks(props.source));

function openInteractiveArtifact() {
  if (!canPreview.value) return;
  if (artifactStore.hostAvailable) {
    artifactStore.openArtifact(artifactPayload.value);
    return;
  }
  fallbackOpen.value = true;
  fallbackDialog.value?.showModal();
}

function closeFallbackDialog() {
  fallbackOpen.value = false;
  fallbackDialog.value?.close();
}

async function copyInteractiveSource() {
  const ok = await writeClipboardText(props.source);
  if (!ok) return;
  copied.value = true;
  if (copyTimer) clearTimeout(copyTimer);
  copyTimer = setTimeout(() => {
    copied.value = false;
  }, 1500);
}

async function saveInteractiveFile() {
  if (saving.value) return;
  const slug =
    artifactTitle.value
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "") || "artifact";
  saving.value = true;
  saveError.value = "";
  try {
    const outcome = await saveTextFile({
      filename: `${slug}.html`,
      content: props.source,
      mimeType: "text/html;charset=utf-8",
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
        : "Could not save artifact.";
  } finally {
    saving.value = false;
  }
}

function clampHeight(raw: number): number {
  if (!Number.isFinite(raw) || raw <= 0) return 180;
  return Math.max(80, Math.min(720, Math.ceil(raw)));
}

function measureHeight() {
  const el = frameEl.value;
  if (!el) return;
  try {
    const doc = el.contentDocument;
    if (!doc) return;
    const h = Math.max(
      doc.body?.scrollHeight ?? 0,
      doc.documentElement?.scrollHeight ?? 0,
    );
    frameHeight.value = clampHeight(h);
    observer?.disconnect();
    mutationObserver?.disconnect();
    if (typeof ResizeObserver !== "undefined" && doc.body) {
      observer = new ResizeObserver(() => {
        const nextH = Math.max(
          doc.body?.scrollHeight ?? 0,
          doc.documentElement?.scrollHeight ?? 0,
        );
        frameHeight.value = clampHeight(nextH);
      });
      observer.observe(doc.body);
    }
    if (typeof MutationObserver !== "undefined" && doc.body) {
      mutationObserver = new MutationObserver(() => {
        const nextH = Math.max(
          doc.body?.scrollHeight ?? 0,
          doc.documentElement?.scrollHeight ?? 0,
        );
        frameHeight.value = clampHeight(nextH);
      });
      mutationObserver.observe(doc.body, {
        childList: true,
        subtree: true,
        attributes: true,
      });
    }
  } catch {
    // Ignore cross-origin/detached document reads safely.
  }
}

watch(
  () => props.preview,
  (next) => {
    if (next) mode.value = "preview";
  },
);

onBeforeUnmount(() => {
  observer?.disconnect();
  mutationObserver?.disconnect();
  if (copyTimer) clearTimeout(copyTimer);
  if (saveTimer) clearTimeout(saveTimer);
});
</script>
