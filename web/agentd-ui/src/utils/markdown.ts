import MarkdownIt from "markdown-it";
import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import css from "highlight.js/lib/languages/css";
import diff from "highlight.js/lib/languages/diff";
import dockerfile from "highlight.js/lib/languages/dockerfile";
import go from "highlight.js/lib/languages/go";
import javascript from "highlight.js/lib/languages/javascript";
import json from "highlight.js/lib/languages/json";
import markdown from "highlight.js/lib/languages/markdown";
import plaintext from "highlight.js/lib/languages/plaintext";
import python from "highlight.js/lib/languages/python";
import shell from "highlight.js/lib/languages/shell";
import sql from "highlight.js/lib/languages/sql";
import typescript from "highlight.js/lib/languages/typescript";
import xml from "highlight.js/lib/languages/xml";
import yaml from "highlight.js/lib/languages/yaml";
import { sanitizeProse } from "./sanitize";
import { projectFileUrl } from "@/api/clientProjects";

hljs.registerLanguage("bash", bash);
hljs.registerLanguage("css", css);
hljs.registerLanguage("diff", diff);
hljs.registerLanguage("dockerfile", dockerfile);
hljs.registerLanguage("go", go);
hljs.registerLanguage("javascript", javascript);
hljs.registerLanguage("json", json);
hljs.registerLanguage("markdown", markdown);
hljs.registerLanguage("plaintext", plaintext);
hljs.registerLanguage("python", python);
hljs.registerLanguage("shell", shell);
hljs.registerLanguage("sql", sql);
hljs.registerLanguage("typescript", typescript);
hljs.registerLanguage("xml", xml);
hljs.registerLanguage("yaml", yaml);

hljs.registerAliases(["sh", "zsh"], { languageName: "bash" });
hljs.registerAliases(["js", "jsx"], { languageName: "javascript" });
hljs.registerAliases(["md"], { languageName: "markdown" });
hljs.registerAliases(["text", "txt"], { languageName: "plaintext" });
hljs.registerAliases(["py"], { languageName: "python" });
hljs.registerAliases(["ts", "tsx"], { languageName: "typescript" });
hljs.registerAliases(["html", "svg", "vue"], { languageName: "xml" });
hljs.registerAliases(["yml"], { languageName: "yaml" });

export interface RenderMarkdownOptions {
  mermaid?: boolean;
  streaming?: boolean;
  projectId?: string;
  projectRoot?: string;
}

export type ResponseBlock =
  | { type: "markdown"; key: string; html: string }
  | { type: "mermaid" | "svg"; key: string; source: string; closed: boolean }
  | {
      type: "html";
      key: string;
      source: string;
      closed: boolean;
      preview: boolean;
      interactive?: boolean;
    };

function wrapHighlighted(value: string, language?: string) {
  const languageClass = language ? ` language-${language}` : "";
  const langLabel = language
    ? `<span class="md-lang">${md.utils.escapeHtml(language)}</span>`
    : "";
  return `
    <div class="md-codeblock">
      <div class="md-codeblock-toolbar">
        ${langLabel}
        <button type="button" class="md-copy-btn" data-copy>Copy</button>
      </div>
      <pre class="hljs${languageClass}"><code class="hljs${languageClass}">${value}</code></pre>
    </div>
  `;
}

function renderMermaidPlaceholder(value: string) {
  return `
    <div class="md-mermaid" data-mermaid-diagram="true" role="img" aria-label="Mermaid diagram">
      <pre class="md-mermaid-source"><code>${md.utils.escapeHtml(value)}</code></pre>
    </div>
  `;
}

const md = new MarkdownIt({
  html: true,
  linkify: true,
  typographer: true,
  breaks: true,
  highlight(code: string, language?: string) {
    const lang = language?.trim().split(/\s+/)[0];
    if (lang && hljs.getLanguage(lang)) {
      try {
        const { value } = hljs.highlight(code, {
          language: lang,
          ignoreIllegals: true,
        });
        return wrapHighlighted(value, lang);
      } catch (error) {
        console.warn("markdown highlight failed", error);
        const escaped = md.utils.escapeHtml(code);
        return wrapHighlighted(escaped, lang);
      }
    }

    const escaped = md.utils.escapeHtml(code);
    return wrapHighlighted(escaped);
  },
});
const defaultFence =
  md.renderer.rules.fence ??
  ((tokens: any[], idx: number, options: any, env: any, self: any) =>
    self.renderToken(tokens, idx, options));

