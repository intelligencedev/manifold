import createDOMPurify from "dompurify";

export interface SanitizeProseOptions {
  projectId?: string;
}

const IMAGE_EXT_RE = /\.(?:png|jpe?g|gif|webp|svg)$/i;
const RASTER_DATA_URL_RE = /^data:image\/(?:gif|png|jpeg|webp);base64,/i;

function isAllowedProjectImageSrc(raw: string, projectId?: string): boolean {
  const source = raw.trim();
  if (!source) return false;
  if (RASTER_DATA_URL_RE.test(source)) return true;
  if (!projectId) return false;

  let parsed: URL;
  try {
    const base =
      typeof window !== "undefined" && window.location?.origin
        ? window.location.origin
        : "http://manifold.local";
    parsed = new URL(source, base);
    if (parsed.origin !== base) return false;
  } catch {
    return false;
  }

  const expectedPath = `/api/projects/${encodeURIComponent(projectId)}/files`;
  if (parsed.pathname !== expectedPath) return false;

  const keys = Array.from(parsed.searchParams.keys());
  if (keys.length !== 1 || keys[0] !== "path") return false;

  const rawPath = parsed.searchParams.get("path") ?? "";
  if (!rawPath) return false;

  let decoded = rawPath;
  try {
    decoded = decodeURIComponent(rawPath);
  } catch {
    return false;
  }
  if (
    decoded.startsWith("/") ||
    decoded.startsWith("\\") ||
    rawPath.includes("%2e") ||
    rawPath.includes("%2E") ||
    decoded.includes("\\") ||
    decoded.split("/").some((part) => part === "..") ||
    !IMAGE_EXT_RE.test(decoded)
  ) {
    return false;
  }
  return true;
}

// Keep the hooks private. Markdown and the raw HTML view share this policy,
// including tool results and participant summaries.
let activeProjectId: string | undefined;
const prose = createDOMPurify(window);
prose.addHook("uponSanitizeAttribute", (_node, data) => {
  if (data.attrName === "style") {
    // Preserve simple layout hints without accepting arbitrary CSS.
    data.keepAttr =
      /^display\s*:\s*(?:flex|inline-flex|grid|block|inline|inline-block)\s*;?$/i.test(
        data.attrValue.trim(),
      );
  }
  if (data.attrName === "src") {
    // Do not make a network request just because a message was displayed.
    data.keepAttr = isAllowedProjectImageSrc(data.attrValue, activeProjectId);
  }
  if (data.attrName === "href") {
    data.keepAttr = /^(?:https?:\/\/|mailto:|#)/i.test(data.attrValue.trim());
  }
  // An inline drawing may paint from its own gradients and markers only.
  if (
    /url\s*\(/i.test(data.attrValue) &&
    !/^url\(#[\w:.-]+\)$/.test(data.attrValue.trim())
  ) {
    data.keepAttr = false;
  }
});

export function sanitizeProse(
  html: string,
  options: SanitizeProseOptions = {},
): string {
  activeProjectId = options.projectId?.trim() || undefined;
  try {
    return prose.sanitize(html, {
      // Inline SVG is a drawing, never a document: no embedded HTML, no
      // fetched or referenced content, no animation of attributes.
      USE_PROFILES: { html: true, svg: true, svgFilters: true },
      FORBID_TAGS: [
        "foreignObject",
        "image",
        "feImage",
        "use",
        "animate",
        "set",
        "style",
        "form",
        "input",
        "select",
        "textarea",
        "audio",
        "video",
        "source",
        "track",
        "picture",
        "iframe",
        "object",
        "embed",
        "link",
        "base",
      ],
      FORBID_ATTR: [
        "srcset",
        "ping",
        "background",
        "formaction",
        "form",
        "autofocus",
        "target",
        "download",
        "xlink:href",
      ],
    });
  } finally {
    activeProjectId = undefined;
  }
}

export { isAllowedProjectImageSrc };
