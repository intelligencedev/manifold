import { afterEach, describe, expect, it, vi } from "vitest";
import {
  desktopNotificationState,
  desktopNotificationsEnabled,
  disableDesktopNotifications,
  enableDesktopNotifications,
  nativeDesktopNotificationsBinding,
  notifyDesktopRunCompleted,
  setDesktopNotificationsEnabled,
  type DesktopNotificationsBinding,
} from "@/lib/desktopNotifications";

function binding(
  overrides: Partial<DesktopNotificationsBinding> = {},
): DesktopNotificationsBinding {
  return {
    AuthorizationStatus: vi.fn().mockResolvedValue("not-authorized"),
    RequestAuthorization: vi.fn().mockResolvedValue(true),
    SendRunCompleted: vi.fn().mockResolvedValue(true),
    ...overrides,
  };
}

function candidate(notifications: DesktopNotificationsBinding) {
  return { go: { desktop: { DesktopNotifications: notifications } } };
}

afterEach(() => {
  window.localStorage.clear();
  document.documentElement.removeAttribute("data-host");
  vi.restoreAllMocks();
});

describe("desktop notifications", () => {
  it("discovers only the narrow desktop binding", () => {
    const notifications = binding();
    expect(nativeDesktopNotificationsBinding(candidate(notifications))).toBe(
      notifications,
    );
    expect(nativeDesktopNotificationsBinding({})).toBeUndefined();
  });

  it("persists the explicit local preference", () => {
    expect(desktopNotificationsEnabled()).toBe(false);
    setDesktopNotificationsEnabled(true);
    expect(desktopNotificationsEnabled()).toBe(true);
    disableDesktopNotifications();
    expect(desktopNotificationsEnabled()).toBe(false);
  });

  it("checks status without requesting authorization", async () => {
    const notifications = binding({
      AuthorizationStatus: vi.fn().mockResolvedValue("authorized"),
    });
    setDesktopNotificationsEnabled(true);

    await expect(
      desktopNotificationState({
        host: "desktop",
        candidate: candidate(notifications),
      }),
    ).resolves.toBe("enabled");
    expect(notifications.RequestAuthorization).not.toHaveBeenCalled();

    setDesktopNotificationsEnabled(false);
    await expect(
      desktopNotificationState({
        host: "desktop",
        candidate: candidate(notifications),
      }),
    ).resolves.toBe("off");
  });

  it("requests permission only when explicitly enabled", async () => {
    const notifications = binding();
    await expect(
      enableDesktopNotifications({
        host: "desktop",
        candidate: candidate(notifications),
      }),
    ).resolves.toBe("enabled");
    expect(notifications.RequestAuthorization).toHaveBeenCalledOnce();
    expect(desktopNotificationsEnabled()).toBe(true);

    notifications.RequestAuthorization = vi.fn().mockResolvedValue(false);
    await expect(
      enableDesktopNotifications({
        host: "desktop",
        candidate: candidate(notifications),
      }),
    ).resolves.toBe("denied");
    expect(desktopNotificationsEnabled()).toBe(false);
  });

  it("notifies only after a completed run is in the background", async () => {
    const notifications = binding();
    setDesktopNotificationsEnabled(true);
    const backgroundDocument = {
      visibilityState: "hidden" as DocumentVisibilityState,
      hasFocus: () => false,
    };

    await expect(
      notifyDesktopRunCompleted(
        {
          sessionID: "session-one",
          sessionName: "Architecture review",
          body: "The review is complete.",
        },
        {
          host: "desktop",
          candidate: candidate(notifications),
          document: backgroundDocument,
        },
      ),
    ).resolves.toBe(true);
    expect(notifications.SendRunCompleted).toHaveBeenCalledWith(
      "session-one",
      "Architecture review",
      "The review is complete.",
    );

    await expect(
      notifyDesktopRunCompleted(
        { sessionID: "session-two" },
        {
          host: "desktop",
          candidate: candidate(notifications),
          document: {
            visibilityState: "visible",
            hasFocus: () => true,
          },
        },
      ),
    ).resolves.toBe(false);
    expect(notifications.SendRunCompleted).toHaveBeenCalledTimes(1);
  });

  it("does nothing in the web host or when the preference is off", async () => {
    const notifications = binding();
    const backgroundDocument = {
      visibilityState: "hidden" as DocumentVisibilityState,
      hasFocus: () => false,
    };

    await expect(
      notifyDesktopRunCompleted(
        { sessionID: "session-one" },
        {
          host: "web",
          candidate: candidate(notifications),
          document: backgroundDocument,
        },
      ),
    ).resolves.toBe(false);
    await expect(
      notifyDesktopRunCompleted(
        { sessionID: "session-one" },
        {
          host: "desktop",
          candidate: candidate(notifications),
          document: backgroundDocument,
        },
      ),
    ).resolves.toBe(false);
    expect(notifications.SendRunCompleted).not.toHaveBeenCalled();
  });
});
