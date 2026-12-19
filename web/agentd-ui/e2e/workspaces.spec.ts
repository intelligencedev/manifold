import { snapshotFixture, pageFixture } from "../tests/fixtures/diagnostics";
import { expect, test } from "./support/app";

test.beforeEach(async ({ page }) => {
  await page.setViewportSize({ width: 1360, height: 840 });
  await page.route("**/api/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    const fixtures: Record<string, unknown> = {
      "/api/setup/status": { ready: true },
      "/api/me": { name: "Operator" },
      "/api/diagnostics/overview": {
        ...snapshotFixture(),
        queue: { queued: 1, running: 3, waiting: 4 },
      },
      "/api/diagnostics/events": pageFixture(),
      "/api/durable/queues": {
        queues: [
          {
            queue: "research",
            failed: 2,
            running: 3,
            queued: 1,
            waiting: 4,
            completed: 27,
            cancelled: 1,
          },
        ],
      },
      "/api/durable/tasks": {
        tasks: [
          {
            id: "run-01",
            name: "Check release notes",
            queue: "research",
            status: "failed",
            attempt: 1,
          },
        ],
      },
      "/api/runs": [
        {
          id: "run-01",
          prompt: "Check release notes",
          createdAt: new Date().toISOString(),
          status: "failed",
        },
      ],
      "/api/status": [
        {
          id: "agent-01",
          name: "Researcher",
          model: "Research model",
          state: "online",
          updatedAt: new Date().toISOString(),
        },
      ],
      "/api/specialists": [
        {
          name: "Researcher",
          provider: "openai",
          model: "Research model",
          description: "Review sources and write a brief.",
          enableTools: true,
          paused: false,
        },
      ],
    };
    return route.fulfill({ json: fixtures[path] ?? [] });
  });
});

test("Build keeps specialist edits when the library is hidden", async ({
  page,
}) => {
  await page.goto("/specialists");
  await page.getByRole("button", { name: "New specialist" }).click();
  const name = page.locator("#sp-name");
  await name.fill("Reviewer");
  const toggle = page.getByRole("button", { name: "Library" });
  await toggle.click();
  await expect(page.getByLabel("Search specialists")).toBeHidden();
  await toggle.click();
  await expect(name).toHaveValue("Reviewer");
  await expect(page.getByLabel("Search specialists")).toBeVisible();
  await page.screenshot({ path: test.info().outputPath("specialists.png") });
});

test("Flow preserves workflow input while hiding either panel", async ({
  page,
}) => {
  await page.goto("/flow");
  const id = page.getByLabel("New workflow ID");
  await id.fill("review");
  for (const panel of ["Catalog", "Inspector"]) {
    const toggle = page.getByRole("button", { name: panel, exact: true });
    await toggle.click();
    await expect(
      page.getByLabel("Node " + panel.toLowerCase(), { exact: true }),
    ).toBeHidden();
    await toggle.click();
    await expect(
      page.getByLabel("Node " + panel.toLowerCase(), { exact: true }),
    ).toBeVisible();
  }
  await expect(id).toHaveValue("review");
});

test("Operate opens the matching queue filter and lets the user clear it", async ({
  page,
}) => {
  await page.goto("/overview");
  await page.getByRole("link", { name: "4 waiting", exact: true }).click();
  await expect(page).toHaveURL(/durable\?status=waiting/);
  await expect(
    page.getByRole("button", { name: /waiting 4/i }),
  ).toHaveAttribute("aria-pressed", "true");
  const failed = page.getByRole("button", { name: /failed 2/i });
  await expect(failed).toBeVisible();
  await expect(page.getByText("Check release notes")).toBeVisible();
  await page.screenshot({
    path: test.info().outputPath("overview.png"),
    animations: "disabled",
  });
  const request = page.waitForRequest(
    (req) =>
      req.url().includes("/api/durable/tasks?") &&
      new URL(req.url()).searchParams.get("status") === "failed",
  );
  await failed.click();
  await request;

  await expect(failed).toHaveAttribute("aria-pressed", "true");
  await failed.click();
  await expect(failed).toHaveAttribute("aria-pressed", "false");
  await page.getByRole("button", { name: "Queues", exact: true }).click();

  await expect(page.getByRole("button", { name: /^research / })).toBeVisible();
  await page.screenshot({
    path: test.info().outputPath("queues.png"),
    animations: "disabled",
  });
  await page.getByRole("button", { name: /Check release notes/ }).click();
  await expect(page).toHaveURL(/durable\/tasks\/run-01/);
});
