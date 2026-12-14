import { beforeEach, describe, expect, it, vi } from "vitest";

import { openAuthorizedMicrophoneStream } from "@/lib/nativeMicrophone";
import { MicrophonePermissions, resetNative } from "./support/native";

const stream = {} as MediaStream;

beforeEach(() => resetNative("desktop"));

describe("native microphone permissions", () => {
  it("leaves permission handling to the browser in the web host", async () => {
    resetNative("web");
    const getUserMedia = vi.fn().mockResolvedValue(stream);

    await expect(
      openAuthorizedMicrophoneStream({ audio: true }, { getUserMedia }),
    ).resolves.toBe(stream);
    expect(MicrophonePermissions.RequestAccess).not.toHaveBeenCalled();
  });

  it("fails closed when the native request fails", async () => {
    MicrophonePermissions.RequestAccess.mockRejectedValue(new Error("gone"));
    const getUserMedia = vi.fn();

    await expect(
      openAuthorizedMicrophoneStream({ audio: true }, { getUserMedia }),
    ).rejects.toThrow("gone");
    expect(getUserMedia).not.toHaveBeenCalled();
  });

  it("does not open a stream when native access is denied", async () => {
    MicrophonePermissions.RequestAccess.mockResolvedValue(false);
    const getUserMedia = vi.fn();

    await expect(
      openAuthorizedMicrophoneStream({ audio: true }, { getUserMedia }),
    ).rejects.toMatchObject({ name: "NotAllowedError" });
    expect(MicrophonePermissions.RequestAccess).toHaveBeenCalledOnce();
    expect(getUserMedia).not.toHaveBeenCalled();
  });

  it("opens the stream only after native access is granted", async () => {
    const callOrder: string[] = [];
    MicrophonePermissions.RequestAccess.mockImplementation(async () => {
      callOrder.push("native");
      return true;
    });
    const getUserMedia = vi.fn(async () => {
      callOrder.push("webview");
      return stream;
    });

    await expect(
      openAuthorizedMicrophoneStream(
        { audio: { echoCancellation: true } },
        { getUserMedia },
      ),
    ).resolves.toBe(stream);
    expect(callOrder).toEqual(["native", "webview"]);
  });
});
