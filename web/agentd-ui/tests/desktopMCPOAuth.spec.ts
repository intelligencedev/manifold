import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  connectDesktopMCPOAuth,
  desktopMCPOAuthCompletedEvent,
} from "@/lib/desktopMCPOAuth";
import {
  emitNative,
  nativeListeners,
  onNativeEvent,
  resetNative,
} from "./support/native";

beforeEach(() => resetNative("desktop"));

describe("desktop MCP OAuth", () => {
  it("maps the native completion event and disconnects it", () => {
    const complete = vi.fn();
    const disconnect = connectDesktopMCPOAuth(complete);

    emitNative(desktopMCPOAuthCompletedEvent, 42);
    emitNative(desktopMCPOAuthCompletedEvent, "42");
    disconnect();

    expect(complete.mock.calls).toEqual([[42], [undefined]]);
    expect(nativeListeners(desktopMCPOAuthCompletedEvent)).toBe(0);
  });

  it("does not attach in the web host", () => {
    resetNative("web");
    connectDesktopMCPOAuth(vi.fn())();

    expect(onNativeEvent).not.toHaveBeenCalled();
  });
});
