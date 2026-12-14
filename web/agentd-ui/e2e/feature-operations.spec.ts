import { expect, test } from "./support/app";
import { useDesktop } from "./support/native";

test("the packaged navigation reaches review and memory without account requests", async ({
  page,
}) => {
  await useDesktop(page, "/overview");
  const accounts: string[] = [];
  const errors: string[] = [];
  page.on("request", (req) => {
    const path = new URL(req.url()).pathname;
    if (/^\/api\/me(?:\/|$)/.test(path)) accounts.push(path);
  });
  page.on("pageerror", (err) => errors.push(err.name));
  const attempts: unknown[] = [];
  const run = {
    run_id: "local-review",
    status: "completed",
    mode: "judge",
    repository: "fixture",
    diff: {
      base_ref: "main",
      head_ref: "HEAD",
      files: [],
      unified_diff: "",
      truncated: false,
    },
    gates: [],
    judges: [],
    created_at: "2026-12-14T10:00:00Z",
    updated_at: "2026-12-14T10:00:03Z",
  };
  await page.route("**/api/codeqa/runs**", (route) => {
    const request = route.request();
    if (request.method() === "POST") {
      attempts.push(request.postDataJSON());
      return attempts.length === 1
        ? route.fulfill({ status: 500, json: { error: "private-details" } })
        : route.fulfill({ json: run });
    }
    const path = new URL(request.url()).pathname;
    if (path.endsWith("/events"))
      return route.fulfill({ json: { events: [] } });
    if (path.endsWith("/local-review")) return route.fulfill({ json: run });
    return route.fulfill({ json: { runs: attempts.length >= 2 ? [run] : [] } });
  });
  await page.goto("/overview");
  await page
    .getByRole("link", { name: "Code QA", exact: true })
    .click({ timeout: 5000 });
  await page.getByRole("button", { name: "New run" }).click();
  const base = page.getByLabel("Base", { exact: true });
  await base.fill("main");
  const submit = page.getByRole("button", { name: "Start run" });
  await submit.click();
  await expect(page.getByRole("alert")).toContainText("Could not start");
  await expect(page.getByRole("alert")).not.toContainText("private-details");
  await expect(base).toHaveValue("main");
  await submit.click();
  await expect(page).toHaveURL(/\/codeqa\/local-review$/);
  expect(attempts).toHaveLength(2);
  expect(attempts[0]).toEqual(attempts[1]);
  await page.getByRole("link", { name: "Beliefs", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Belief operations" }),
  ).toBeVisible();
  expect(accounts).toEqual([]);
  expect(errors).toEqual([]);
});
