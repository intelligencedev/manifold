import { afterEach, describe, expect, it, vi } from "vitest";

import {
  writeClipboardText,
  type DesktopClipboardRuntime,
} from "@/lib/desktopClipboard";

afterEach(() => {
  document.body.replaceChildren();
});

describe("desktop clipboard", () => {
  it("uses the Wails clipboard in the desktop host", async () => {
    const runtime: DesktopClipboardRuntime = {
      ClipboardSetText: vi.fn().mockResolvedValue(true),
    };
    const browserClipboard = { writeText: vi.fn() };

    await expect(
      writeClipboardText("native text", {
        host: "desktop",
        runtime,
        clipboard: browserClipboard,
      }),
    ).resolves.toBe(true);
    expect(runtime.ClipboardSetText).toHaveBeenCalledWith("native text");
    expect(browserClipboard.writeText).not.toHaveBeenCalled();
  });

  it("preserves the browser clipboard path for the web host", async () => {
    const browserClipboard = {
      writeText: vi.fn().mockResolvedValue(undefined),
    };

    await expect(
      writeClipboardText("web text", {
        host: "web",
        clipboard: browserClipboard,
      }),
    ).resolves.toBe(true);
    expect(browserClipboard.writeText).toHaveBeenCalledWith("web text");
  });

  it("falls back to a temporary selection in older browsers", async () => {
    const execCommand = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, "execCommand", {
      configurable: true,
      value: execCommand,
    });

    await expect(
      writeClipboardText("fallback text", {
        host: "web",
        clipboard: { writeText: vi.fn().mockRejectedValue(new Error("no")) },
        document,
      }),
    ).resolves.toBe(true);
    expect(execCommand).toHaveBeenCalledWith("copy");
    expect(document.querySelector("textarea")).toBeNull();
  });

  it("fails closed when the desktop runtime is unavailable", async () => {
    await expect(writeClipboardText("text", { host: "desktop" })).resolves.toBe(
      false,
    );
  });
});
