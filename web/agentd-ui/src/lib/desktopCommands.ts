export const desktopCommandEvents = {
  navigate: "manifold:navigate",
  toggleSidebar: "manifold:toggle-sidebar",
  commandPalette: "manifold:command-palette",
} as const;

export interface DesktopCommandRuntime {
  EventsOn(
    eventName: string,
    callback: (...data: unknown[]) => void,
  ): () => void;
}

interface DesktopCommandOptions {
  host: "web" | "desktop";
  runtime?: DesktopCommandRuntime;
  navigate(path: string): void;
  toggleSidebar(): void;
  openCommandPalette(): void;
}

export function connectDesktopCommands(
  options: DesktopCommandOptions,
): () => void {
  if (options.host !== "desktop" || !options.runtime) return () => {};

  const disconnectors = [
    options.runtime.EventsOn(desktopCommandEvents.navigate, (path) => {
      if (typeof path === "string" && path.startsWith("/")) {
        options.navigate(path);
      }
    }),
    options.runtime.EventsOn(desktopCommandEvents.toggleSidebar, () => {
      options.toggleSidebar();
    }),
    options.runtime.EventsOn(desktopCommandEvents.commandPalette, () => {
      options.openCommandPalette();
    }),
  ];

  return () => {
    disconnectors.forEach((disconnect) => disconnect());
  };
}
