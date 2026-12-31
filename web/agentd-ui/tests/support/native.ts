// Stands in for @/lib/native in every test (see setupTests.ts).
import { vi } from "vitest";

type Handler = (data: unknown) => void;

const handlers = new Map<string, Set<Handler>>();

export function isDesktop(): boolean {
  return document.documentElement.dataset.host === "desktop";
}

export const onNativeEvent = vi.fn((name: string, handler: Handler) => {
  const registered = handlers.get(name) ?? new Set<Handler>();
  registered.add(handler);
  handlers.set(name, registered);
  return () => {
    registered.delete(handler);
  };
});

export const confirmWindowHide = vi.fn().mockResolvedValue(false);
export const quitManifold = vi.fn();
export const openURL = vi.fn();
export const setClipboardText = vi.fn();

export const Browser = {
  ChromeExtensionVersion: vi.fn(),
  InstallChromeExtension: vi.fn(),
  OpenExternalURL: vi.fn(),
};
export const ChatAttachments = { SelectChatAttachments: vi.fn() };
export const ChatTerminals = {
  Open: vi.fn(),
  Read: vi.fn(),
  Write: vi.fn(),
  Resize: vi.fn(),
  End: vi.fn(),
};
export const DesktopNavigation = { FrontendReady: vi.fn() };
export const DesktopNotifications = {
  AuthorizationStatus: vi.fn(),
  RequestAuthorization: vi.fn(),
  SendRunCompleted: vi.fn(),
  SendApprovalRequested: vi.fn(),
};
export const CameraPermissions = { RequestAccess: vi.fn() };
export const MicrophonePermissions = { RequestAccess: vi.fn() };
export const MCPPrograms = { Choose: vi.fn() };
export const FlowTemplates = { Import: vi.fn(), Export: vi.fn() };
export const ArtifactExports = { Save: vi.fn() };
export const PlaygroundExports = { Save: vi.fn() };
export const ProjectMounts = {
  SelectAndMountProject: vi.fn(),
  UnmountProject: vi.fn(),
};
export const Diagnostics = {
  RevealLog: vi.fn(),
  History: vi.fn(),
  Preview: vi.fn(),
  Save: vi.fn(),
};
export const Backups = {
  Status: vi.fn(),
  Backup: vi.fn(),
  Restore: vi.fn(),
  Rollback: vi.fn(),
  ChooseWorkspace: vi.fn(),
};
export const Relaunch = { Available: vi.fn(), Restart: vi.fn() };
export const StorageCheck = {
  CheckProfile: vi.fn(),
  CheckCopy: vi.fn(),
  SaveReport: vi.fn(),
};
export const Streams = { GetConfig: vi.fn() };

/** Delivers an event as the native side would. */
export function emitNative(name: string, data: unknown = null) {
  handlers.get(name)?.forEach((handler) => handler(data));
}

/** How many handlers are still attached to an event. */
export function nativeListeners(name: string): number {
  return handlers.get(name)?.size ?? 0;
}

/** Selects the host and forgets every call, result and listener. */
export function resetNative(host: "web" | "desktop") {
  document.documentElement.dataset.host = host;
  handlers.clear();
  const services = [
    { openURL, setClipboardText },
    ArtifactExports,
    Browser,
    ChatAttachments,
    ChatTerminals,
    DesktopNavigation,
    DesktopNotifications,
    CameraPermissions,
    MicrophonePermissions,
    ProjectMounts,
    Diagnostics,
    Backups,
    Relaunch,
    StorageCheck,
    Streams,
  ];
  services
    .flatMap((service) => Object.values(service))
    .forEach((method) => method.mockReset().mockResolvedValue(undefined));
  onNativeEvent.mockClear();
}

export const ComputerUse = {
  GetSettings: vi.fn(),
  SaveSettings: vi.fn(),
  Status: vi.fn().mockResolvedValue({ Enabled: false }),
  Start: vi.fn(),
  StartDesktop: vi.fn(),
  Decide: vi.fn(),
  Resolve: vi.fn(),
  Stop: vi.fn(),
};
