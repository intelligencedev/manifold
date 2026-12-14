import { describe, expect, it, vi } from "vitest";

// Navigation is what these tests are about, so the views are stand-ins: no
// test waits for a real view's module graph to compile.
// routerLazyRoute.spec.ts covers one real view behind the router's own import.
const view = vi.hoisted(() => ({ default: { render: () => null } }));
vi.mock("@/views/ChatView.vue", () => view);
vi.mock("@/views/RealtimeView.vue", () => view);
vi.mock("@/views/SettingsView.vue", () => view);
vi.mock("@/views/OverviewView.vue", () => view);
vi.mock("@/views/SetupView.vue", () => view);
vi.mock("@/views/playground/PlaygroundLayoutView.vue", () => view);
vi.mock("@/views/playground/PlaygroundPromptsView.vue", () => view);
vi.mock("@/views/playground/PlaygroundDatasetsView.vue", () => view);

// The router remembers the setup check for the life of the module, and the
// history for the life of the page. Each test starts both from scratch.
async function loadRouter(setup: () => Promise<Response>) {
  vi.resetModules();
  window.history.replaceState(null, "", "/");
  const { apiClient } = await import("@/api/clientCore");
  const probe = vi.spyOn(apiClient, "get").mockImplementation(async () => {
    const res = await setup();
    if (!res.ok) throw new Error("unavailable");
    return { data: await res.json() };
  });
  const { default: router, markSetupComplete } = await import("@/router");
  return { router, markSetupComplete, probe };
}

const ready = (value: boolean) => async () =>
  new Response(JSON.stringify({ ready: value }), { status: 200 });

describe("router", () => {
  it("registers its routes without a router warning", async () => {
    vi.spyOn(console, "warn");
    await loadRouter(ready(true));

    expect(console.warn).not.toHaveBeenCalled();
  });

  it("routes the root to chat", async () => {
    const { router } = await loadRouter(ready(true));

    await router.push("/");

    expect(router.currentRoute.value.name).toBe("chat");
  });

  it("exposes the dedicated realtime voice route", async () => {
    const { router } = await loadRouter(ready(true));

    await router.push("/realtime");

    expect(router.currentRoute.value.name).toBe("realtime");
    expect(router.currentRoute.value.meta.title).toBe("Realtime");
  });

  it.each(["/playground", "/playground/", { name: "playground" }])(
    "opens the playground on its prompts from %j",
    async (target) => {
      const { router } = await loadRouter(ready(true));

      await router.push(target);

      const route = router.currentRoute.value;
      expect(route.name).toBe("playground-prompts");
      expect(route.path).toBe("/playground/prompts");
      // The sidebar highlights Playground by this record and reads its title.
      expect(route.matched[0].name).toBe("playground");
      expect(route.meta.title).toBe("Playground");
    },
  );

  it("keeps a direct link to a playground page", async () => {
    const { router } = await loadRouter(ready(true));

    await router.push("/playground/datasets");

    expect(router.currentRoute.value.name).toBe("playground-datasets");
  });
});

describe("setup guard", () => {
  it("redirects to setup while credentials are missing", async () => {
    const { router } = await loadRouter(ready(false));

    await router.push("/chat");

    expect(router.currentRoute.value.name).toBe("setup");
  });

  it("allows navigation once setup reports ready", async () => {
    const { router } = await loadRouter(ready(true));

    await router.push("/chat");

    expect(router.currentRoute.value.name).toBe("chat");
  });

  it("asks once and reuses the answer for later navigations", async () => {
    const { router, probe } = await loadRouter(ready(true));

    await router.push("/chat");
    await router.push("/realtime");

    expect(probe).toHaveBeenCalledTimes(1);
    expect(probe).toHaveBeenCalledWith("/setup/status");
  });

  it.each([
    ["the request fails", async () => Promise.reject(new Error("offline"))],
    [
      "the app answers with an error",
      async () => new Response("", { status: 503 }),
    ],
    ["the response is malformed", async () => new Response('{"ready":"yes"}')],
  ])(
    "keeps repair controls available while protecting chat when %s",
    async (_case, setup) => {
      const { router, probe } = await loadRouter(setup);
      await router.push("/chat");
      expect(router.currentRoute.value.name).toBe("setup");
      await router.push("/settings?section=diagnostics");
      expect(router.currentRoute.value.name).toBe("settings");
      await router.push("/overview");
      expect(router.currentRoute.value.name).toBe("overview");
      expect(probe).toHaveBeenCalledOnce();
    },
  );

  // Completing onboarding must not require an app restart: the guard cached
  // ready=false from first load and bounced the post-setup navigation back.
  it("lets the app leave setup after completion without a reload", async () => {
    const { router, markSetupComplete } = await loadRouter(ready(false));
    await router.push("/chat");
    expect(router.currentRoute.value.name).toBe("setup");

    markSetupComplete();
    await router.push("/chat");

    expect(router.currentRoute.value.name).toBe("chat");
  });
});

it("rechecks readiness after saving settings and retries unavailable probes", async () => {
  const { router, probe } = await loadRouter(ready(false));
  probe.mockRejectedValueOnce(new Error("offline"));
  await router.push("/chat");
  await router.push("/realtime");
  expect(router.currentRoute.value.name).toBe("setup");
  const { apiClient } = await import("@/api/clientCore");
  vi.spyOn(apiClient, "patch").mockResolvedValueOnce({ data: {} });
  const { updateAgentdSettings } = await import("@/api/client");
  await updateAgentdSettings({});
  probe.mockResolvedValueOnce({ data: { ready: true } });
  await router.push("/chat");
  expect(router.currentRoute.value.name).toBe("chat");
  expect(probe).toHaveBeenCalledTimes(3);
});

it.each([
  { state: "starting", ready: false },
  { state: "verifying", ready: true },
  { state: "repair_required", ready: true },
  { state: "needs_setup", ready: true },
  { state: "ready", ready: true, needsSetup: true },
  { state: "unknown", ready: true },
])("keeps chat closed for $state and rechecks on recovery", async (status) => {
  const { router, probe } = await loadRouter(ready(false));
  probe.mockResolvedValueOnce({ data: status });
  await router.push("/chat");
  expect(router.currentRoute.value.name).toBe("setup");
  probe.mockResolvedValueOnce({
    data: { state: "degraded", ready: true, needsSetup: false },
  });
  await router.push("/chat");
  expect(router.currentRoute.value.name).toBe("chat");
  expect(probe).toHaveBeenCalledTimes(2);
});
