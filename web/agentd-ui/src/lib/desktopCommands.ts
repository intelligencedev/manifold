import { confirmWindowHide, isDesktop, onNativeEvent } from "@/lib/native";

export const desktopCommandEvents = {
  visibility: "manifold:window-visible",
  navigate: "manifold:navigate",
  toggleSidebar: "manifold:toggle-sidebar",
  commandPalette: "manifold:command-palette",
} as const;

interface DesktopCommandOptions {
  navigate(path: string): void;
  toggleSidebar(): void;
  openCommandPalette(): void;
}

export function connectDesktopCommands(
  options: DesktopCommandOptions,
): () => void {
  if (!isDesktop()) return () => {};

  const disconnectors = [
    onNativeEvent(desktopCommandEvents.visibility, (ticket) => {
      if (typeof ticket !== "string" || !ticket) return;
      // Capture owners stop their tracks synchronously in this dispatch.
      // A failed reply leaves the window visible and the host reports it.
      queueMicrotask(
        () => void confirmWindowHide(ticket).catch(() => undefined),
      );
    }),
    onNativeEvent(desktopCommandEvents.navigate, (path) => {
      if (typeof path === "string" && path.startsWith("/")) {
        options.navigate(path);
      }
    }),
    onNativeEvent(desktopCommandEvents.toggleSidebar, () => {
      options.toggleSidebar();
    }),
    onNativeEvent(desktopCommandEvents.commandPalette, () => {
      options.openCommandPalette();
    }),
  ];

  return () => {
    disconnectors.forEach((disconnect) => disconnect());
  };
}
