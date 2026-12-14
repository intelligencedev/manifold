import { afterEach, describe, expect, it, vi } from "vitest";

import { openProviderSignIn } from "@/lib/providerSignIn";
import { Browser, resetNative } from "./support/native";

const url = "https://auth.openai.com/oauth/authorize";

afterEach(() => vi.restoreAllMocks());

describe("provider sign-in", () => {
  it("uses the allowlisted native opener in the desktop host", async () => {
    resetNative("desktop");
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    await openProviderSignIn(url);
    expect(Browser.OpenExternalURL).toHaveBeenCalledWith(url);
    expect(open).not.toHaveBeenCalled();

    Browser.OpenExternalURL.mockRejectedValue(new Error("URL not allowed"));
    await expect(openProviderSignIn(url)).rejects.toThrow("URL not allowed");
  });

  it("opens a tab in the web host", async () => {
    resetNative("web");
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    await openProviderSignIn(url);
    expect(open).toHaveBeenCalledWith(url, "_blank", "noopener");
    expect(Browser.OpenExternalURL).not.toHaveBeenCalled();
  });
});
