<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { renderMarkdown } from "@/utils/markdown";
import { sanitizeDiagram } from "@/utils/sanitize";
const props = defineProps<{ source: string }>();
const markdownPreviewRef = ref<HTMLElement | null>(null);
const renderedMarkdown = computed(() =>
  renderMarkdown(props.source, { mermaid: true }),
);
let mermaidLoad: Promise<typeof import("mermaid").default> | null = null;
let mermaidRenderRun = 0;

function loadMermaid() {
  if (!mermaidLoad) {
    mermaidLoad = import("mermaid").then(({ default: mermaid }) => mermaid);
  }
  return mermaidLoad;
}

function getThemeColor(
  styles: CSSStyleDeclaration,
  name: string,
  fallback: string,
) {
  const value = styles.getPropertyValue(name).trim();
  return value ? `rgb(${value})` : fallback;
}

function initializeMermaid(mermaid: typeof import("mermaid").default) {
  const styles = getComputedStyle(document.documentElement);
  const surface = getThemeColor(styles, "--color-surface", "#121a22");
  const surfaceMuted = getThemeColor(
    styles,
    "--color-surface-muted",
    "#18232d",
  );
  const foreground = getThemeColor(styles, "--color-foreground", "#f4f7f8");
  const border = getThemeColor(styles, "--color-border", "#273542");
  const accent = getThemeColor(styles, "--color-accent", "#3f72ff");

  mermaid.initialize({
    startOnLoad: false,
    securityLevel: "strict",
    theme: "base",
    htmlLabels: false,
    themeVariables: {
      background: surface,
      mainBkg: surfaceMuted,
      nodeBkg: surfaceMuted,
      primaryColor: surfaceMuted,
      primaryTextColor: foreground,
      nodeTextColor: foreground,
      primaryBorderColor: border,
      lineColor: border,
      textColor: foreground,
      titleColor: foreground,
      edgeLabelBackground: surface,
      clusterBkg: surface,
      clusterBorder: border,
      secondaryColor: surface,
      secondaryTextColor: foreground,
      secondaryBorderColor: border,
      tertiaryColor: surface,
      tertiaryTextColor: foreground,
      tertiaryBorderColor: border,
      noteBkgColor: surfaceMuted,
      noteTextColor: foreground,
      noteBorderColor: accent,
      fontFamily:
        "Hanken Grotesk, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, sans-serif",
    },
    flowchart: {
      htmlLabels: false,
    },
  });
}

function renderMermaidError(container: HTMLElement, source: string) {
  container.classList.remove("md-mermaid-loading");
  container.classList.add("md-mermaid-error");
  const message = document.createElement("div");
  message.className = "md-mermaid-error-message";
  message.textContent = "Unable to render Mermaid diagram.";
  const pre = document.createElement("pre");
  pre.className = "md-mermaid-source";
  const code = document.createElement("code");
  code.textContent = source;
  pre.appendChild(code);
  container.replaceChildren(message, pre);
}

async function renderMermaidDiagrams() {
  const run = ++mermaidRenderRun;

  await nextTick();
  const root = markdownPreviewRef.value;
  if (!root || run !== mermaidRenderRun) return;

  const diagrams = Array.from(
    root.querySelectorAll<HTMLElement>('[data-mermaid-diagram="true"]'),
  );
  if (!diagrams.length) return;

  diagrams.forEach((container) => {
    container.classList.add("md-mermaid-loading");
  });

  let mermaid: typeof import("mermaid").default;
  try {
    mermaid = await loadMermaid();
  } catch {
    // Keep source visible offline and allow a later preview to retry.
    mermaidLoad = null;
    if (run !== mermaidRenderRun || !root.isConnected) return;
    diagrams.forEach((container) => {
      const source =
        container.querySelector(".md-mermaid-source")?.textContent ?? "";
      renderMermaidError(container, source);
    });
    return;
  }

  initializeMermaid(mermaid);

  for (const [index, container] of diagrams.entries()) {
    if (run !== mermaidRenderRun || !root.contains(container)) return;
    const source =
      container.querySelector(".md-mermaid-source")?.textContent ?? "";
    if (!source.trim()) continue;

    try {
      const { svg } = await mermaid.render(
        `project-mermaid-${run}-${index}`,
        source,
      );
      if (run !== mermaidRenderRun || !root.contains(container)) return;
      container.classList.remove("md-mermaid-loading");
      container.classList.add("md-mermaid-rendered");
      container.innerHTML = sanitizeDiagram(svg);
    } catch {
      if (run !== mermaidRenderRun || !root.contains(container)) return;
      renderMermaidError(container, source);
    }
  }
}

watch(renderedMarkdown, renderMermaidDiagrams, {
  immediate: true,
  flush: "post",
});
onBeforeUnmount(() => {
  mermaidRenderRun++;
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

.project-markdown:deep(.md-mermaid-rendered svg) {
  display: block;
  max-width: 100%;
  height: auto;
  margin: 0 auto;
  color: rgb(var(--color-foreground));
}

.project-markdown:deep(.md-mermaid-rendered svg text),
.project-markdown:deep(.md-mermaid-rendered svg .label),
.project-markdown:deep(.md-mermaid-rendered svg .nodeLabel),
.project-markdown:deep(.md-mermaid-rendered svg .edgeLabel) {
  color: rgb(var(--color-foreground)) !important;
  fill: rgb(var(--color-foreground)) !important;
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
