export const desktopNotificationsStorageKey =
  "manifold.desktop.notifications.enabled";

export type NativeNotificationAuthorization =
  | "unavailable"
  | "authorized"
  | "not-authorized";

export type DesktopNotificationState =
  | "unavailable"
  | "off"
  | "enabled"
  | "denied";

export interface DesktopNotificationsBinding {
  AuthorizationStatus(): Promise<NativeNotificationAuthorization>;
  RequestAuthorization(): Promise<boolean>;
  SendRunCompleted(
    sessionID: string,
    sessionName: string,
    body: string,
  ): Promise<boolean>;
  SendApprovalRequested?(
    sessionID: string,
    sessionName: string,
    command: string,
  ): Promise<boolean>;
}

interface DesktopNotificationsWindow {
  go?: {
    desktop?: {
      DesktopNotifications?: DesktopNotificationsBinding;
    };
  };
}

interface DesktopNotificationOptions {
  host?: "web" | "desktop";
  candidate?: DesktopNotificationsWindow;
  storage?: Pick<Storage, "getItem" | "setItem" | "removeItem">;
  document?: Pick<Document, "visibilityState" | "hasFocus">;
}

interface CompletedRunNotification {
  sessionID: string;
  sessionName?: string;
  body?: string;
}

interface ApprovalRequestNotification {
  sessionID: string;
  sessionName?: string;
  command?: string;
  /** True when the user is looking at some other session. */
  sessionInactive?: boolean;
}

function currentHost(): "web" | "desktop" {
  return typeof document !== "undefined" &&
    document.documentElement.dataset.host === "desktop"
    ? "desktop"
    : "web";
}

function storageFor(
  storage?: Pick<Storage, "getItem" | "setItem" | "removeItem">,
) {
  return storage ?? window.localStorage;
}

export function nativeDesktopNotificationsBinding(
  candidate: DesktopNotificationsWindow = window as DesktopNotificationsWindow,
): DesktopNotificationsBinding | undefined {
  return candidate.go?.desktop?.DesktopNotifications;
}

export function desktopNotificationsEnabled(
  storage?: Pick<Storage, "getItem">,
): boolean {
  return (
    (storage ?? window.localStorage).getItem(desktopNotificationsStorageKey) ===
    "true"
  );
}

export function setDesktopNotificationsEnabled(
  enabled: boolean,
  storage?: Pick<Storage, "setItem" | "removeItem">,
) {
  const target = storage ?? window.localStorage;
  if (enabled) {
    target.setItem(desktopNotificationsStorageKey, "true");
  } else {
    target.removeItem(desktopNotificationsStorageKey);
  }
}

export async function desktopNotificationState(
  options: DesktopNotificationOptions = {},
): Promise<DesktopNotificationState> {
  const host = options.host ?? currentHost();
  const binding = nativeDesktopNotificationsBinding(options.candidate);
  if (host !== "desktop" || !binding) return "unavailable";

  const authorization = await binding.AuthorizationStatus();
  if (authorization === "unavailable") return "unavailable";
  if (!desktopNotificationsEnabled(storageFor(options.storage))) return "off";
  return authorization === "authorized" ? "enabled" : "denied";
}

export async function enableDesktopNotifications(
  options: DesktopNotificationOptions = {},
): Promise<DesktopNotificationState> {
  const host = options.host ?? currentHost();
  const binding = nativeDesktopNotificationsBinding(options.candidate);
  if (host !== "desktop" || !binding) return "unavailable";

  const granted = await binding.RequestAuthorization();
  setDesktopNotificationsEnabled(granted, storageFor(options.storage));
  return granted ? "enabled" : "denied";
}

export function disableDesktopNotifications(
  options: Pick<DesktopNotificationOptions, "storage"> = {},
) {
  setDesktopNotificationsEnabled(false, storageFor(options.storage));
}

export function desktopWindowIsBackgrounded(
  targetDocument: Pick<Document, "visibilityState" | "hasFocus"> = document,
): boolean {
  return (
    targetDocument.visibilityState !== "visible" || !targetDocument.hasFocus()
  );
}

/**
 * Notifies that a command is blocked awaiting approval. Unlike a completed run
 * this also fires while the window is focused if the request belongs to a
 * session the user is not currently looking at -- an unanswered approval stalls
 * that run indefinitely, and a session badge alone is easy to miss.
 */
export async function notifyDesktopApprovalRequested(
  request: ApprovalRequestNotification,
  options: DesktopNotificationOptions = {},
): Promise<boolean> {
  const host = options.host ?? currentHost();
  const binding = nativeDesktopNotificationsBinding(options.candidate);
  if (
    host !== "desktop" ||
    !binding?.SendApprovalRequested ||
    !desktopNotificationsEnabled(storageFor(options.storage))
  ) {
    return false;
  }
  const targetDocument = options.document ?? document;
  if (
    !desktopWindowIsBackgrounded(targetDocument) &&
    !request.sessionInactive
  ) {
    return false;
  }

  try {
    return await binding.SendApprovalRequested(
      request.sessionID,
      (request.sessionName?.trim() || "Chat").slice(0, 200),
      (
        request.command?.trim() || "A command is waiting for your approval."
      ).slice(0, 2000),
    );
  } catch (error) {
    console.warn("desktop approval notification failed", error);
    return false;
  }
}

export async function notifyDesktopRunCompleted(
  run: CompletedRunNotification,
  options: DesktopNotificationOptions = {},
): Promise<boolean> {
  const host = options.host ?? currentHost();
  const binding = nativeDesktopNotificationsBinding(options.candidate);
  if (
    host !== "desktop" ||
    !binding ||
    !desktopNotificationsEnabled(storageFor(options.storage))
  ) {
    return false;
  }
  const targetDocument = options.document ?? document;
  if (!desktopWindowIsBackgrounded(targetDocument)) return false;

  try {
    return await binding.SendRunCompleted(
      run.sessionID,
      (run.sessionName?.trim() || "Chat").slice(0, 200),
      (run.body?.trim() || "Your Manifold response is ready.").slice(0, 2000),
    );
  } catch (error) {
    console.warn("desktop completion notification failed", error);
    return false;
  }
}
