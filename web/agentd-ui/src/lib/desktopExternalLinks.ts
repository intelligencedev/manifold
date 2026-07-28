export interface DesktopExternalLinkRuntime {
  BrowserOpenURL(url: string): void;
}

interface DesktopExternalURLOptions {
  host: "web" | "desktop";
  runtime?: DesktopExternalLinkRuntime;
  currentURL?: string;
}

interface DesktopExternalLinkOptions extends DesktopExternalURLOptions {
  document?: Document;
}

const externalProtocols = new Set(["http:", "https:", "mailto:"]);

function parseExternalURL(url: string, currentURL: string): URL | undefined {
  try {
    const parsed = new URL(url, currentURL);
    return externalProtocols.has(parsed.protocol) ? parsed : undefined;
  } catch {
    return undefined;
  }
}

export function openDesktopExternalURL(
  url: string,
  options: DesktopExternalURLOptions,
): boolean {
  if (options.host !== "desktop" || !options.runtime) return false;
  const currentURL = options.currentURL ?? window.location.href;
  const parsed = parseExternalURL(url, currentURL);
  if (!parsed) return false;

  try {
    options.runtime.BrowserOpenURL(parsed.href);
    return true;
  } catch {
    return false;
  }
}

export function connectDesktopExternalLinks(
  options: DesktopExternalLinkOptions,
): () => void {
  if (options.host !== "desktop" || !options.runtime) return () => {};
  const targetDocument = options.document ?? document;
  const currentURL = options.currentURL ?? targetDocument.location.href;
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

    if (
      openDesktopExternalURL(parsed.href, {
        host: options.host,
        runtime: options.runtime,
        currentURL,
      })
    ) {
      event.preventDefault();
    }
  };

  targetDocument.addEventListener("click", handleClick);
  return () => targetDocument.removeEventListener("click", handleClick);
}
