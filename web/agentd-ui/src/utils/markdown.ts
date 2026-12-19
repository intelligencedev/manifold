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
}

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
export function renderMarkdown(
  value: string,
  options: RenderMarkdownOptions = {},
): string {
  if (!value) {
    return "";
  }
  // Keep an unfinished table row out of the table while a response is streaming.
  // Markdown-it reparses the whole response for every delta; holding back only
  // the current row prevents the table DOM from repeatedly changing shape.
  const tableSplit = options.streaming
    ? splitIncompleteStreamingTableRow(value)
    : null;
  const pendingTableRow = tableSplit?.pending ?? "";

  // For non-table streaming text, isolate the current partial tail so the
  // stable prefix is rendered and cached once. Falls back gracefully
  // (whole-value render) when the tail is embedded in an open construct.
  const tailSplit = options.streaming
    ? splitStreamingTail(
        pendingTableRow ? value : (tableSplit?.stable ?? value),
      )
    : null;
  const pendingTail = tailSplit?.pending ?? "";
  const baseText = tailSplit?.stable ?? value;

  // During streaming, the content may include an unclosed fenced code block (```)
  // which prevents proper formatting until the final chunk arrives. To improve
  // UX, temporarily close an unbalanced fence before rendering.
  let text = normalizeIndentedHtmlBlocks(baseText);
  try {
    const re = /(^|\n)```/g;
    let count = 0;
    while (re.exec(text)) count += 1;
    if (count % 2 === 1) {
      text += "\n```";
    }
  } catch {
    // no-op: fallback to raw value
  }

  const rendered = md.render(text, { mermaid: options.mermaid === true });

  const pending =
    pendingTableRow || pendingTail
      ? `${rendered}${pendingTail ? "\n" : ""}<div class="md-streaming-pending">${md.utils.escapeHtml(
          pendingTableRow || pendingTail,
        )}</div>`
      : rendered;
  return sanitizeProse(pending);
}
