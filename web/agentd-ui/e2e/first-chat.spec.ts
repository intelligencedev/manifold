import { expect, test } from "./support/app";

// Setup renders outside the app shell, so "Start chat" mounts the shell and
// the chat together. The chat places its conversation list in the sidebar.
test("setup leads to a working chat", async ({ page }) => {
  let ready = false;
  const prompts: string[] = [];
  const session = {
    id: "pulse-agent",
    name: "Pulse Agent",
    kind: "pulse",
    pinned: true,
    createdAt: "2026-01-01",
    updatedAt: "2026-01-01",
  };
  await page.route("**/api/setup/status", (route) =>
    route.fulfill({ json: { ready, needsSetup: !ready, provider: "local" } }),
  );
  await page.route("**/api/setup/complete", (route) => {
    ready = true;
    return route.fulfill({ json: { ready, needsSetup: false } });
  });
  await page.route("**/api/chat/sessions", (route) =>
    route.fulfill({ json: [session] }),
  );
  await page.route("**/api/chat/runs**", (route) => {
    prompts.push(route.request().postDataJSON().prompt);
    return route.fulfill({
      contentType: "text/event-stream",
      body: 'data: {"type":"final","data":"Scripted reply"}\n\n',
    });
  });

  await page.goto("/chat");
  await expect(page.getByRole("heading", { name: "Welcome" })).toBeVisible();
  await page.getByLabel("Base URL").fill("http://127.0.0.1:8080/v1");
  await page.getByLabel("Model", { exact: true }).fill("scripted-model");
  await page.getByRole("button", { name: "Verify and save" }).click();
  await page.getByRole("button", { name: "Start chat" }).click();

  await expect(
    page.getByLabel("Chat conversations").getByText("Pulse Agent"),
  ).toBeVisible();
  await page.getByRole("textbox", { name: "Message" }).fill("Hello");
  await page.getByRole("button", { name: "Send message" }).click();
  await expect.poll(() => prompts).toEqual(["Hello"]);
});
