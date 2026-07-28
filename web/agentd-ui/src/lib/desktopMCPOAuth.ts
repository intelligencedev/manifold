import {
  openDesktopExternalURL,
  type DesktopExternalLinkRuntime,
} from "@/lib/desktopExternalLinks";

export const desktopMCPOAuthCompletedEvent =
  "manifold:mcp-oauth-completed" as const;

export interface DesktopMCPOAuthRuntime extends DesktopExternalLinkRuntime {
  EventsOn(
    eventName: string,
    callback: (...data: unknown[]) => void,
  ): () => void;
}

interface DesktopMCPOAuthOptions {
  host: "web" | "desktop";
  runtime?: DesktopMCPOAuthRuntime;
  complete(serverID?: number): void;
}

export function openDesktopMCPOAuthURL(
  url: string,
  options: Pick<DesktopMCPOAuthOptions, "host" | "runtime">,
): boolean {
  return openDesktopExternalURL(url, options);
}

export function connectDesktopMCPOAuth(
  options: DesktopMCPOAuthOptions,
): () => void {
  if (options.host !== "desktop" || !options.runtime) return () => {};

  return options.runtime.EventsOn(desktopMCPOAuthCompletedEvent, (serverID) => {
    options.complete(
      typeof serverID === "number" && Number.isSafeInteger(serverID)
        ? serverID
        : undefined,
    );
  });
}
