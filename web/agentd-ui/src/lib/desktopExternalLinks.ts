import { isDesktop, openURL } from "@/lib/native";

const externalProtocols = new Set(["http:", "https:", "mailto:"]);

function parseExternalURL(url: string, currentURL: string): URL | undefined {
  try {
    const parsed = new URL(url, currentURL);
    return externalProtocols.has(parsed.protocol) ? parsed : undefined;
  } catch {
    return undefined;
  }
}

/**
 * Opens a web or mail URL outside the desktop window. Resolves to false when
 * the page is in a browser or the URL is of another kind.
 */
export async function openDesktopExternalURL(
  url: string,
  currentURL = window.location.href,
): Promise<boolean> {
  if (!isDesktop()) return false;
  const parsed = parseExternalURL(url, currentURL);
  if (!parsed) return false;
  await openURL(parsed.href);
  return true;
}

export function connectDesktopExternalLinks(
  currentURL = window.location.href,
): () => void {
  if (!isDesktop()) return () => {};
  const currentOrigin = new URL(currentURL).origin;

  const handleClick = (event: MouseEvent) => {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    ) {
      return;
    }

    const target = event.target as Element | null;
    const anchor = target?.closest?.("a[href]") as HTMLAnchorElement | null;
    if (!anchor || anchor.hasAttribute("download")) return;
    const parsed = parseExternalURL(
      anchor.getAttribute("href") ?? "",
      currentURL,
    );
    if (!parsed || parsed.origin === currentOrigin) return;

    event.preventDefault();
    openURL(parsed.href).catch((error: unknown) => {
      console.warn("opening an external link failed", error);
    });
  };

  document.addEventListener("click", handleClick);
  return () => document.removeEventListener("click", handleClick);
}
