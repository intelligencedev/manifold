import { expect, test } from "./support/app";

test("renders a single streamed burst progressively and finishes with exact text", async ({
  page,
}) => {
  const reply =
    "An entire paragraph arrived in one event and should appear in smaller pieces.";
  const session = {
    id: "pacing",
    name: "Pacing",
    createdAt: "2026-01-01",
    updatedAt: "2026-01-01",
  };
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.route("**/api/chat/sessions", (route) =>
    route.fulfill({ json: [session] }),
  );
  await page.route("**/api/chat/runs", (route) =>
    route.fulfill({ json: { run_id: "demo", session_id: session.id } }),
  );
  await page.route("**/api/chat/runs/demo/events", (route) =>
    route.fulfill({
      contentType: "text/event-stream",
      body: ["delta", "final"]
        .map(
          (type) => "data: " + JSON.stringify({ type, data: reply }) + "\n\n",
        )
        .join(""),
    }),
  );
  await page.goto("/chat");
  await page.getByRole("textbox", { name: "Message" }).fill("Hello");
  const samples = await page.evaluateHandle(() => {
    const values: string[] = [];
    const observer = new MutationObserver(() => {
      const value = document
        .querySelector("[data-response-id]")
        ?.textContent?.trim();
      if (value && value !== values.at(-1)) values.push(value);
    });
    observer.observe(document.body, {
      childList: true,
      subtree: true,
      characterData: true,
    });
    return { observer, values };
  });
  await page.getByRole("button", { name: "Send message" }).click();
  await expect(page.locator("[data-response-id]")).toHaveText(reply);
  const values = await samples.evaluate(({ observer, values }) => {
    observer.disconnect();
    return values;
  });
  expect(values.length).toBeGreaterThan(1);
  expect(values.every((value) => reply.startsWith(value))).toBe(true);
  expect(values.at(-1)).toBe(reply);
});
