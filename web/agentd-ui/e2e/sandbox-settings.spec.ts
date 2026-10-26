import { expect, test } from "@playwright/test";

test("sandbox mode is editable and saves as next-start configuration", async ({ page }) => {
  const settings = {
    serverConfig: {}, configSource: "exec:\n  sandbox:\n    mode: enforced\n",
    sandboxMode: "off", sandboxModeEffective: "off", sandboxModePending: "enforced",
    sandboxModeSource: "flag", sandboxEnabled: false,
  };
  let saved: Record<string, unknown> | undefined;
  await page.route("**/api/**", async (route) => {
    const pathname = new URL(route.request().url()).pathname;
    if (pathname === "/api/setup/status") return route.fulfill({ json: { ready: true } });
    if (pathname === "/api/me") return route.fulfill({ json: { name: "Operator" } });
    if (pathname === "/api/config/agentd") {
      if (route.request().method() !== "GET") {
        saved = route.request().postDataJSON();
        settings.sandboxModePending = String(saved?.sandboxModePending ?? settings.sandboxModePending);
      }
      return route.fulfill({ json: settings });
    }
    return route.fulfill({ json: pathname === "/api/mcp/servers" ? [] : {} });
  });
  await page.goto("/settings");
  await page.getByRole("button", { name: "Timeouts & Safety", exact: true }).click();
  const mode = page.locator("#sandbox-mode");
  // The select edits the next-start mode and starts from the persisted
  // next-start value.
  await expect(mode).toBeEnabled();
  await expect(mode).toHaveValue("enforced");
  await expect(page.getByText("Running now: off", { exact: false })).toBeVisible();
  await mode.selectOption("permissive");
  await expect(page.getByText("Unsaved mode: permissive", { exact: false })).toBeVisible();
  await page.getByRole("button", { name: "Save Changes", exact: true }).click();
  // The choice travels as sandboxModePending; the running-mode echo stays put.
  await expect.poll(() => saved?.sandboxModePending).toBe("permissive");
  expect(saved?.sandboxMode).toBe("off");
  await expect(mode).toHaveValue("permissive");
  await expect(page.getByText("Saved next-start configuration: permissive", { exact: false })).toBeVisible();
  await page.reload();
  await page.getByRole("button", { name: "Timeouts & Safety", exact: true }).click();
  await expect(mode).toHaveValue("permissive");
  await expect(page.getByText("Running now: off", { exact: false })).toBeVisible();
  await mode.selectOption("off");
  await expect(page.getByRole("alert")).toContainText("agents can modify any file this OS user can access");
  await page.getByRole("alert").scrollIntoViewIfNeeded();
  await page.screenshot({ path: "/tmp/manifold-sandbox-settings.png", fullPage: true });
});
