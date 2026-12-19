import createDOMPurify from "dompurify";

// Keep the hooks private. Markdown and the raw HTML view share this policy,
// including tool results and participant summaries.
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
    const source = data.attrValue.trim();
    data.keepAttr =
      /^(?:data:image\/(?:gif|png|jpeg|webp);base64,|[\w.-]+$)/i.test(source);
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

export function sanitizeProse(html: string): string {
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
}

const diagrams = createDOMPurify(window);
diagrams.addHook("uponSanitizeAttribute", (_node, data) => {
  const value = data.attrValue;
  // Mermaid uses local marker and gradient references. No other document
  // or stylesheet should be able to supply paint for a preview.
  if (/url\s*\(/i.test(value) && !/^url\(#[\w:.-]+\)$/.test(value)) {
    data.keepAttr = false;
  }
});

export function sanitizeDiagram(svg: string): string {
  return diagrams.sanitize(svg, {
    USE_PROFILES: { svg: true, svgFilters: true },
    FORBID_TAGS: [
      "style",
      "foreignObject",
      "image",
      "feImage",
      "use",
      "a",
      "animate",
      "set",
    ],
    FORBID_ATTR: ["style", "href", "xlink:href", "tabindex"],
  });
}
