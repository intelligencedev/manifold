import { expect, test } from "@playwright/test";

test("terminal opens in the selected project and keeps input out of chat", async ({
  page,
}) => {
  const session = {
    id: "terminal-test",
    name: "Terminal test",
    projectId: "alpha",
    createdAt: "2026-01-01",
    updatedAt: "2026-01-01",
  };
  const opens: string[] = [];
  const writes: string[] = [];
  await page.exposeFunction("openTerminal", (chat: string) => {
    expect(chat).toBe(session.id);
    opens.push(session.projectId);
    return {
      id: "pty",
      shell: "zsh",
      directory: "/projects/" + session.projectId,
    };
  });
  await page.exposeFunction("writeTerminal", (input: string) =>
    writes.push(input),
  );
  await page.addInitScript(() => {
    const actions = window as unknown as {
      openTerminal: (chat: string) => Promise<unknown>;
      writeTerminal: (data: string) => Promise<void>;
    };
    Object.assign(window, {
      go: {
        agentd: {
          ChatTerminals: {
            Open: actions.openTerminal,
            Write: (_chat: string, _id: string, data: string) =>
              actions.writeTerminal(data),
            Resize: async () => {},
            End: async () => {},
            Read: async (_chat: string, _id: string, offset: number) => {
              if (!offset)
                return { data: btoa("ready\r\n"), next: 7, done: false };
              await new Promise((r) => setTimeout(r, 100));
              return { data: null, next: offset, done: false };
            },
          },
        },
      },
    });
  });
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/setup/status")
      return route.fulfill({ json: { ready: true } });
    if (path === "/api/chat/sessions")
      return route.fulfill({ json: [session] });
    if (path === "/api/projects")
      return route.fulfill({
        json: { projects: ["alpha", "beta"].map((id) => ({ id, name: id })) },
      });
    if (
      path === "/api/chat/sessions/" + session.id &&
      route.request().method() === "PATCH"
    ) {
      session.projectId = route.request().postDataJSON().projectId;
      return route.fulfill({ json: session });
    }
    return route.fulfill({ json: [] });
  });
  await page.goto("/chat");
  const open = page.getByRole("button", { name: "Terminal", exact: true });
  await open.click();
  const dock = page.getByRole("region", { name: "Chat terminal" });
  await expect(dock).toContainText("/projects/alpha");
  await dock.locator(".xterm-helper-textarea").press("x");
  await expect.poll(() => writes.join("")).toContain("x");
  await expect(page.getByPlaceholder(/^Message/)).toHaveValue("");
  const screen = await dock.locator(".xterm-screen").boundingBox();
  if (!screen) throw new Error("Terminal screen was not rendered");
  await page.mouse.move(screen.x + 1, screen.y + 5);
  await page.mouse.down();
  await page.mouse.move(screen.x + 65, screen.y + 5, { steps: 8 });
  await page.mouse.up();
  await dock.getByRole("button", { name: "Add selection to chat" }).click();
  await expect(page.getByPlaceholder(/^Message/)).toHaveValue(/> ready/);
  await dock.getByRole("button", { name: "Hide" }).click();
  await page
    .getByRole("combobox", { name: "Project", exact: true })
    .selectOption("beta");
  await open.click();
  await expect(dock).toContainText("/projects/beta");
  await dock.getByRole("button", { name: "End terminal" }).click();
  await expect(dock).toHaveCount(0);
  expect(opens).toEqual(["alpha", "beta"]);
});
