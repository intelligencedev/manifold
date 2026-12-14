import { isDesktop, onNativeEvent } from "@/lib/native";

export const desktopMCPOAuthCompletedEvent =
  "manifold:mcp-oauth-completed" as const;

export function connectDesktopMCPOAuth(
  complete: (serverID?: number) => void,
): () => void {
  if (!isDesktop()) return () => {};

  return onNativeEvent(desktopMCPOAuthCompletedEvent, (serverID) => {
    complete(
      typeof serverID === "number" && Number.isSafeInteger(serverID)
        ? serverID
        : undefined,
    );
  });
}
