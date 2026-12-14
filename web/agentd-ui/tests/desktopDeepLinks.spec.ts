import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  connectDesktopDeepLinks,
  desktopDeepLinkEvent,
} from "@/lib/desktopDeepLinks";
import {
  DesktopNavigation,
  emitNative,
  nativeListeners,
  onNativeEvent,
  resetNative,
} from "./support/native";

beforeEach(() => resetNative("desktop"));

describe("desktop deep links", () => {
  it("delivers a link queued during cold start", async () => {
    DesktopNavigation.FrontendReady.mockResolvedValue("/projects");
    const navigate = vi.fn();

    const stop = await connectDesktopDeepLinks(navigate);

    expect(navigate).toHaveBeenCalledWith("/projects");
    emitNative(desktopDeepLinkEvent, "/settings");
    emitNative(desktopDeepLinkEvent, "https://example.com");
    expect(navigate).toHaveBeenCalledTimes(2);
    expect(navigate).toHaveBeenLastCalledWith("/settings");
    stop();
    expect(nativeListeners(desktopDeepLinkEvent)).toBe(0);
  });

  it("does not attach in the web host", async () => {
    resetNative("web");
    await connectDesktopDeepLinks(vi.fn());

    expect(onNativeEvent).not.toHaveBeenCalled();
    expect(DesktopNavigation.FrontendReady).not.toHaveBeenCalled();
  });
});
