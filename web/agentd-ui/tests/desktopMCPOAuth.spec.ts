import { describe, expect, it, vi } from "vitest";

import {
  connectDesktopMCPOAuth,
  desktopMCPOAuthCompletedEvent,
  openDesktopMCPOAuthURL,
  type DesktopMCPOAuthRuntime,
} from "@/lib/desktopMCPOAuth";

describe("desktop MCP OAuth", () => {
  it("opens authorization in the system browser", () => {
    const runtime: DesktopMCPOAuthRuntime = {
      BrowserOpenURL: vi.fn(),
      EventsOn: vi.fn(() => vi.fn()),
    };

    expect(
      openDesktopMCPOAuthURL("https://auth.example/authorize", {
        host: "desktop",
        runtime,
      }),
    ).toBe(true);
    expect(runtime.BrowserOpenURL).toHaveBeenCalledWith(
      "https://auth.example/authorize",
    );
  });

  it("maps the native completion event and disconnects it", () => {
    let callback: ((...data: unknown[]) => void) | undefined;
    const nativeDisconnect = vi.fn();
    const runtime: DesktopMCPOAuthRuntime = {
      BrowserOpenURL: vi.fn(),
      EventsOn: vi.fn((eventName, handler) => {
        expect(eventName).toBe(desktopMCPOAuthCompletedEvent);
        callback = handler;
        return nativeDisconnect;
      }),
    };
    const complete = vi.fn();

    const disconnect = connectDesktopMCPOAuth({
      host: "desktop",
      runtime,
      complete,
    });
    callback?.(42);
    disconnect();

    expect(complete).toHaveBeenCalledWith(42);
    expect(nativeDisconnect).toHaveBeenCalledOnce();
  });
});
