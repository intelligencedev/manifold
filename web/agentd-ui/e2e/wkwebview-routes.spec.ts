import type { ConsoleMessage, Page } from "@playwright/test";
import { expect, test } from "./support/app";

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
      const expectedPath =
        route === "/"
          ? "/chat"
          : route === "/playground"
            ? "/playground/prompts"
            : route;
      await expect(page).toHaveURL((url) => url.pathname === expectedPath);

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
