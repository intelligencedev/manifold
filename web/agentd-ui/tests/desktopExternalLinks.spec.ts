import { afterEach, describe, expect, it, vi } from "vitest";

import {
  connectDesktopExternalLinks,
  openDesktopExternalURL,
  type DesktopExternalLinkRuntime,
} from "@/lib/desktopExternalLinks";

const currentURL = "http://127.0.0.1:43123/settings";

afterEach(() => {
  document.body.replaceChildren();
});

describe("desktop external links", () => {
  it("does not invoke the native runtime in the web host", () => {
    const runtime: DesktopExternalLinkRuntime = { BrowserOpenURL: vi.fn() };

    expect(
      openDesktopExternalURL("https://example.com", {
        host: "web",
        runtime,
        currentURL,
      }),
    ).toBe(false);
    expect(runtime.BrowserOpenURL).not.toHaveBeenCalled();
  });

  it("routes external anchors to the system browser", () => {
    const runtime: DesktopExternalLinkRuntime = { BrowserOpenURL: vi.fn() };
    const anchor = document.createElement("a");
    anchor.href = "https://docs.example.com/guide";
    anchor.textContent = "Documentation";
    document.body.append(anchor);
    const disconnect = connectDesktopExternalLinks({
      host: "desktop",
      runtime,
      document,
      currentURL,
    });
    const event = new MouseEvent("click", {
      bubbles: true,
      cancelable: true,
      button: 0,
    });

    anchor.dispatchEvent(event);

    expect(event.defaultPrevented).toBe(true);
    expect(runtime.BrowserOpenURL).toHaveBeenCalledWith(
      "https://docs.example.com/guide",
    );
    disconnect();
  });

  it("keeps internal routes in the webview and ignores unsafe schemes", () => {
    const runtime: DesktopExternalLinkRuntime = { BrowserOpenURL: vi.fn() };
    const disconnect = connectDesktopExternalLinks({
      host: "desktop",
      runtime,
      document,
      currentURL,
    });
    const internal = document.createElement("a");
    internal.href = "/chat";
    internal.addEventListener("click", (event) => event.preventDefault());
    document.body.append(internal);
    internal.dispatchEvent(
      new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }),
    );

    expect(
      openDesktopExternalURL("javascript:alert('no')", {
        host: "desktop",
        runtime,
        currentURL,
      }),
    ).toBe(false);
    expect(runtime.BrowserOpenURL).not.toHaveBeenCalled();
    disconnect();
  });

  it("removes its document listener when disconnected", () => {
    const runtime: DesktopExternalLinkRuntime = { BrowserOpenURL: vi.fn() };
    const anchor = document.createElement("a");
    anchor.href = "https://example.com";
    anchor.addEventListener("click", (event) => event.preventDefault());
    document.body.append(anchor);
    const disconnect = connectDesktopExternalLinks({
      host: "desktop",
      runtime,
      document,
      currentURL,
    });

    disconnect();
    anchor.click();

    expect(runtime.BrowserOpenURL).not.toHaveBeenCalled();
  });
});
