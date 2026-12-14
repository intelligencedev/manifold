import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  desktopNotificationState,
  desktopNotificationsEnabled,
  disableDesktopNotifications,
  enableDesktopNotifications,
  notifyDesktopRunCompleted,
  setDesktopNotificationsEnabled,
  notifyDesktopApprovalRequested,
} from "@/lib/desktopNotifications";
import { DesktopNotifications, resetNative } from "./support/native";

const background = {
  visibilityState: "hidden" as DocumentVisibilityState,
  hasFocus: () => false,
};
const foreground = {
  visibilityState: "visible" as DocumentVisibilityState,
  hasFocus: () => true,
};

beforeEach(() => {
  resetNative("desktop");
  DesktopNotifications.AuthorizationStatus.mockResolvedValue("not-authorized");
  DesktopNotifications.RequestAuthorization.mockResolvedValue(true);
  DesktopNotifications.SendRunCompleted.mockResolvedValue(true);
  DesktopNotifications.SendApprovalRequested.mockResolvedValue(true);
});

afterEach(() => window.localStorage.clear());

describe("desktop notifications", () => {
  it("persists the explicit local preference", () => {
    expect(desktopNotificationsEnabled()).toBe(false);
    setDesktopNotificationsEnabled(true);
    expect(desktopNotificationsEnabled()).toBe(true);
    disableDesktopNotifications();
    expect(desktopNotificationsEnabled()).toBe(false);
  });

  it("checks status without requesting authorization", async () => {
    DesktopNotifications.AuthorizationStatus.mockResolvedValue("authorized");
    setDesktopNotificationsEnabled(true);
    await expect(desktopNotificationState()).resolves.toBe("enabled");

    setDesktopNotificationsEnabled(false);
    await expect(desktopNotificationState()).resolves.toBe("off");
    expect(DesktopNotifications.RequestAuthorization).not.toHaveBeenCalled();
  });

  it("requests permission only when explicitly enabled", async () => {
    await expect(enableDesktopNotifications()).resolves.toBe("enabled");
    expect(DesktopNotifications.RequestAuthorization).toHaveBeenCalledOnce();
    expect(desktopNotificationsEnabled()).toBe(true);

    DesktopNotifications.RequestAuthorization.mockResolvedValue(false);
    await expect(enableDesktopNotifications()).resolves.toBe("denied");
    expect(desktopNotificationsEnabled()).toBe(false);
  });

  it("notifies only after a completed run is in the background", async () => {
    setDesktopNotificationsEnabled(true);

    await expect(
      notifyDesktopRunCompleted(
        {
          sessionID: "session-one",
          sessionName: "Architecture review",
          body: "The review is complete.",
        },
        { document: background },
      ),
    ).resolves.toBe(true);
    expect(DesktopNotifications.SendRunCompleted).toHaveBeenCalledWith(
      "session-one",
      "Architecture review",
      "The review is complete.",
    );

    await expect(
      notifyDesktopRunCompleted(
        { sessionID: "session-two" },
        { document: foreground },
      ),
    ).resolves.toBe(false);
    expect(DesktopNotifications.SendRunCompleted).toHaveBeenCalledOnce();
  });

  it("announces an approval for a session the user is not looking at", async () => {
    setDesktopNotificationsEnabled(true);
    const request = { sessionID: "session-one", command: "make test" };

    await expect(
      notifyDesktopApprovalRequested(request, { document: foreground }),
    ).resolves.toBe(false);
    await expect(
      notifyDesktopApprovalRequested(
        { ...request, sessionInactive: true },
        { document: foreground },
      ),
    ).resolves.toBe(true);
    expect(
      DesktopNotifications.SendApprovalRequested,
    ).toHaveBeenCalledExactlyOnceWith("session-one", "Chat", "make test");
  });

  it("does nothing in the web host or when the preference is off", async () => {
    const send = () =>
      notifyDesktopRunCompleted(
        { sessionID: "session-one" },
        { document: background },
      );
    await expect(send()).resolves.toBe(false);

    setDesktopNotificationsEnabled(true);
    document.documentElement.dataset.host = "web";
    await expect(send()).resolves.toBe(false);
    await expect(desktopNotificationState()).resolves.toBe("unavailable");
    expect(DesktopNotifications.SendRunCompleted).not.toHaveBeenCalled();
  });
});
