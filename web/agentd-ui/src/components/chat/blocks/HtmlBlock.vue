<template>
  <BlockFrame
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
    </template>
  </BlockFrame>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import BlockFrame from "./BlockFrame.vue";
import {
  HTML_PREVIEW_MAX_BYTES,
  buildHtmlPreviewDocument,
  extractHtmlLinks,
  htmlContainsScript,
} from "@/lib/render/htmlPreview";
import { useThemeStore } from "@/stores/theme";

const props = defineProps<{
  source: string;
  closed: boolean;
  preview: boolean;
}>();

const themeStore = useThemeStore();
const mode = ref<"preview" | "source">(props.preview ? "preview" : "source");
const frameEl = ref<HTMLIFrameElement | null>(null);
const frameHeight = ref(180);
let observer: ResizeObserver | undefined;
let mutationObserver: MutationObserver | undefined;

const oversize = computed(
  () => new TextEncoder().encode(props.source).byteLength > HTML_PREVIEW_MAX_BYTES,
);
const hasScript = computed(() => htmlContainsScript(props.source));
const canPreview = computed(() => props.closed && !oversize.value);
const title = computed(() => (hasScript.value ? "HTML preview (scripts disabled)" : "HTML preview"));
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
});
</script>
