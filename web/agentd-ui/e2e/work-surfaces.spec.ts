import { expect, test } from "./support/app";

test.beforeEach(async ({ page }) => {
  await page.setViewportSize({ width: 1360, height: 840 });
  const createdAt = "2026-06-01T00:00:00Z";
  const fixtures: Record<string, unknown> = {
    "/api/setup/status": { ready: true },
    "/api/me": { name: "Operator" },
    "/api/config/agentd": {
      openaiSummaryModel: "demo",
      sandboxMode: "off",
      sandboxModePending: "enforced",
    },
    "/api/chat/sessions": [
      {
        id: "voice-session",
        name: "Weekly planning",
        createdAt,
        updatedAt: createdAt,
      },
    ],
    "/api/chat/sessions/voice-session/messages": [
      {
        id: "user-1",
        role: "user",
        content: "What is on the agenda?",
        createdAt,
      },
      {
        id: "reply-1",
        role: "assistant",
        content: "Review the release notes.",
        createdAt,
      },
    ],
    "/api/projects": {
      projects: [
        {
          id: "demo",
          name: "Release notes",
          createdAt,
          updatedAt: createdAt,
          files: 1,
          sizeBytes: 54,
        },
      ],
    },
    "/api/me/preferences": { activeProjectId: "demo" },
    "/api/projects/demo/tree": {
      entries: [
        {
          name: "README.md",
          path: "README.md",
          isDir: false,
          sizeBytes: 54,
          modTime: createdAt,
        },
      ],
    },
  };
  await page.route("**/api/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/projects/demo/files")
      return route.fulfill({
        contentType: "text/plain",
        body: "# Release notes",
      });
    return route.fulfill({ json: fixtures[path] ?? [] });
  });
});

test("file panel and Markdown preview retain edits", async ({ page }) => {
  await page.goto("/projects");
  await page.getByText("README.md", { exact: true }).first().click();
  const editor = page.getByRole("textbox", { name: "Edit README.md" });
  await expect(editor).toHaveValue("# Release notes");
  await editor.fill("# Updated draft");
  const files = page.getByRole("button", { name: "Files", exact: true });
  await files.click();
  await expect(page.locator("#project-explorer")).toBeHidden();
  await files.click();
  const splitter = page.getByRole("separator", { name: /Resize file/ });
  const initial = Number(await splitter.getAttribute("aria-valuenow"));
  await splitter.press("ArrowRight");
  await expect(splitter).toHaveAttribute("aria-valuenow", String(initial + 3));
  await page.getByText("Markdown", { exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Updated draft" }),
  ).toBeVisible();
  await page.getByText("Raw", { exact: true }).click();
  await expect(editor).toHaveValue("# Updated draft");
  await expect(page.getByText(/Unsaved/)).toBeVisible();
  await page.screenshot({
    animations: "disabled",
    path: test.info().outputPath("projects.png"),
  });
});

test("settings search and section changes retain prompt edits", async ({
  page,
}) => {
  await page.goto("/settings");
  await page.getByRole("button", { name: "Prompts", exact: true }).click();
  const prompt = page.locator("#prompt-summary-instructions");
  await expect(page.getByText("Unsaved changes", { exact: true })).toBeHidden();
  await prompt.fill("Summary draft");
  await expect(
    page.getByText("Unsaved changes", { exact: true }),
  ).toBeVisible();
  const search = page.getByLabel("Search settings");

  await search.fill("sandbox");
  await search.press("Enter");

  await expect(page.locator("#sandbox-mode")).toHaveValue("enforced");
  await search.press("Escape");
  await page.getByRole("button", { name: "Prompts", exact: true }).click();
  await expect(prompt).toHaveValue("Summary draft");
  await page.screenshot({
    animations: "disabled",
    path: test.info().outputPath("settings.png"),
  });
});

test("realtime panels preserve session selection and call controls", async ({
  page,
}) => {
  await page.goto("/realtime");
  const session = page.locator("#realtime-conversation");
  await session.selectOption("voice-session");
  const responder = page.locator("#realtime-responder");
  const selected = await responder.inputValue();
  for (const [name, target] of [
    ["Audio setup", "#realtime-microphone"],
    ["Transcript", "text=Call transcript"],
  ]) {
    const toggle = page.getByRole("button", { name, exact: true });
    await toggle.click();
    await expect(page.locator(target)).toBeHidden();
    await toggle.click();
    await expect(page.locator(target)).toBeVisible();
  }
  await expect(session).toHaveValue("voice-session");
  await expect(responder).toHaveValue(selected);
  await expect(
    page.getByRole("button", { name: "Start conversation" }),
  ).toBeInViewport();
  await page.screenshot({
    animations: "disabled",
    path: test.info().outputPath("realtime.png"),
  });
});