const defaultTableOpen =
  md.renderer.rules.table_open ??
  ((tokens: any[], idx: number, options: any, env: any, self: any) =>
    self.renderToken(tokens, idx, options));
const defaultTableClose =
  md.renderer.rules.table_close ??
  ((tokens: any[], idx: number, options: any, env: any, self: any) =>
    self.renderToken(tokens, idx, options));

md.renderer.rules.table_open = (
  tokens: any[],
  idx: number,
  options: any,
  env: any,
  self: any,
) =>
  `<div class="md-table-scroll">${defaultTableOpen(tokens, idx, options, env, self)}`;

md.renderer.rules.table_close = (
  tokens: any[],
  idx: number,
  options: any,
  env: any,
  self: any,
) => `${defaultTableClose(tokens, idx, options, env, self)}</div>`;

const defaultImageRule =
  md.renderer.rules.image ??
  ((tokens: any[], idx: number, options: any, env: any, self: any) =>
    self.renderToken(tokens, idx, options));

function resolveProjectImagePath(
  rawSrc: string,
  projectId?: string,
  projectRoot?: string,
): string | null {
  const src = rawSrc.trim();
  if (!src) return null;
  if (/^data:image\/(?:gif|png|jpeg|webp);base64,/i.test(src)) return src;
  if (/^[a-z][a-z0-9+.-]*:/i.test(src) || src.startsWith("//")) return null;
  if (!projectId) return null;

  let rel = src;
  if (src.startsWith("/")) {
    const root = projectRoot?.replace(/\/+$/, "") || "";
    if (!root || !src.startsWith(root + "/")) return null;
    rel = src.slice(root.length + 1);
  }
  if (!rel || rel.split("/").some((part) => part === "..")) return null;
  if (!/\.(?:png|jpe?g|gif|webp|svg)$/i.test(rel)) return null;
  return projectFileUrl(projectId, rel);
}

md.renderer.rules.image = (
  tokens: any[],
  idx: number,
  options: any,
  env: any,
  self: any,
) => {
  const token = tokens[idx];
  const src = token.attrGet("src") || "";
  const resolved = resolveProjectImagePath(src, env?.projectId, env?.projectRoot);
  if (!resolved) {
    const alt = self.renderInlineAsText(token.children || [], options, env);
    const label = alt ? `${alt} (${src})` : src;
    return md.utils.escapeHtml(label);
  }
  token.attrSet("src", resolved);
  token.attrSet("data-project-image", "true");
  return defaultImageRule(tokens, idx, options, env, self);
};

function normalizeIndentedHtmlBlocks(value: string): string {
  const lines = value.split("\n");
  let inFence = false;

  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index];
    if (/^ {0,3}```/.test(line)) {
      inFence = !inFence;
      continue;
    }
    if (inFence) continue;
    if (!/^\s{4,}(?:<|<!--)/.test(line)) continue;

    lines[index] = line.trimStart();
  }

  return lines.join("\n");
}

md.renderer.rules.fence = (
  tokens: any[],
  idx: number,
  options: any,
  env: any,
  self: any,
) => {
  const token = tokens[idx];
  const info = token.info ? token.info.trim().split(/\s+/)[0] : "";
  if (env?.mermaid === true && (info === "mermaid" || info === "mmd")) {
    return `${renderMermaidPlaceholder(token.content)}\n`;
  }
  const highlighted = options.highlight
    ? options.highlight(token.content, info)
    : "";
  if (highlighted && highlighted !== token.content) {
    return `${highlighted}\n`;
  }
  return defaultFence(tokens, idx, options, env, self);
};

const TABLE_SEPARATOR_RE =
  /^\s*\|?\s*:?-{1,}:?\s*(?:\|\s*:?-{1,}:?\s*)+\|?\s*$/;

function isTableRow(line: string): boolean {
  return line.includes("|") && !line.trim().startsWith("```");
}

