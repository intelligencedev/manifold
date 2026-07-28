export interface DesktopClipboardRuntime {
  ClipboardSetText(text: string): Promise<boolean>;
}

interface ClipboardWriter {
  writeText(text: string): Promise<void>;
}

interface DesktopClipboardOptions {
  host?: "web" | "desktop";
  runtime?: DesktopClipboardRuntime;
  clipboard?: ClipboardWriter;
  document?: Document;
}

function currentHost(): "web" | "desktop" {
  return typeof document !== "undefined" &&
    document.documentElement.dataset.host === "desktop"
    ? "desktop"
    : "web";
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
  const host = options.host ?? currentHost();
  if (host === "desktop") {
    const runtime =
      options.runtime ??
      (window as Window & { runtime?: DesktopClipboardRuntime }).runtime;
    if (!runtime?.ClipboardSetText) return false;
    return runtime.ClipboardSetText(text);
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
