export const desktopDeepLinkEvent = "manifold:deep-link" as const;

export interface DesktopDeepLinkRuntime {
  EventsOn(
    eventName: string,
    callback: (...data: unknown[]) => void,
  ): () => void;
}

interface DesktopNavigationBinding {
  FrontendReady(): Promise<string>;
}

interface DesktopNavigationWindow {
  go?: {
    desktop?: {
      DesktopNavigation?: DesktopNavigationBinding;
    };
  };
}

interface DesktopDeepLinkOptions {
  host: "web" | "desktop";
  runtime?: DesktopDeepLinkRuntime;
  candidate?: DesktopNavigationWindow;
  navigate(route: string): void;
}

function isInternalRoute(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.startsWith("/") &&
    !value.startsWith("//")
  );
}

export function nativeDesktopNavigationBinding(
  candidate: DesktopNavigationWindow = window as DesktopNavigationWindow,
): DesktopNavigationBinding | undefined {
  return candidate.go?.desktop?.DesktopNavigation;
}

export async function connectDesktopDeepLinks(
  options: DesktopDeepLinkOptions,
): Promise<() => void> {
  const binding = nativeDesktopNavigationBinding(options.candidate);
  if (options.host !== "desktop" || !options.runtime || !binding) {
    return () => {};
  }

  const disconnect = options.runtime.EventsOn(desktopDeepLinkEvent, (route) => {
    if (isInternalRoute(route)) options.navigate(route);
  });
  const pendingRoute = await binding.FrontendReady();
  if (isInternalRoute(pendingRoute)) options.navigate(pendingRoute);
  return disconnect;
}
