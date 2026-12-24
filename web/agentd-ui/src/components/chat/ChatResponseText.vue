<template>
  <div
    v-if="visible"
    ref="rootEl"
    class="chat-markdown response-text-part"
    :class="{ 'is-streaming': streaming }"
    @click="onClick"
  >
    <template v-if="useBlocks">
      <template v-for="block in blocks" :key="block.key">
        <div
          v-if="block.type === 'markdown'"
          class="response-markdown-block"
          v-html="block.html"
        ></div>
        <MermaidBlock
          v-else-if="block.type === 'mermaid'"
          :source="block.source"
          :closed="block.closed"
        />
        <SvgBlock
          v-else-if="block.type === 'svg'"
          :source="block.source"
          :closed="block.closed"
        />
        <HtmlBlock
          v-else-if="block.type === 'html'"
          :source="block.source"
          :closed="block.closed"
          :preview="block.preview"
          :interactive="block.interactive"
        />
      </template>
    </template>
    <div v-else class="response-markdown-block" v-html="html"></div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import type { ResponseBlock } from "@/utils/markdown";
import MermaidBlock from "./blocks/MermaidBlock.vue";
import SvgBlock from "./blocks/SvgBlock.vue";
import HtmlBlock from "./blocks/HtmlBlock.vue";

const props = defineProps<{
  text: string;
  streaming: boolean;
  immediate: boolean;
  render: (text: string, streaming: boolean) => string;
  renderBlocks?: (text: string, streaming: boolean) => ResponseBlock[];
  rawHtml?: boolean;
}>();
const emit = defineEmits<{
  progress: [];
  openImage: [src: string, alt: string];
}>();

const rootEl = ref<HTMLElement | null>(null);

// Start with existing history in full. Only new appends to this message
// participate in pacing. The store and copy actions always have the real text.
const visible = ref(props.text);
const effectiveStreaming = computed(
  () => props.streaming || visible.value.length < props.text.length,
);
const useBlocks = computed(
  () => Boolean(props.renderBlocks) && !props.rawHtml,
);
// Reparse Markdown only when the displayed prefix changes, even on a
// high-throughput stream that delivers several deltas per animation frame.
const blocks = computed<ResponseBlock[]>(() =>
  useBlocks.value && props.renderBlocks
    ? props.renderBlocks(visible.value, effectiveStreaming.value)
    : [],
);
const html = computed(() =>
  useBlocks.value ? "" : props.render(visible.value, effectiveStreaming.value),
);

function enhanceProjectImages() {
  const root = rootEl.value;
  if (!root) return;
  const images = root.querySelectorAll<HTMLImageElement>(
    'img[data-project-image="true"]',
  );
  for (const img of images) {
    if (img.dataset.enhanced === "true") continue;
    img.dataset.enhanced = "true";

    img.addEventListener("error", () => {
      if (img.dataset.failed === "true") return;
      img.dataset.failed = "true";
      const alt = img.getAttribute("alt")?.trim() || "";
      const fallback = document.createElement("span");
      fallback.className =
        "inline-flex flex-col gap-0.5 rounded border border-border bg-surface-muted px-2.5 py-1.5 text-xs text-muted-foreground";
      if (alt) {
        const desc = document.createElement("span");
        desc.className = "font-medium text-foreground";
        desc.textContent = alt;
        fallback.appendChild(desc);
      }
      const note = document.createElement("span");
      note.textContent = "This picture is not in the project";
      fallback.appendChild(note);
      const button = img.closest("button.md-project-image-btn");
      if (button && button.parentNode) {
        button.replaceWith(fallback);
      } else if (img.parentNode) {
        img.replaceWith(fallback);
      }
    });

    if (img.closest("a")) continue;
    if (img.parentElement?.classList.contains("md-project-image-btn")) continue;

    const button = document.createElement("button");
    button.type = "button";
    button.className =
      "md-project-image-btn inline-block cursor-zoom-in rounded border border-border/60 p-0 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent";
    button.dataset.projectImageSrc = img.getAttribute("src") || "";
    button.dataset.projectImageAlt = img.getAttribute("alt") || "";
    button.setAttribute(
      "aria-label",
      img.getAttribute("alt")
        ? `Open image: ${img.getAttribute("alt")}`
        : "Open image",
    );
    img.replaceWith(button);
    button.appendChild(img);
  }
}

function onClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null;
  const button = target?.closest<HTMLButtonElement>("button.md-project-image-btn");
  if (!button) return;
  const src = button.dataset.projectImageSrc || "";
  if (!src) return;
  event.preventDefault();
  event.stopPropagation();
  emit("openImage", src, button.dataset.projectImageAlt || "");
}

watch(
  [blocks, html],
  () => {
    void nextTick(enhanceProjectImages);
  },
  { flush: "post" },
);

onMounted(() => {
  enhanceProjectImages();
});

let frame: number | undefined;
let lastArrival: number | undefined;
let lastPaint = 0;
let cadence = 90;
let deadline = 0;
let cursor = 0;
let offset = 0;
let pending: Intl.Segments | undefined;
let segmenter: Intl.Segmenter | undefined;
let motion: MediaQueryList | undefined;

function cancel() {
  if (frame !== undefined) cancelAnimationFrame(frame);
  frame = undefined;
}

function finish() {
  cancel();
  pending = undefined;
  lastArrival = undefined;
  cadence = 90;
  visible.value = props.text;
}

function paint() {
  frame = undefined;
  const now = performance.now();
  const elapsed = now - lastPaint;
  if (now >= deadline || document.hidden || motion?.matches || !pending) {
    finish();
    emit("progress");
    return;
  }

  // Spend a fraction of the remaining backlog, not a fixed token count.
  // Keep fractional progress when deltas arrive faster than display frames.
  const end = props.text.length;
  cursor += (end - cursor) * (elapsed / (deadline - lastPaint));
  lastPaint = now;
  const boundary = pending.containing(Math.floor(cursor) - offset);
  const next = boundary ? offset + boundary.index : end;
  if (next > visible.value.length) {
    visible.value = props.text.slice(0, next);
    emit("progress");
  }
  frame = requestAnimationFrame(paint);
}

watch(
  () => [props.text, props.streaming, props.immediate] as const,
  ([text, streaming, immediate], [previous, wasStreaming]) => {
    if (
      immediate ||
      !wasStreaming ||
      !text.startsWith(previous) ||
      (!streaming && frame === undefined) ||
      document.hidden ||
      typeof Intl.Segmenter !== "function"
    ) {
      finish();
      return;
    }
    motion ??= window.matchMedia?.("(prefers-reduced-motion: reduce)");
    if (motion?.matches) {
      finish();
      return;
    }

    const now = performance.now();
    if (text !== previous) {
      // Smooth the measured delivery interval. Ignore long pauses for tools
      // and cap the time a single burst can stay behind the network.
      const interval = now - (lastArrival ?? now);
      if (interval > 600) cadence = 90;
      else if (interval > 0)
        cadence += 0.35 * (Math.min(interval, 220) - cadence);
      lastArrival = now;
      deadline = now + Math.min(180, Math.max(42, cadence * 1.15));

      segmenter ??= new Intl.Segmenter(undefined, { granularity: "grapheme" });
      offset = visible.value.length;
      pending = segmenter.segment(text.slice(offset));
      if (frame === undefined) {
        // Give immediate feedback on the first character, including after
        // a pause, without slicing an emoji or combining sequence in half.
        visible.value = text.slice(
          0,
          offset + (pending.containing(0)?.segment.length ?? 0),
        );
        cursor = visible.value.length;
        lastPaint = now;
      }
    }
    if (visible.value === text) {
      pending = undefined;
      return;
    }
    if (!streaming) deadline = Math.min(deadline, now + 75);
    frame ??= requestAnimationFrame(paint);
  },
);
onBeforeUnmount(cancel);
</script>
