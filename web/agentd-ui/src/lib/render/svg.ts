export interface PreparedSvg {
  svg: string;
  width: number;
  height: number;
  title: string;
}

const MAX_SVG_BYTES = 500 * 1024;

function parsePositiveSize(raw: string | null): number | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!trimmed || trimmed.endsWith("%")) return null;
  const match = trimmed.match(/^([0-9]*\.?[0-9]+)(?:px)?$/i);
  if (!match) return null;
  const value = Number(match[1]);
  return Number.isFinite(value) && value > 0 ? value : null;
}

/**
 * Validates and prepares an SVG string for display inside an <img> tag.
 * Because it is never injected into the DOM, its <style>, style=, and <use>
 * elements stay intact and isolated with zero ID collisions.
 */
export function prepareSvg(source: string): PreparedSvg {
  const bytes = new TextEncoder().encode(source).byteLength;
  if (bytes > MAX_SVG_BYTES) {
    throw new Error("This drawing is too large to display (limit 500 KB).");
  }
  const parser = new DOMParser();
  const doc = parser.parseFromString(source, "image/svg+xml");
  if (doc.querySelector("parsererror")) {
    throw new Error("This drawing could not be parsed as valid SVG.");
  }
  const root = doc.documentElement;
  if (!root || root.nodeName.toLowerCase() !== "svg") {
    throw new Error("This drawing does not have an <svg> root element.");
  }
  if (!root.getAttribute("xmlns")) {
    root.setAttribute("xmlns", "http://www.w3.org/2000/svg");
  }

  const rawViewBox = root.getAttribute("viewBox");
  let vbW: number | null = null;
  let vbH: number | null = null;
  if (rawViewBox) {
    const parts = rawViewBox
      .trim()
      .split(/[\s,]+/)
      .map(Number);
    if (
      parts.length === 4 &&
      parts.every((n) => Number.isFinite(n)) &&
      parts[2] > 0 &&
      parts[3] > 0
    ) {
      vbW = parts[2];
      vbH = parts[3];
    }
  }

  let width = parsePositiveSize(root.getAttribute("width"));
  let height = parsePositiveSize(root.getAttribute("height"));

  if (vbW !== null && vbH !== null) {
    if (width === null && height === null) {
      width = vbW;
      height = vbH;
    } else if (width !== null && height === null) {
      height = (width * vbH) / vbW;
    } else if (width === null && height !== null) {
      width = (height * vbW) / vbH;
    }
  } else if (width !== null && height !== null) {
    root.setAttribute("viewBox", `0 0 ${width} ${height}`);
  } else {
    throw new Error("This drawing does not say how big it is.");
  }

  if (width === null || height === null) {
    throw new Error("This drawing does not say how big it is.");
  }

  const finalW = Math.ceil(width);
  const finalH = Math.ceil(height);
  root.setAttribute("width", String(finalW));
  root.setAttribute("height", String(finalH));

  const titleEl = root.querySelector("title");
  const title = titleEl?.textContent?.trim() || "Diagram";

  return {
    svg: new XMLSerializer().serializeToString(root),
    width: finalW,
    height: finalH,
    title,
  };
}
