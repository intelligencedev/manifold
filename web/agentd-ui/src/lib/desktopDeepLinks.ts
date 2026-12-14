import { DesktopNavigation, isDesktop, onNativeEvent } from "@/lib/native";

export const desktopDeepLinkEvent = "manifold:deep-link" as const;

function isInternalRoute(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.startsWith("/") &&
    !value.startsWith("//")
  );
}

/** Follows native links, starting with one that arrived before the UI did. */
export async function connectDesktopDeepLinks(
  navigate: (route: string) => void,
): Promise<() => void> {
  if (!isDesktop()) return () => {};

  const disconnect = onNativeEvent(desktopDeepLinkEvent, (route) => {
    if (isInternalRoute(route)) navigate(route);
  });
  const pendingRoute = await DesktopNavigation.FrontendReady();
  if (isInternalRoute(pendingRoute)) navigate(pendingRoute);
  return disconnect;
}
