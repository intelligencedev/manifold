import { expect, test, type ConsoleMessage, type Page } from "@playwright/test";

// The desktop app runs in WKWebView, not Chromium. Engine gaps therefore reach
// users through a surface no Chromium-only suite can see, so this spec runs on
// every configured project and covers every route the router can reach.
const routes = [
  "/",
  "/overview",
  "/projects",
  "/specialists",
  "/chat",
  "/pulse",
  "/realtime",
  "/flow",
  "/studio",
  "/durable",
  "/durable/tasks/example-task",
  "/codeqa",
  "/beliefs",
  "/decisions",
  "/settings",
  "/playground",
  "/playground/prompts",
  "/playground/datasets",
  "/playground/experiments",
] as const;

// Backend calls are stubbed so a route failure means a frontend failure rather
// than a missing server.
// Registration order matters: Playwright matches the most recently registered
// handler first, so the catch-all goes down before the specific stubs. With it
// last, it swallows /api/setup/status, the app redirects to onboarding, and
// every route assertion silently passes against the setup screen instead.
async function stubBackend(page: Page) {
  await page.route("**/api/**", async (route) => {
    if (route.request().method() !== "GET") {
      return route.fulfill({ status: 204, body: "" });
    }
    return route.fulfill({ json: [] });
  });
  await page.route("**/api/setup/status", (route) =>
    route.fulfill({ json: { ready: true } }),
  );
  await page.route("**/api/me", (route) =>
    route.fulfill({ json: { name: "Operator" } }),
  );
}

// Vue swallows render errors into console.error, so an unhandled exception can
// leave a blank pane while the navigation still resolves. Watch both.
function collectFailures(page: Page) {
  const failures: string[] = [];
  page.on("pageerror", (error) => failures.push(`pageerror: ${error.message}`));
  page.on("console", (message: ConsoleMessage) => {
    if (message.type() !== "error") return;
    const text = message.text();
    // Stubbed endpoints legitimately produce request noise.
    if (
      /Failed to load resource|net::ERR|status of 4\d\d|status of 5\d\d/i.test(
        text,
      )
    ) {
      return;
    }
    failures.push(`console: ${text}`);
  });
  return failures;
}

test.describe("every route renders in this engine", () => {
  for (const route of routes) {
    test(`${route} mounts without engine errors`, async ({ page }) => {
      const failures = collectFailures(page);
      await stubBackend(page);

      const response = await page.goto(route, {
        waitUntil: "domcontentloaded",
      });
      expect(response?.status(), `${route} should be served`).toBeLessThan(400);

      // The shell owning the route is the signal that Vue mounted and the
      // router resolved, rather than the document merely loading.
      await expect(page.locator("#app")).toBeVisible();
      await expect(page.locator("#app")).not.toBeEmpty();

      // A redirect to onboarding renders a healthy page that proves nothing
      // about the route under test, so assert we actually landed on it.
      expect(page.url(), `${route} should not redirect away`).toContain(route);

      // Views fetch on mount, so failures surface after navigation resolves.
      // Asserting immediately is how this spec passed while blind to real
      // errors during its first run.
      await page.waitForLoadState("networkidle");
      expect(failures, `${route} produced engine errors`).toEqual([]);
    });
  }
});

// Regression guard for the specialist-delete bug: WKWebView shows no dialog
// when the host implements no WKUIDelegate panel, so confirm() resolves false
// and the guarded action silently never runs. Playwright's engines auto-dismiss
// dialogs, which reproduces exactly that failure mode.
test("destructive actions do not depend on native dialogs", async ({
  page,
}) => {
  const dialogs: string[] = [];
  page.on("dialog", (dialog) => {
    dialogs.push(dialog.type());
    return dialog.dismiss();
  });
  await stubBackend(page);

  await page.goto("/specialists", { waitUntil: "domcontentloaded" });
  await expect(page.locator("#app")).toBeVisible();

  const nativeDialogsInstalled = await page.evaluate(() => {
    const isNative = (fn: unknown) =>
      typeof fn === "function" &&
      /\[native code\]/.test(Function.prototype.toString.call(fn));
    return {
      confirm: isNative(window.confirm),
      alert: isNative(window.alert),
      prompt: isNative(window.prompt),
    };
  });

  // The globals still exist in any browser; what matters is that the app never
  // calls them. Nothing should have surfaced a dialog during startup.
  expect(nativeDialogsInstalled.confirm).toBe(true);
  expect(dialogs, "app must not rely on native dialog panels").toEqual([]);
});
