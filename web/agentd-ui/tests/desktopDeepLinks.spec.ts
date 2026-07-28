import { describe, expect, it, vi } from "vitest";

import {
  connectDesktopDeepLinks,
  desktopDeepLinkEvent,
  type DesktopDeepLinkRuntime,
} from "@/lib/desktopDeepLinks";

describe("desktop deep links", () => {
  it("delivers a link queued during cold start", async () => {
    const disconnect = vi.fn();
    const callbacks = new Map<string, (...data: unknown[]) => void>();
    const runtime: DesktopDeepLinkRuntime = {
      EventsOn: vi.fn((eventName, callback) => {
        callbacks.set(eventName, callback);
        return disconnect;
      }),
    };
    const navigate = vi.fn();
    const binding = { FrontendReady: vi.fn().mockResolvedValue("/projects") };

    const stop = await connectDesktopDeepLinks({
      host: "desktop",
      runtime,
      candidate: { go: { desktop: { DesktopNavigation: binding } } },
      navigate,
    });

    expect(navigate).toHaveBeenCalledWith("/projects");
    callbacks.get(desktopDeepLinkEvent)?.("/settings");
    callbacks.get(desktopDeepLinkEvent)?.("https://example.com");
    expect(navigate).toHaveBeenCalledTimes(2);
    expect(navigate).toHaveBeenLastCalledWith("/settings");
    stop();
    expect(disconnect).toHaveBeenCalledOnce();
  });

  it("does not attach in the web host", async () => {
    const runtime = { EventsOn: vi.fn() } as unknown as DesktopDeepLinkRuntime;
    const binding = { FrontendReady: vi.fn() };

    await connectDesktopDeepLinks({
      host: "web",
      runtime,
      candidate: { go: { desktop: { DesktopNavigation: binding } } },
      navigate: vi.fn(),
    });

    expect(runtime.EventsOn).not.toHaveBeenCalled();
    expect(binding.FrontendReady).not.toHaveBeenCalled();
  });
});
