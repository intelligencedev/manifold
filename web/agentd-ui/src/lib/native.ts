// The desktop window's native side. Nothing else in the UI may import the
// Wails runtime or the generated bindings, so this is also the only module the
// tests replace (see tests/support/native.ts).
import {
  Application,
  Browser as SystemBrowser,
  Clipboard,
  Events,
} from "@wailsio/runtime";

export { ChatTerminals } from "@/bindings/manifold/internal/agentd";
export type { Info as TerminalInfo } from "@/bindings/manifold/internal/chatterminal";
export {
  ArtifactExports,
  Backups,
  Browser,
  CameraPermissions,
  ChatAttachments,
  ComputerUse,
  DesktopNavigation,
  DesktopNotifications,
  Diagnostics,
  FlowTemplates,
  MCPPrograms,
  MicrophonePermissions,
  PlaygroundExports,
  ProjectMounts,
  Relaunch,
  StorageCheck,
  Streams,
} from "@/bindings/manifold/internal/desktop";
export type { HistoryStatus } from "@/bindings/manifold/internal/observability";
export type { MountedProject } from "@/bindings/manifold/internal/desktop";

/** Whether the page was served to the desktop window rather than a browser. */
export function isDesktop(): boolean {
  return (
    typeof document !== "undefined" &&
    document.documentElement.dataset.host === "desktop"
  );
}

/** Calls handler with each event's payload until the result is called. */
export function onNativeEvent(
  name: string,
  handler: (data: unknown) => void,
): () => void {
  return Events.On(name, (event) => handler(event.data));
}

/** Opens a URL in the default browser or mail app. */
export function openURL(url: string): Promise<void> {
  return SystemBrowser.OpenURL(url);
}

export function setClipboardText(text: string): Promise<void> {
  return Clipboard.SetText(text);
}

export function confirmWindowHide(ticket: string) {
  return Events.Emit("manifold:hide-ready", ticket);
}

export function quitManifold() {
  return Application.Quit();
}
