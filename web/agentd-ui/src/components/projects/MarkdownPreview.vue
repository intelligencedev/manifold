<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { renderMarkdown } from "@/utils/markdown";
import { drawMermaid, extractMermaidTitle } from "@/lib/render/mermaid";
import { useThemeStore } from "@/stores/theme";
const props = defineProps<{ source: string }>();
const themeStore = useThemeStore();
const markdownPreviewRef = ref<HTMLElement | null>(null);
const renderedMarkdown = computed(() =>
  renderMarkdown(props.source, { mermaid: true }),
);
let mermaidRenderRun = 0;
const blobUrls: string[] = [];

function releaseBlobUrls() {
  while (blobUrls.length) {
    URL.revokeObjectURL(blobUrls.pop()!);
  }
}

function renderMermaidError(container: HTMLElement, source: string, text?: string) {
  container.classList.remove("md-mermaid-loading");
  container.classList.add("md-mermaid-error");
  const message = document.createElement("div");
  message.className = "md-mermaid-error-message";
  message.textContent = text || "This diagram could not be drawn.";
  const pre = document.createElement("pre");
  pre.className = "md-mermaid-source";
  const code = document.createElement("code");
  code.textContent = source;
  pre.appendChild(code);
  container.replaceChildren(message, pre);
}

async function renderMermaidDiagrams() {
  const run = ++mermaidRenderRun;
  releaseBlobUrls();

  await nextTick();
  const root = markdownPreviewRef.value;
  if (!root || run !== mermaidRenderRun) return;

  const diagrams = Array.from(
    root.querySelectorAll<HTMLElement>('[data-mermaid-diagram="true"]'),
  );
  if (!diagrams.length) return;

  for (const container of diagrams) {
    if (run !== mermaidRenderRun || !root.contains(container)) return;
    const source =
      container.querySelector(".md-mermaid-source")?.textContent ?? "";
    if (!source.trim()) continue;
    container.classList.add("md-mermaid-loading");

    try {
      const result = await drawMermaid(source);
      if (run !== mermaidRenderRun || !root.contains(container)) return;
      const blob = new Blob([result.svg], { type: "image/svg+xml" });
      const url = URL.createObjectURL(blob);
      blobUrls.push(url);
      const img = document.createElement("img");
      img.src = url;
      img.alt = extractMermaidTitle(source);
      img.width = result.width;
      img.height = result.height;
      img.className = "md-mermaid-img";
      container.classList.remove("md-mermaid-loading");
      container.classList.add("md-mermaid-rendered");
      container.replaceChildren(img);
    } catch (err) {
      if (run !== mermaidRenderRun || !root.contains(container)) return;
      const reason = err instanceof Error ? err.message : undefined;
      renderMermaidError(container, source, reason);
    }
  }
}

watch(
  [renderedMarkdown, () => themeStore.resolvedThemeId],
  renderMermaidDiagrams,
  { immediate: true, flush: "post" },
);
onBeforeUnmount(() => {
  mermaidRenderRun++;
  releaseBlobUrls();
});
</script>
<template>
  <div
    ref="markdownPreviewRef"
    class="project-markdown scrollbar-inset h-full overflow-auto p-4 text-sm text-foreground"
    v-html="renderedMarkdown"
  ></div>
</template>
<style scoped>
.project-markdown {
  overflow-wrap: anywhere;
  word-break: break-word;
}

.project-markdown:deep(p) {
  margin: 0 0 0.85rem;
}

.project-markdown:deep(p:last-child) {
  margin-bottom: 0;
}

.project-markdown:deep(h1),
.project-markdown:deep(h2),
.project-markdown:deep(h3),
.project-markdown:deep(h4),
.project-markdown:deep(h5),
.project-markdown:deep(h6) {
  margin: 1.25rem 0 0.6rem;
  font-weight: 600;
  line-height: 1.2;
}

.project-markdown:deep(h1) {
  font-size: 1.5rem;
}

.project-markdown:deep(h2) {
  font-size: 1.25rem;
}

.project-markdown:deep(h3) {
  font-size: 1.125rem;
}

.project-markdown:deep(ul),
.project-markdown:deep(ol) {
  margin: 0 0 0.85rem;
  padding-left: 1.35rem;
}

.project-markdown:deep(li) {
  margin: 0.25rem 0;
}

.project-markdown:deep(a) {
  color: rgb(var(--color-accent));
  text-decoration: underline;
}

.project-markdown:deep(blockquote) {
  margin: 0 0 0.85rem;
  border-left: 3px solid rgb(var(--color-border));
  padding-left: 0.85rem;
  color: rgb(var(--color-subtle-foreground));
}

.project-markdown:deep(pre) {
  margin: 0 0 0.85rem;
  overflow-x: auto;
}

.project-markdown:deep(.md-mermaid) {
  margin: 0 0 1rem;
  overflow-x: auto;
  border: 1px solid rgb(var(--color-border));
  border-radius: 0.75rem;
  background: rgb(var(--color-surface) / 0.76);
  padding: 1rem;
}

.project-markdown:deep(.md-mermaid-source) {
  margin: 0;
}

.project-markdown:deep(.md-mermaid-loading) {
  color: rgb(var(--color-subtle-foreground));
}

.project-markdown:deep(.md-mermaid-rendered img.md-mermaid-img) {
  display: block;
  max-width: none;
  height: auto;
  margin: 0 auto;
}

.project-markdown:deep(.md-mermaid-error) {
  border-color: rgb(var(--color-danger) / 0.45);
}

.project-markdown:deep(.md-mermaid-error-message) {
  margin-bottom: 0.75rem;
  color: rgb(var(--color-danger));
  font-weight: 600;
}

.project-markdown:deep(code) {
  font-size: 0.875em;
}

.project-markdown:deep(img) {
  max-width: 100%;
  border-radius: 0.75rem;
}

.project-markdown:deep(table) {
  width: 100%;
  border-collapse: collapse;
  margin: 0 0 0.85rem;
}

.project-markdown:deep(th),
.project-markdown:deep(td) {
  border: 1px solid rgb(var(--color-border));
  padding: 0.5rem 0.65rem;
  text-align: left;
  vertical-align: top;
}
</style>
