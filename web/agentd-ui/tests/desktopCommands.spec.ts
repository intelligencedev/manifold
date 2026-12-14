import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  connectDesktopCommands,
  desktopCommandEvents,
} from "@/lib/desktopCommands";
import {
  emitNative,
  nativeListeners,
  onNativeEvent,
  resetNative,
} from "./support/native";

beforeEach(() => resetNative("desktop"));

describe("desktop commands", () => {
  it("does not attach the native bridge in the web host", () => {
    resetNative("web");
    connectDesktopCommands({
      navigate: vi.fn(),
      toggleSidebar: vi.fn(),
      openCommandPalette: vi.fn(),
    });

    expect(onNativeEvent).not.toHaveBeenCalled();
  });

  it("maps native events to frontend commands and disconnects them", () => {
    const navigate = vi.fn();
    const toggleSidebar = vi.fn();
    const openCommandPalette = vi.fn();
    const disconnect = connectDesktopCommands({
      navigate,
      toggleSidebar,
      openCommandPalette,
    });

    emitNative(desktopCommandEvents.navigate, "/projects");
    emitNative(desktopCommandEvents.navigate, "https://example.com");
    emitNative(desktopCommandEvents.toggleSidebar);
    emitNative(desktopCommandEvents.commandPalette);

    expect(navigate).toHaveBeenCalledOnce();
    expect(navigate).toHaveBeenCalledWith("/projects");
    expect(toggleSidebar).toHaveBeenCalledOnce();
    expect(openCommandPalette).toHaveBeenCalledOnce();

    disconnect();
    Object.values(desktopCommandEvents).forEach((name) => {
      expect(nativeListeners(name)).toBe(0);
    });
  });
});
