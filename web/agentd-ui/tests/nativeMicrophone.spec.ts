import { afterEach, describe, expect, it, vi } from "vitest";

import {
  nativeMicrophonePermissionsBinding,
  openAuthorizedMicrophoneStream,
  requestNativeMicrophoneAccess,
} from "@/lib/nativeMicrophone";

describe("native microphone permissions", () => {
  afterEach(() => {
    delete document.documentElement.dataset.host;
  });

  it("leaves permission handling to the browser in the web host", async () => {
    document.documentElement.dataset.host = "web";
    const binding = { RequestAccess: vi.fn() };
    const candidate = {
      go: { desktop: { MicrophonePermissions: binding } },
    };

    expect(nativeMicrophonePermissionsBinding(candidate)).toBeUndefined();
    await expect(requestNativeMicrophoneAccess(candidate)).resolves.toBe(true);
    expect(binding.RequestAccess).not.toHaveBeenCalled();
  });

  it("uses the operating-system preflight in the desktop host", async () => {
    document.documentElement.dataset.host = "desktop";
    const binding = { RequestAccess: vi.fn().mockResolvedValue(true) };
    const candidate = {
      go: { desktop: { MicrophonePermissions: binding } },
    };

    await expect(requestNativeMicrophoneAccess(candidate)).resolves.toBe(true);
    expect(binding.RequestAccess).toHaveBeenCalledOnce();
  });

  it("fails closed when the desktop bridge is unavailable", async () => {
    document.documentElement.dataset.host = "desktop";

    await expect(requestNativeMicrophoneAccess({})).rejects.toThrow(
      "Native microphone controls are unavailable",
    );
  });

  it("does not open a WebKit stream when native access is denied", async () => {
    document.documentElement.dataset.host = "desktop";
    const binding = { RequestAccess: vi.fn().mockResolvedValue(false) };
    const getUserMedia = vi.fn();
    const candidate = {
      go: { desktop: { MicrophonePermissions: binding } },
    };

    await expect(
      openAuthorizedMicrophoneStream(
        { audio: true },
        {
          candidate,
          mediaDevices: { getUserMedia },
        },
      ),
    ).rejects.toMatchObject({ name: "NotAllowedError" });
    expect(binding.RequestAccess).toHaveBeenCalledOnce();
    expect(getUserMedia).not.toHaveBeenCalled();
  });

  it("opens the stream only after native access is granted", async () => {
    document.documentElement.dataset.host = "desktop";
    const stream = {} as MediaStream;
    const callOrder: string[] = [];
    const binding = {
      RequestAccess: vi.fn(async () => {
        callOrder.push("native");
        return true;
      }),
    };
    const getUserMedia = vi.fn(async () => {
      callOrder.push("webview");
      return stream;
    });
    const candidate = {
      go: { desktop: { MicrophonePermissions: binding } },
    };

    await expect(
      openAuthorizedMicrophoneStream(
        { audio: { echoCancellation: true } },
        {
          candidate,
          mediaDevices: { getUserMedia },
        },
      ),
    ).resolves.toBe(stream);
    expect(callOrder).toEqual(["native", "webview"]);
  });
});
