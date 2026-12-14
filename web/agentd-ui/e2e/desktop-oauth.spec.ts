import { expect, test } from "@playwright/test";
import { useDesktop } from "./support/native";

test("desktop MCP OAuth opens the system browser and refreshes on callback", async ({
  page,
}) => {
  let serverListRequests = 0;
  const desktop = await useDesktop(page, "/settings");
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
    .poll(() => desktop.openedURLs)
    .toEqual(["https://auth.example/authorize?state=desktop-e2e"]);
  await expect(
    page.getByText("Complete authorization in your browser.", {
      exact: false,
    }),
  ).toBeVisible();

  await desktop.emit("manifold:mcp-oauth-completed", 42);

  await expect(page.getByText("MCP authorization complete.")).toBeVisible();
  await expect.poll(() => serverListRequests).toBe(2);
});
