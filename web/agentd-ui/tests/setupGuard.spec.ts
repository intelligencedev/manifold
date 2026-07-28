import { describe, it, expect, vi, beforeEach } from "vitest";

// The guard caches its setup check in module state, so each case needs a fresh
// module registry to start from "not yet checked".
async function loadRouter(ready: boolean) {
  vi.resetModules();
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => ({
      ok: true,
      json: async () => ({ ready }),
    })),
  );
  const mod = await import("@/router/index");
  return mod;
}

describe("setup router guard", () => {
  beforeEach(() => vi.unstubAllGlobals());

  it("redirects to setup while credentials are missing", async () => {
    const { default: router } = await loadRouter(false);
    await router.push("/chat");
    await router.isReady();
    expect(router.currentRoute.value.name).toBe("setup");
  });

  it("allows navigation once setup reports ready", async () => {
    const { default: router } = await loadRouter(true);
    await router.push("/chat");
    await router.isReady();
    expect(router.currentRoute.value.name).toBe("chat");
  });

  // Completing onboarding must not require an app restart: the guard cached
  // ready=false from first load and bounced the post-setup navigation back.
  it("lets the app leave setup after completion without a reload", async () => {
    const { default: router, markSetupComplete } = await loadRouter(false);
    await router.push("/chat");
    await router.isReady();
    expect(router.currentRoute.value.name).toBe("setup");

    // SetupView reports a successful completion.
    markSetupComplete();

    await router.push("/chat");
    expect(router.currentRoute.value.name).toBe("chat");
  });
});
