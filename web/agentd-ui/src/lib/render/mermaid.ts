export interface MermaidDrawResult {
  svg: string;
  width: number;
  height: number;
}

type MermaidModule = typeof import("mermaid").default;

let mermaidLoad: Promise<MermaidModule> | null = null;
let drawQueue: Promise<void> = Promise.resolve();
let renderSeq = 0;

const SYSTEM_FONT = "system-ui, -apple-system, sans-serif";
const MERMAID_MAX_CHARS = 50_000;
const DEFAULT_SECURE_KEYS = [
  "secure",
  "securityLevel",
  "startOnLoad",
  "maxTextSize",
  "maxEdges",
  "htmlLabels",
  "suppressErrorRendering",
  // Prevent diagrams from injecting external stylesheets or fonts while
  // Mermaid temporarily mounts a measurement element in the main page.
  "themeCSS",
  "themeVariables",
  "fontFamily",
  "altFontFamily",
];

function loadMermaid(): Promise<MermaidModule> {
  if (!mermaidLoad) {
    mermaidLoad = import("mermaid").then(({ default: mermaid }) => mermaid);
  }
  return mermaidLoad;
}

function parseRGB(raw: string, fallback: [number, number, number]): [number, number, number] {
  const parts = raw
    .trim()
    .split(/[\s,]+/)
    .map((n) => Number(n));
  if (parts.length >= 3 && parts.slice(0, 3).every((n) => Number.isFinite(n))) {
    return [parts[0], parts[1], parts[2]];
  }
  return fallback;
}

function rgbString([r, g, b]: [number, number, number]): string {
  return `rgb(${r} ${g} ${b})`;
}

function relativeLuminance([r, g, b]: [number, number, number]): number {
  const toLinear = (c: number) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * toLinear(r) + 0.7152 * toLinear(g) + 0.0722 * toLinear(b);
}

