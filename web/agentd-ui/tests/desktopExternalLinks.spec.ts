import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  connectDesktopExternalLinks,
  openDesktopExternalURL,
} from "@/lib/desktopExternalLinks";
import { openURL, resetNative } from "./support/native";

const currentURL = "wails://wails/settings";

function addLink(href: string): HTMLAnchorElement {
  const anchor = document.createElement("a");
  anchor.setAttribute("href", href);
  document.body.append(anchor);
  return anchor;
}

function click(anchor: HTMLAnchorElement): MouseEvent {
  const event = new MouseEvent("click", { bubbles: true, cancelable: true });
  anchor.dispatchEvent(event);
  return event;
}

beforeEach(() => resetNative("desktop"));
afterEach(() => document.body.replaceChildren());

describe("desktop external links", () => {
  it("does not invoke the native runtime in the web host", async () => {
    resetNative("web");

    await expect(
      openDesktopExternalURL("https://example.com", currentURL),
    ).resolves.toBe(false);
    expect(openURL).not.toHaveBeenCalled();
  });

  it("reports a browser that will not open", async () => {
    openURL.mockRejectedValue(new Error("no browser"));

    await expect(
      openDesktopExternalURL("https://example.com", currentURL),
    ).rejects.toThrow("no browser");
  });

  it("routes external anchors to the system browser", () => {
    const anchor = addLink("https://docs.example.com/guide");
    const disconnect = connectDesktopExternalLinks(currentURL);

    expect(click(anchor).defaultPrevented).toBe(true);
    expect(openURL).toHaveBeenCalledWith("https://docs.example.com/guide");
    disconnect();
  });

  it("keeps internal routes in the webview and ignores unsafe schemes", async () => {
    const internal = addLink("/chat");
    internal.addEventListener("click", (event) => event.preventDefault());
    const disconnect = connectDesktopExternalLinks(currentURL);

    click(internal);
    await expect(
      openDesktopExternalURL("javascript:alert('no')", currentURL),
    ).resolves.toBe(false);
    expect(openURL).not.toHaveBeenCalled();
    disconnect();
  });

  it("removes its document listener when disconnected", () => {
    const anchor = addLink("https://example.com");
    anchor.addEventListener("click", (event) => event.preventDefault());
    connectDesktopExternalLinks(currentURL)();

    click(anchor);

    expect(openURL).not.toHaveBeenCalled();
  });
});
