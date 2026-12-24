import { ArtifactExports, isDesktop } from "@/lib/native";

export interface SaveTextFileOptions {
  filename: string;
  content: string;
  mimeType: string;
}

export type SaveTextFileResult = "saved" | "cancelled";

const ALLOWED_EXT_RE = /\.(html|svg|mmd)$/i;

export function sanitizeArtifactFilename(raw: string): string {
  const base = raw.trim().replace(/^.*[\\/]/, "");
  const extMatch = base.match(ALLOWED_EXT_RE);
  const ext = extMatch ? extMatch[0].toLowerCase() : ".html";
  const rawStem = extMatch ? base.slice(0, -extMatch[0].length) : base;
  const cleanStem =
    rawStem
      .replace(/[^a-zA-Z0-9._-]+/g, "-")
      .replace(/\.{2,}/g, ".")
      .replace(/^[^a-zA-Z0-9]+|[-._]+$/g, "")
      .slice(0, 120) || "artifact";
  return `${cleanStem}${ext}`;
}

export async function saveTextFile({
  filename,
  content,
  mimeType,
}: SaveTextFileOptions): Promise<SaveTextFileResult> {
  const safeName = sanitizeArtifactFilename(filename);

  if (isDesktop()) {
    const saved = await ArtifactExports.Save(safeName, content);
    return saved ? "saved" : "cancelled";
  }

  const blob = new Blob([content], { type: mimeType });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = safeName;
  anchor.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
  return "saved";
}
