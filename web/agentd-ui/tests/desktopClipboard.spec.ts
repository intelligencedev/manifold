import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { writeClipboardText } from "@/lib/desktopClipboard";
import { resetNative, setClipboardText } from "./support/native";

beforeEach(() => resetNative("web"));
afterEach(() => document.body.replaceChildren());

describe("desktop clipboard", () => {
  it("uses the native clipboard in the desktop host", async () => {
    resetNative("desktop");
    const clipboard = { writeText: vi.fn() };

    await expect(
      writeClipboardText("native text", { clipboard }),
    ).resolves.toBe(true);
    expect(setClipboardText).toHaveBeenCalledWith("native text");
    expect(clipboard.writeText).not.toHaveBeenCalled();
  });

  it("preserves the browser clipboard path for the web host", async () => {
    const clipboard = { writeText: vi.fn().mockResolvedValue(undefined) };

    await expect(writeClipboardText("web text", { clipboard })).resolves.toBe(
      true,
    );
    expect(clipboard.writeText).toHaveBeenCalledWith("web text");
    expect(setClipboardText).not.toHaveBeenCalled();
  });

  it("falls back to a temporary selection in older browsers", async () => {
    const execCommand = vi.fn().mockReturnValue(true);
    Object.defineProperty(document, "execCommand", {
      configurable: true,
      value: execCommand,
    });

    await expect(
      writeClipboardText("fallback text", {
        clipboard: { writeText: vi.fn().mockRejectedValue(new Error("no")) },
        document,
      }),
    ).resolves.toBe(true);
    expect(execCommand).toHaveBeenCalledWith("copy");
    expect(document.querySelector("textarea")).toBeNull();
  });
});