function contrastRatio(a: [number, number, number], b: [number, number, number]): number {
  const l1 = relativeLuminance(a);
  const l2 = relativeLuminance(b);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

function pickLabelColor(
  fill: [number, number, number],
  ink: [number, number, number],
  stage: [number, number, number],
): string {
  return contrastRatio(fill, ink) >= contrastRatio(fill, stage)
    ? rgbString(ink)
    : rgbString(stage);
}

export function buildMermaidThemeVariables(styles?: CSSStyleDeclaration) {
  const read = (names: string[], fallback: [number, number, number]): [number, number, number] => {
    if (!styles) return fallback;
    for (const name of names) {
      const value = styles.getPropertyValue(name).trim();
      if (value) return parseRGB(value, fallback);
    }
    return fallback;
  };

  const stage = read(["--c-stage", "--color-background"], [9, 13, 18]);
  const surface = read(["--color-surface", "--c-stage"], [18, 26, 34]);
  const surfaceMuted = read(["--color-surface-muted", "--color-surface"], [24, 35, 45]);
  const ink = read(["--c-ink", "--color-foreground"], [244, 247, 248]);
  const border = read(["--color-border"], [39, 53, 66]);
  const accent = read(["--color-accent"], [63, 114, 255]);

  const laneFallbacks: Array<[number, number, number]> = [
    [63, 114, 255],
    [82, 214, 163],
    [226, 180, 88],
    [223, 102, 114],
    [86, 180, 216],
    [165, 178, 186],
  ];
  const lanes = [
    read(["--c-lane-0", "--color-accent"], laneFallbacks[0]),
    read(["--c-lane-1", "--color-live", "--color-success"], laneFallbacks[1]),
    read(["--c-lane-2", "--color-warning"], laneFallbacks[2]),
    read(["--c-lane-3", "--color-danger"], laneFallbacks[3]),
    read(["--c-lane-4", "--color-info"], laneFallbacks[4]),
    read(["--c-lane-5", "--color-muted-foreground"], laneFallbacks[5]),
  ];

  const vars: Record<string, string> = {
    background: rgbString(surface),
    mainBkg: rgbString(surfaceMuted),
    nodeBkg: rgbString(surfaceMuted),
    primaryColor: rgbString(surfaceMuted),
    primaryTextColor: rgbString(ink),
    nodeTextColor: rgbString(ink),
    primaryBorderColor: rgbString(border),
    lineColor: rgbString(border),
    textColor: rgbString(ink),
    titleColor: rgbString(ink),
    edgeLabelBackground: rgbString(surface),
    clusterBkg: rgbString(surface),
    clusterBorder: rgbString(border),
    secondaryColor: rgbString(surface),
    secondaryTextColor: rgbString(ink),
    secondaryBorderColor: rgbString(border),
    tertiaryColor: rgbString(surface),
    tertiaryTextColor: rgbString(ink),
    tertiaryBorderColor: rgbString(border),
    noteBkgColor: rgbString(surfaceMuted),
    noteTextColor: rgbString(ink),
    noteBorderColor: rgbString(accent),
    // Bundled fonts are unavailable inside <img> SVGs; use system fonts so
    // Mermaid's text measurements match what the browser renders.
    fontFamily: SYSTEM_FONT,
  };

  for (let i = 0; i < 12; i += 1) {
    const fill = lanes[i % lanes.length];
    const label = pickLabelColor(fill, ink, stage);
    vars[`cScale${i}`] = rgbString(fill);
    vars[`cScaleLabel${i}`] = label;
    vars[`cScaleInv${i}`] = label;
  }
  for (let i = 0; i < 8; i += 1) {
    const fill = lanes[i % lanes.length];
    const label = pickLabelColor(fill, ink, stage);
    vars[`git${i}`] = rgbString(fill);
    vars[`gitBranchLabel${i}`] = label;
    vars[`gitInv${i}`] = label;
  }
  return vars;
}

export function hasRemoteMermaidImage(source: string): boolean {
  return /\bimg\s*:\s*["']?https?:\/\//i.test(source);
}

function stripUnsafeDirectives(source: string): string {
  // Neutralize directives attempting to override themeCSS/themeVariables/fonts.
  return source
    .replace(/%%\{[\s\S]*?\}%%/g, (block) =>
      /themeCSS|themeVariables|fontFamily|altFontFamily/i.test(block) ? "" : block,
    );
}

function normalizeRenderedSvg(rawSvg: string): MermaidDrawResult {
  const parser = new DOMParser();
  const doc = parser.parseFromString(rawSvg, "image/svg+xml");
  const svg = doc.documentElement;
  if (!svg || svg.nodeName.toLowerCase() !== "svg") {
    throw new Error("Invalid Mermaid SVG output");
  }
  if (!svg.getAttribute("xmlns")) {
    svg.setAttribute("xmlns", "http://www.w3.org/2000/svg");
  }
  const viewBox = svg.getAttribute("viewBox")?.trim().split(/[\s,]+/).map(Number);
  let width = 0;
  let height = 0;
  if (viewBox && viewBox.length === 4 && viewBox[2] > 0 && viewBox[3] > 0) {
    width = Math.ceil(viewBox[2]);
    height = Math.ceil(viewBox[3]);
    svg.setAttribute("width", String(width));
    svg.setAttribute("height", String(height));
  } else {
    width = Math.ceil(parseFloat(svg.getAttribute("width") || "0")) || 600;
    height = Math.ceil(parseFloat(svg.getAttribute("height") || "0")) || 400;
  }
  return {
    svg: new XMLSerializer().serializeToString(svg),
    width,
    height,
  };
}

/**
 * Draws one Mermaid diagram into a standalone SVG string suitable for an <img>.
 * Calls are serialized because Mermaid stores global configuration state.
 *
 * Security note: while Mermaid draws, it briefly adds a measurement element to
 * the main page. Keeping `securityLevel: "strict"`, `htmlLabels: false`, the
 * extended `secure` key list, and the page CSP protects that step and must not
 * be loosened.
 */
export function drawMermaid(source: string): Promise<MermaidDrawResult> {
  if (!source.trim()) {
    return Promise.reject(new Error("Empty Mermaid diagram"));
  }
  if (source.length > MERMAID_MAX_CHARS) {
    return Promise.reject(new Error("This diagram is too large to draw."));
  }
  if (hasRemoteMermaidImage(source)) {
    return Promise.reject(new Error("This diagram uses a picture from the internet."));
  }
  const sanitizedSource = stripUnsafeDirectives(source);

  const task = drawQueue.then(async () => {
    const mermaid = await loadMermaid().catch((err) => {
      mermaidLoad = null;
      throw err;
    });
    const styles =
      typeof window !== "undefined" && typeof getComputedStyle === "function"
        ? getComputedStyle(document.documentElement)
        : undefined;
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: "strict",
      suppressErrorRendering: true,
      theme: "base",
      htmlLabels: false,
      secure: DEFAULT_SECURE_KEYS,
      themeVariables: buildMermaidThemeVariables(styles),
      flowchart: {
        htmlLabels: false,
      },
    });
    const id = `manifold-mermaid-${++renderSeq}`;
    const { svg } = await mermaid.render(id, sanitizedSource);
    return normalizeRenderedSvg(svg);
  });

  drawQueue = task.then(
    () => undefined,
    () => undefined,
  );
  return task;
}

export function extractMermaidTitle(source: string): string {
  const match = source.match(/^\s*accTitle\s*:\s*(.+)$/m);
  return match?.[1]?.trim() || "Diagram";
}
