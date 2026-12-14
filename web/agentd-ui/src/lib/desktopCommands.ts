import { isDesktop, onNativeEvent } from "@/lib/native";

export const desktopCommandEvents = {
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
