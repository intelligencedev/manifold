export const HTML_PREVIEW_MAX_BYTES = 200 * 1024;
export const HTML_PREVIEW_CSP =
  "default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'";
export const INTERACTIVE_ARTIFACT_CSP =
  "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-src 'none'";

function parseRGB(raw: string, fallback: string): string {
  const parts = raw
    .trim()
    .split(/[\s,]+/)
    .map(Number);
  if (parts.length >= 3 && parts.slice(0, 3).every((n) => Number.isFinite(n))) {
    return `rgb(${parts[0]} ${parts[1]} ${parts[2]})`;
  }
  return fallback;
}

export function buildHtmlPreviewThemeColors(styles?: CSSStyleDeclaration) {
  const read = (names: string[], fallback: string): string => {
    if (!styles) return fallback;
    for (const name of names) {
      const value = styles.getPropertyValue(name).trim();
      if (value) return parseRGB(value, fallback);
    }
    return fallback;
  };
  return {
    bg: read(["--c-stage", "--color-surface", "--color-background"], "rgb(18 26 34)"),
    fg: read(["--c-ink", "--color-foreground"], "rgb(244 247 248)"),
    muted: read(["--color-muted-foreground"], "rgb(165 178 186)"),
    border: read(["--color-border"], "rgb(39 53 66)"),
    accent: read(["--color-accent"], "rgb(63 114 255)"),
  };
}

/**
 * Wraps model HTML inside a strict scriptless srcdoc document.
 * Always writes Manifold's own doctype, <html>, <head> with CSP FIRST, and
 * base styling, then places the model's text after <body> unchanged so even a
 * complete <!DOCTYPE html>...</html> page keeps its styles and <body> classes
 * while never weakening our CSP.
 */
export function buildHtmlPreviewDocument(
  source: string,
  styles?: CSSStyleDeclaration,
): string {
  const colors = buildHtmlPreviewThemeColors(styles);
  const baseStyle = [
    `html, body { margin: 0; padding: 12px; background: ${colors.bg}; color: ${colors.fg}; font-family: system-ui, -apple-system, sans-serif; font-size: 14px; line-height: 1.5; }`,
    `code, pre { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }`,
    `a { color: ${colors.accent}; }`,
    `table { border-collapse: collapse; max-width: 100%; }`,
    `th, td { border: 1px solid ${colors.border}; padding: 6px 10px; }`,
    `img { max-width: 100%; height: auto; }`,
    `*, *::before, *::after { box-sizing: border-box; }`,
  ].join("\n");

  return [
    "<!doctype html>",
    "<html>",
    "<head>",
    '<meta charset="UTF-8">',
    `<meta http-equiv="Content-Security-Policy" content="${HTML_PREVIEW_CSP}">`,
    `<style>${baseStyle}</style>`,
    "</head>",
    "<body>",
    source,
    "</body>",
    "</html>",
  ].join("\n");
}

export function buildInteractiveArtifactDocument(
  source: string,
  styles?: CSSStyleDeclaration,
): string {
  const colors = buildHtmlPreviewThemeColors(styles);
  const baseStyle = [
    `html, body { margin: 0; padding: 16px; background: ${colors.bg}; color: ${colors.fg}; font-family: system-ui, -apple-system, sans-serif; font-size: 14px; line-height: 1.5; }`,
    `code, pre { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }`,
    `a { color: ${colors.accent}; }`,
    `button, input, select, textarea { font: inherit; color: inherit; }`,
    `table { border-collapse: collapse; max-width: 100%; }`,
    `th, td { border: 1px solid ${colors.border}; padding: 6px 10px; }`,
    `img { max-width: 100%; height: auto; }`,
    `*, *::before, *::after { box-sizing: border-box; }`,
  ].join("\n");

  return [
    "<!doctype html>",
    "<html>",
    "<head>",
    '<meta charset="UTF-8">',
    `<meta http-equiv="Content-Security-Policy" content="${INTERACTIVE_ARTIFACT_CSP}">`,
    `<style>${baseStyle}</style>`,
    "</head>",
    "<body>",
    source,
    "</body>",
    "</html>",
  ].join("\n");
}

export function extractArtifactTitle(source: string): string {
  const titleMatch = source.match(/<title[^>]*>([\s\S]*?)<\/title>/i);
  if (titleMatch?.[1]?.trim()) {
    return titleMatch[1].replace(/<[^>]+>/g, "").trim().slice(0, 80);
  }
  const headingMatch = source.match(/<h[12][^>]*>([\s\S]*?)<\/h[12]>/i);
  if (headingMatch?.[1]?.trim()) {
    return headingMatch[1].replace(/<[^>]+>/g, "").trim().slice(0, 80);
  }
  return "Interactive Artifact";
}

export function htmlContainsScript(source: string): boolean {
  return /<script\b|\bon[a-z]+\s*=/i.test(source);
}

export function extractHtmlLinks(source: string): Array<{ href: string; label: string }> {
  if (typeof DOMParser === "undefined") return [];
  const doc = new DOMParser().parseFromString(source, "text/html");
  const seen = new Set<string>();
  const out: Array<{ href: string; label: string }> = [];
  for (const anchor of Array.from(doc.querySelectorAll("a[href]"))) {
    const raw = (anchor.getAttribute("href") || "").trim();
    if (!/^https?:\/\//i.test(raw) || seen.has(raw)) continue;
    seen.add(raw);
    const label = (anchor.textContent || "").trim() || raw;
    out.push({ href: raw, label });
    if (out.length >= 20) break;
  }
  return out;
}