function splitIncompleteStreamingTableRow(
  value: string,
): { stable: string; pending: string } | null {
  if (value.endsWith("\n")) return null;

  const lineStart = value.lastIndexOf("\n") + 1;
  const pending = value.slice(lineStart);
  if (!isTableRow(pending)) return null;

  const stable = value.slice(0, lineStart);
  const completedLines = stable.split("\n").slice(0, -1);
  let separatorFound = false;

  for (let index = completedLines.length - 1; index >= 0; index -= 1) {
    const line = completedLines[index];
    if (!line.trim()) break;
    if (TABLE_SEPARATOR_RE.test(line)) {
      separatorFound = true;
      break;
    }
    if (!isTableRow(line)) return null;
  }

  return separatorFound ? { stable, pending } : null;
}

/**
 * Splits markdown that is currently being streamed into a stable prefix and
 * a short pending tail. Only the tail changes between deltas, so the DOM
 * for the stable prefix stays intact instead of being re-created on every
 * chunk (which is what causes the flicker).
 *
 * Returns `null` when the current tail is embedded in an open construct
 * (fenced code block, inline code, or a markdown link) -- in those cases
 * removing the tail would corrupt rendering -- so callers must fall back to
 * rendering the whole value.
 */
function splitStreamingTail(
  value: string,
): { stable: string; pending: string } | null {
  // A space is still part of the pending line. Switching to fully formatted
  // Markdown at each word boundary makes lists and headings jump as we type.
  if (!value || value.endsWith("\n")) return null;

  // Never treat the closing fence of a code block as a pending tail: the
  // fence line must stay attached to the block it closes.
  if (/```\s*$/.test(value)) return null;

  const windowsLineEnd = value.indexOf("\r\n");
  if (windowsLineEnd !== -1 && windowsLineEnd >= value.length - 2) return null;

  const lineStart = value.lastIndexOf("\n") + 1;
  const pending = value.slice(lineStart).trimEnd();
  if (!pending) return null;
  if (lineStart === 0) return null;
  // Cap the tail so a huge unwrapped last line can't be re-styled and
  // re-animated on every delta.
  if (pending.length > 120) return null;

  const pendingOpenBacktickCount = (pending.match(/`/g) || []).length;
  const pendingOpenParenCount = (pending.match(/\(/g) || []).length;
  const pendingCloseParenCount = (pending.match(/\)/g) || []).length;

  // Balance the tail alone; an open inline-code span would get restyled and
  // re-animated on every chunk (visually that's a stutter, not a flicker).
  if (pendingOpenBacktickCount % 2 !== 0) return null;

  // Unbalanced parentheses usually mean an in-progress link like
  // `[label](https://examp`; splitting mid-URL would produce a broken
  // anchor, so render the whole value until the link closes.
  if (pendingOpenParenCount !== pendingCloseParenCount) return null;

  const stable = value.slice(0, lineStart);
  return { stable, pending };
}
function balanceUnclosedFence(text: string): string {
  const lines = text.split("\n");
  let openChar = "";
  let openLen = 0;
  for (const line of lines) {
    const match = line.match(/^ {0,3}(`{3,}|~{3,})(.*)$/);
    if (!match) continue;
    const marker = match[1];
    const rest = match[2];
    if (!openChar) {
      if (marker[0] === "`" && rest.includes("`")) continue;
      openChar = marker[0];
      openLen = marker.length;
    } else if (
      marker[0] === openChar &&
      marker.length >= openLen &&
      rest.trim() === ""
    ) {
      openChar = "";
      openLen = 0;
    }
  }
  if (openChar) {
    return `${text}\n${openChar.repeat(openLen)}`;
  }
  return text;
}

function isFenceClosedInSource(
  originalLines: string[],
  map: [number, number] | null | undefined,
  markup: string,
): boolean {
  if (!map || !markup) return false;
  const openChar = markup[0];
  const openLen = markup.length;
  const endIdx = map[1] - 1;
  if (endIdx <= map[0] || endIdx >= originalLines.length) return false;
  const line = originalLines[endIdx];
  const match = line.match(/^ {0,3}(`{3,}|~{3,})\s*$/);
  return Boolean(match && match[1][0] === openChar && match[1].length >= openLen);
}

function classifyRichFence(
  info: string,
):
  | { type: "mermaid" | "svg" }
  | { type: "html"; preview: boolean; interactive?: boolean }
  | null {
  const lang = info.trim().split(/\s+/)[0]?.toLowerCase() ?? "";
  if (lang === "mermaid" || lang === "mmd") return { type: "mermaid" };
  if (lang === "svg") return { type: "svg" };
  if (lang === "html-app" || lang === "artifact" || lang === "interactive-html") {
    return { type: "html", preview: true, interactive: true };
  }
  if (lang === "html-preview") return { type: "html", preview: true };
  if (lang === "html") return { type: "html", preview: false };
  return null;
}

export function renderMarkdown(
  value: string,
  options: RenderMarkdownOptions = {},
): string {
  if (!value) {
    return "";
  }
  const tableSplit = options.streaming
    ? splitIncompleteStreamingTableRow(value)
    : null;
  const pendingTableRow = tableSplit?.pending ?? "";

  const tailSplit = options.streaming
    ? splitStreamingTail(
        pendingTableRow ? value : (tableSplit?.stable ?? value),
      )
    : null;
  const pendingTail = tailSplit?.pending ?? "";
  const baseText = tailSplit?.stable ?? value;

  const text = balanceUnclosedFence(normalizeIndentedHtmlBlocks(baseText));
  const env = {
    mermaid: options.mermaid === true,
    projectId: options.projectId,
    projectRoot: options.projectRoot,
  };
  const rendered = md.render(text, env);

  const pending =
    pendingTableRow || pendingTail
      ? `${rendered}${pendingTail ? "\n" : ""}<div class="md-streaming-pending">${md.utils.escapeHtml(
          pendingTableRow || pendingTail,
        )}</div>`
      : rendered;
  return sanitizeProse(pending, { projectId: options.projectId });
}

/**
 * Parses markdown once with a shared env (preserving reference links and
 * ordered list numbering), then splits the token stream at top-level rich
 * fences (`mermaid`/`mmd`, `svg`, `html-preview`, `html`).
 */
function hasUnclosedFence(text: string): boolean {
  return balanceUnclosedFence(text) !== text;
}

export function renderBlocks(
  value: string,
  options: RenderMarkdownOptions = {},
): ResponseBlock[] {
  if (!value) return [];

  const unclosedFence = hasUnclosedFence(normalizeIndentedHtmlBlocks(value));
  const tableSplit =
    options.streaming && !unclosedFence
      ? splitIncompleteStreamingTableRow(value)
      : null;
  const pendingTableRow = tableSplit?.pending ?? "";
  const tailSplit =
    options.streaming && !unclosedFence
      ? splitStreamingTail(
          pendingTableRow ? value : (tableSplit?.stable ?? value),
        )
      : null;
  const pendingTail = tailSplit?.pending ?? "";
  const baseText = tailSplit?.stable ?? value;

  const normalizedOriginal = normalizeIndentedHtmlBlocks(baseText);
  const originalLines = normalizedOriginal.split("\n");
  const text = balanceUnclosedFence(normalizedOriginal);

  const env = {
    mermaid: false,
    projectId: options.projectId,
    projectRoot: options.projectRoot,
  };
  const tokens = md.parse(text, env);
  const blocks: ResponseBlock[] = [];
  let mdChunk: any[] = [];
  let blockIndex = 0;

  const flushMarkdown = (extraPending = "") => {
    if (mdChunk.length === 0 && !extraPending) return;
    const rawHtml =
      mdChunk.length > 0
        ? md.renderer.render(mdChunk, md.options, env)
        : "";
    mdChunk = [];
    const combined = extraPending
      ? `${rawHtml}${pendingTail ? "\n" : ""}<div class="md-streaming-pending">${md.utils.escapeHtml(
          extraPending,
        )}</div>`
      : rawHtml;
    const sanitized = sanitizeProse(combined, {
      projectId: options.projectId,
    });
    if (sanitized) {
      blocks.push({
        type: "markdown",
        key: String(blockIndex++),
        html: sanitized,
      });
    }
  };

  for (const token of tokens) {
    if (token.type === "fence" && token.level === 0) {
      const kind = classifyRichFence(token.info || "");
      if (kind) {
        flushMarkdown();
        const closed = isFenceClosedInSource(
          originalLines,
          token.map,
          token.markup,
        );
        if (kind.type === "html") {
          blocks.push({
            type: "html",
            key: String(blockIndex++),
            source: token.content,
            closed,
            preview: kind.preview,
            interactive: kind.interactive,
          });
        } else {
          blocks.push({
            type: kind.type,
            key: String(blockIndex++),
            source: token.content,
            closed,
          });
        }
        continue;
      }
    }
    mdChunk.push(token);
  }

  flushMarkdown(pendingTableRow || pendingTail);
  return blocks;
}
