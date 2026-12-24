<template>
  <aside
    v-if="artifact"
    id="chat-artifact-pane"
    class="chat-artifact-pane flex h-full min-h-0 flex-col border-l border-border bg-surface"
    aria-label="Interactive artifact"
  >
    <header
      class="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-surface-muted/40 px-3 py-2 text-xs"
    >
      <div class="flex min-w-0 items-center gap-2">
        <span
          class="inline-flex h-2 w-2 shrink-0 rounded-full"
          :class="running ? 'bg-success' : 'bg-muted-foreground/50'"
          aria-hidden="true"
        ></span>
        <strong class="truncate text-sm font-semibold text-foreground">
          {{ artifact.title }}
        </strong>
        <span
          class="shrink-0 rounded border border-border/70 bg-surface px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide text-subtle-foreground"
        >
          Interactive
        </span>
      </div>

      <div class="flex flex-wrap items-center gap-1">
        <div
          role="group"
          aria-label="Artifact view mode"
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
            @click="mode = 'preview'"
          >
            Preview
          </button>
          <button
            type="button"
            class="rounded px-2 py-0.5 text-[11px] font-medium transition"
            :class="
              mode === 'code'
                ? 'bg-accent text-accent-foreground'
                : 'text-subtle-foreground hover:text-foreground'
            "
            :aria-pressed="mode === 'code'"
            @click="mode = 'code'"
          >
            Code
          </button>
        </div>

        <button
          v-if="mode === 'preview' && running"
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-0.5 text-[11px] text-muted-foreground transition hover:text-foreground"
          title="Reload artifact"
          @click="reloadArtifact"
        >
          Reload
        </button>
        <button
          v-if="mode === 'preview' && running"
          type="button"
          class="rounded border border-danger/50 bg-danger/10 px-2 py-0.5 text-[11px] font-medium text-danger transition hover:bg-danger/20"
          title="Stop running scripts"
          @click="running = false"
        >
          Stop
        </button>
        <button
          v-else-if="mode === 'preview' && !running"
          type="button"
          class="rounded border border-accent/50 bg-accent/10 px-2 py-0.5 text-[11px] font-medium text-accent transition hover:bg-accent/20"
          @click="startArtifact"
        >
          Run
        </button>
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
          type="button"
          class="rounded border border-border/70 bg-surface px-2 py-0.5 text-[11px] text-muted-foreground transition hover:text-foreground"
          aria-label="Close artifact pane"
          @click="$emit('close')"
        >
          Close
        </button>
      </div>
    </header>

    <div class="relative flex min-h-0 flex-1 flex-col overflow-hidden bg-surface">
      <template v-if="mode === 'preview'">
        <!--
          Security invariant: NEVER combine allow-scripts with allow-same-origin.
          Omitting allow-same-origin isolates this frame in an opaque null origin
          with zero access to Manifold's DOM, storage, API, or native bridge,
          while INTERACTIVE_ARTIFACT_CSP blocks all network requests.
        -->
        <iframe
          v-if="running"
          :key="`${artifact.id}:${runKey}`"
          :srcdoc="srcdoc"
          sandbox="allow-scripts allow-forms"
          referrerpolicy="no-referrer"
          :title="artifact.title"
          class="h-full w-full flex-1 border-0 bg-transparent"
        ></iframe>
        <div
          v-else
          class="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center"
        >
          <p class="text-sm font-medium text-foreground">
            Interactive artifact stopped
          </p>
          <p class="max-w-xs text-xs text-muted-foreground">
            Scripts in this sandbox have been terminated. You can inspect the
            code or start a fresh instance.
          </p>
          <div class="flex items-center gap-2">
            <button
              type="button"
              class="rounded border border-accent bg-accent px-3 py-1.5 text-xs font-medium text-accent-foreground transition hover:opacity-90"
              @click="startArtifact"
            >
              Run again
            </button>
            <button
              type="button"
              class="rounded border border-border px-3 py-1.5 text-xs text-foreground transition hover:bg-surface-muted"
              @click="mode = 'code'"
            >
              View code
            </button>
          </div>
        </div>
      </template>

      <pre
        v-else
        class="m-0 h-full flex-1 overflow-auto bg-surface p-4 text-xs leading-relaxed text-foreground"
      ><code>{{ artifact.source }}</code></pre>
    </div>

    <footer
      class="flex items-center justify-between gap-2 border-t border-border/70 bg-surface-muted/30 px-3 py-1.5 text-[11px] text-subtle-foreground"
    >
      <span v-if="saveError" role="alert" class="text-danger">
        {{ saveError }}
      </span>
      <span v-else>Sandboxed offline · No network or app access</span>
      <div v-if="links.length" class="flex flex-wrap items-center gap-2">
        <span>Links:</span>
        <a
          v-for="link in links.slice(0, 4)"
          :key="link.href"
          :href="link.href"
          target="_blank"
          rel="noopener noreferrer"
          class="text-accent underline"
        >
          {{ link.label }}
        </a>
      </div>
    </footer>
  </aside>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import type { ArtifactItem } from "@/stores/artifacts";
import {
  buildInteractiveArtifactDocument,
  extractHtmlLinks,
} from "@/lib/render/htmlPreview";
import { writeClipboardText } from "@/lib/desktopClipboard";
import { saveTextFile } from "@/lib/desktopSaveFile";
import { useThemeStore } from "@/stores/theme";

const props = defineProps<{
  artifact: ArtifactItem | null;
}>();

defineEmits<{
  close: [];
}>();

const themeStore = useThemeStore();
const mode = ref<"preview" | "code">("preview");
const running = ref(true);
const runKey = ref(0);
const copied = ref(false);
const saving = ref(false);
const saved = ref(false);
const saveError = ref("");
let copyTimer: ReturnType<typeof setTimeout> | undefined;
let saveTimer: ReturnType<typeof setTimeout> | undefined;

watch(
  () => props.artifact?.id,
  () => {
    mode.value = "preview";
    running.value = true;
    runKey.value += 1;
  },
);

const srcdoc = computed(() => {
  void themeStore.resolvedThemeId;
  if (!props.artifact) return "";
  const styles =
    typeof window !== "undefined" && typeof getComputedStyle === "function"
      ? getComputedStyle(document.documentElement)
      : undefined;
  return buildInteractiveArtifactDocument(props.artifact.source, styles);
});

const links = computed(() =>
  props.artifact ? extractHtmlLinks(props.artifact.source) : [],
);

function reloadArtifact() {
  running.value = true;
  runKey.value += 1;
}

function startArtifact() {
  running.value = true;
  runKey.value += 1;
}

async function copySource() {
  if (!props.artifact) return;
  const ok = await writeClipboardText(props.artifact.source);
  if (!ok) return;
  copied.value = true;
  if (copyTimer) clearTimeout(copyTimer);
  copyTimer = setTimeout(() => {
    copied.value = false;
  }, 1500);
}

async function saveFile() {
  if (!props.artifact || saving.value) return;
  const slug =
    props.artifact.title
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "") || "artifact";
  saving.value = true;
  saveError.value = "";
  try {
    const outcome = await saveTextFile({
      filename: `${slug}.html`,
      content: props.artifact.source,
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

onBeforeUnmount(() => {
  if (copyTimer) clearTimeout(copyTimer);
  if (saveTimer) clearTimeout(saveTimer);
});
</script>
