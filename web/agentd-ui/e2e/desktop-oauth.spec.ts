import { expect, test } from "@playwright/test";

test("desktop MCP OAuth opens the system browser and refreshes on callback", async ({
  page,
}) => {
  let serverListRequests = 0;
  await page.route("**/settings", async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace(
      "<html",
      '<html data-host="desktop"',
    );
    await route.fulfill({ response, body });
  });
  await page.addInitScript(() => {
    const callbacks: Record<string, (...data: unknown[]) => void> = {};
    const desktopWindow = window as Window & {
      __manifoldDesktopCallbacks?: typeof callbacks;
      __manifoldOpenedURL?: string;
      runtime?: {
        BrowserOpenURL(url: string): void;
        EventsOn(
          eventName: string,
          callback: (...data: unknown[]) => void,
        ): () => void;
      };
    };
    desktopWindow.__manifoldDesktopCallbacks = callbacks;
    desktopWindow.runtime = {
      BrowserOpenURL(url) {
        desktopWindow.__manifoldOpenedURL = url;
      },
      EventsOn(eventName, callback) {
        callbacks[eventName] = callback;
        return () => delete callbacks[eventName];
      },
    };
  });
  await page.route("**/api/**", async (route) => {
    const request = route.request();
    const pathname = new URL(request.url()).pathname;
    if (request.method() === "GET" && pathname === "/api/setup/status") {
      await route.fulfill({ json: { ready: true } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/me") {
      await route.fulfill({ json: { name: "Local operator" } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/config/agentd") {
      await route.fulfill({ json: { serverConfig: {}, configSource: "" } });
      return;
    }
    if (request.method() === "GET" && pathname === "/api/mcp/servers") {
      serverListRequests += 1;
      await route.fulfill({
        json: [
          {
            id: 42,
            name: "Remote tools",
            url: "https://mcp.example/tools",
            source: "db",
            hasToken: false,
            oauthConfigured: true,
          },
        ],
      });
      return;
    }
    if (request.method() === "POST" && pathname === "/api/mcp/oauth/start") {
      await route.fulfill({
        json: {
          redirectUrl: "https://auth.example/authorize?state=desktop-e2e",
        },
      });
      return;
    }
    await route.fulfill({ json: {} });
  });

  await page.goto("/settings");
  await page.getByRole("button", { name: "MCP Servers" }).click();
  await page.getByRole("button", { name: "Authorize" }).click();

  await expect
    .poll(() =>
      page.evaluate(
        () =>
          (window as Window & { __manifoldOpenedURL?: string })
            .__manifoldOpenedURL,
      ),
    )
    .toBe("https://auth.example/authorize?state=desktop-e2e");
  await expect(
    page.getByText("Complete authorization in your browser.", {
      exact: false,
    }),
  ).toBeVisible();

  await page.evaluate(() => {
    const callbacks = (
      window as Window & {
        __manifoldDesktopCallbacks?: Record<
          string,
          (...data: unknown[]) => void
        >;
      }
    ).__manifoldDesktopCallbacks;
    callbacks?.["manifold:mcp-oauth-completed"]?.(42);
  });

  await expect(page.getByText("MCP authorization complete.")).toBeVisible();
  await expect.poll(() => serverListRequests).toBe(2);
});
