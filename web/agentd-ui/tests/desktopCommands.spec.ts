import { describe, expect, it, vi } from "vitest";

import {
  connectDesktopCommands,
  desktopCommandEvents,
  type DesktopCommandRuntime,
} from "@/lib/desktopCommands";

describe("desktop commands", () => {
  it("does not attach the native bridge in the web host", () => {
    const runtime = { EventsOn: vi.fn() } as unknown as DesktopCommandRuntime;

    connectDesktopCommands({
      host: "web",
      runtime,
      navigate: vi.fn(),
      toggleSidebar: vi.fn(),
      openCommandPalette: vi.fn(),
    });

    expect(runtime.EventsOn).not.toHaveBeenCalled();
  });

  it("maps native events to frontend commands and disconnects them", () => {
    const callbacks = new Map<string, (...data: unknown[]) => void>();
    const disconnectors = [vi.fn(), vi.fn(), vi.fn()];
    let registration = 0;
    const runtime: DesktopCommandRuntime = {
      EventsOn: vi.fn((eventName, callback) => {
        callbacks.set(eventName, callback);
        return disconnectors[registration++];
      }),
    };
    const navigate = vi.fn();
    const toggleSidebar = vi.fn();
    const openCommandPalette = vi.fn();

    const disconnect = connectDesktopCommands({
      host: "desktop",
      runtime,
      navigate,
      toggleSidebar,
      openCommandPalette,
    });

    callbacks.get(desktopCommandEvents.navigate)?.("/projects");
    callbacks.get(desktopCommandEvents.navigate)?.("https://example.com");
    callbacks.get(desktopCommandEvents.toggleSidebar)?.();
    callbacks.get(desktopCommandEvents.commandPalette)?.();

    expect(navigate).toHaveBeenCalledOnce();
    expect(navigate).toHaveBeenCalledWith("/projects");
    expect(toggleSidebar).toHaveBeenCalledOnce();
    expect(openCommandPalette).toHaveBeenCalledOnce();

    disconnect();
    disconnectors.forEach((disconnector) => {
      expect(disconnector).toHaveBeenCalledOnce();
    });
  });
});
