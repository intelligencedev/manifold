import { isDesktop, setClipboardText } from "@/lib/native";

interface ClipboardWriter {
  writeText(text: string): Promise<void>;
}

interface DesktopClipboardOptions {
  clipboard?: ClipboardWriter;
  document?: Document;
}

function legacyCopy(text: string, targetDocument: Document): boolean {
  const textarea = targetDocument.createElement("textarea");
  textarea.value = text;
  textarea.setAttribute("readonly", "");
  textarea.style.position = "fixed";
  textarea.style.left = "-9999px";
  textarea.style.top = "0";
  targetDocument.body.appendChild(textarea);
  textarea.select();
  textarea.setSelectionRange(0, textarea.value.length);
  try {
    return targetDocument.execCommand("copy");
  } finally {
    textarea.remove();
  }
}

export async function writeClipboardText(
  text: string,
  options: DesktopClipboardOptions = {},
): Promise<boolean> {
  if (!text) return false;
  if (isDesktop()) {
    await setClipboardText(text);
    return true;
  }

  const clipboard = options.clipboard ?? navigator.clipboard;
  if (clipboard?.writeText) {
    try {
      await clipboard.writeText(text);
      return true;
    } catch {
      // Older browser deployments may still require the selection fallback.
    }
  }
  const targetDocument = options.document ?? document;
  return legacyCopy(text, targetDocument);
}
