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

test("Flow imports into an unsaved draft, exports on request and stops its own execution", async ({
  page,
}) => {
  const draft = {
    version: 1,
    document: {
      id: "flow-copy",
      name: "Example",
      nodes: [{ id: "item", type: "data.stringify" }],
    },
    canvas: { nodes: {} },
  };
  let exports = 0,
    stops = 0,
    saves = 0;
  await useDesktop(page, "/flow", {
    "FlowTemplates.Import": () => JSON.stringify(draft),
    "FlowTemplates.Export": () => {
      exports++;
      return true;
    },
  });
  await page.route("**/api/warpp/**", (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path.endsWith("/catalog"))
      return route.fulfill({
        json: { manifests: [], coercions: [], workflows: [] },
      });
    if (path.endsWith("/workflows"))
      return route.fulfill({ json: { workflows: [] } });
    if (path.endsWith("/workflows/flow-copy") && req.method() === "PUT") {
      saves++;
      return route.fulfill({ json: draft });
    }
    if (path.endsWith("/runs"))
      return route.fulfill({ json: { run_id: "mine", status: "running" } });
    if (path.endsWith("/mine/cancel")) {
      stops++;
      return route.fulfill({ status: 204 });
    }
    if (path.endsWith("/mine/events")) {
      if (req.headers().accept === "text/event-stream")
        return route.fulfill({ status: 503 });
      return route.fulfill({
        json: { run_id: "mine", status: "cancelled", events: [] },
      });
    }
    return route.fulfill({ status: 404 });
  });
  await page.goto("/flow");
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true });
  await button("Import template").click();
  await expect(page.getByRole("status")).toContainText("Review");
  await expect(button("Run")).toBeDisabled();
  expect(saves).toBe(0);
  await button("Export template").click();
  await button("Save template").click();
  await expect.poll(() => exports).toBe(1);
  await button("Save").click();
  await expect.poll(() => saves).toBe(1);
  await button("Run").click();
  await button("Start run").click();
  await expect(button("Reconnect to run")).toBeVisible();
  await button("Stop run").click();
  await expect.poll(() => stops).toBe(1);
  await expect(page.getByText("cancelled", { exact: true })).toBeVisible();
});

for (const [retired, label] of [
  ["observability", "Diagnostics"],
  ["databases", "Workspace & data"],
]) {
  test(
    "desktop redirects " + retired + " to local controls",
    async ({ page }) => {
      const path = "/settings?section=" + retired;
      await useDesktop(page, path);
      await page.goto(path);
      await expect(
        page.getByRole("heading", { name: label, exact: true }).first(),
      ).toBeVisible();
      await expect(
        page.getByRole("button", {
          name: /^(Observability & Logging|Databases)$/,
        }),
      ).toHaveCount(0);
      await page.getByRole("button", { name: "General", exact: true }).click();
      await expect(
        page.locator("#otel-service, #otel-endpoint, #database-url"),
      ).toHaveCount(0);
    },
  );
}

test("settings search reaches local controls by keyboard without losing the current panel", async ({
  page,
}) => {
  await useDesktop(page, "/settings");
  await page.goto("/settings");
  const search = page.getByRole("searchbox", { name: "Search settings" });
  await search.fill("no such thing");
  await expect(
    page.getByText("No matching settings.", { exact: false }),
  ).toBeVisible();
  await search.press("Escape");
  await expect(search).toHaveValue("");
  await search.fill("backup");
  await search.press("Enter");
  await expect(
    page
      .getByRole("heading", { name: "Workspace & data", exact: true })
      .first(),
  ).toBeVisible();
  await expect(search).toHaveValue("");
  await search.fill("logs");
  await page
    .getByRole("navigation", { name: "Settings sections" })
    .getByRole("button", { name: "Diagnostics" })
    .click();
  await expect(
    page.getByRole("heading", { name: "Diagnostics", exact: true }).first(),
  ).toBeVisible();
});

test("Pulse reports failed pauses, survives reopen, and tracks a manual run by keyboard", async ({
  page,
}) => {
  await useDesktop(page, "/pulse");
  const task = {
    id: "digest",
    title: "Local digest",
    prompt: "Check the local schedule",
    scheduleType: "interval",
    intervalSeconds: 900,
    intervalHuman: "15 minutes",
    scheduleLabel: "Every 15 minutes",
    enabled: true,
    due: true,
    createdAt: "2026-12-14T10:00:00Z",
    updatedAt: "2026-12-14T10:00:00Z",
  };
  let failPause = true;
  const changes: string[] = [];
  await page.route(/\/api\/pulse\/tasks(?:\/.*)?$/, async (route) => {
    const request = route.request();
    if (request.method() === "GET")
      return route.fulfill({ json: { tasks: [task] } });
    const path = new URL(request.url()).pathname;
    changes.push(request.method() + " " + path);
    if (path.endsWith("/disable")) {
      if (failPause) {
        failPause = false;
        return route.fulfill({
          status: 503,
          json: { error: "private failure" },
        });
      }
      task.enabled = false;
    } else if (path.endsWith("/enable")) task.enabled = true;
    else if (path.endsWith("/run-now"))
      Object.assign(task, {
        activeRunStatus: "running",
        activeRunId: "run-17",
      });
    else return route.fulfill({ status: 404 });
    return route.fulfill({ json: task });
  });
  await page.goto("/pulse");
  const pause = page.getByRole("button", { name: "Disable", exact: true });
  const resume = page.getByRole("button", { name: "Enable", exact: true });
  const run = page.getByRole("button", { name: "Run now", exact: true });
  await pause.press("Enter");
  await expect(
    page.getByRole("alert").filter({ hasText: "Could not pause" }),
  ).toBeVisible({ timeout: 4000 });
  await expect(page.getByText("private failure")).toHaveCount(0);
  await pause.press("Space");
  await expect(resume).toBeVisible();
  await expect(run).toBeDisabled();
  await expect(page.getByText("Could not pause", { exact: false })).toHaveCount(
    0,
  );
  await page.reload();
  await expect(run).toBeDisabled();
  await resume.press("Enter");
  await expect(run).toBeEnabled();
  await run.press("Enter");
  await expect(
    page.getByRole("progressbar", { name: "Local digest is running" }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Running…" })).toBeDisabled();
  await expect(
    page.getByRole("link", { name: "Durable run: run-17" }),
  ).toBeVisible();
  expect(changes).toEqual(
    ["disable", "disable", "enable", "run-now"].map(
      (action) => "POST /api/pulse/tasks/digest/" + action,
    ),
  );
});

test("specialist pause changes only its state and a team saves by membership", async ({
  page,
}) => {
  await useDesktop(page, "/specialists");
  const specialist = {
    id: 14,
    name: "reviewer",
    model: "fixture",
    provider: "local",
    baseURL: "http://localhost:8181/v1",
    apiKey: "[REDACTED]",
    paused: false,
    enableTools: true,
  };
  const updates: unknown[] = [];
  const teams: Record<string, unknown>[] = [];
  await page.route("**/api/specialists", (route) =>
    route.fulfill({ json: [specialist] }),
  );
  await page.route("**/api/specialists/defaults", (route) =>
    route.fulfill({ json: {} }),
  );
  await page.route("**/api/specialists/reviewer", (route) => {
    const req = route.request();
    const body = req.postDataJSON();
    updates.push([req.method(), body]);
    specialist.paused = body.paused;
    return route.fulfill({ status: 204 });
  });
  let retry = true;
  await page.route("**/api/teams", (route) => {
    if (route.request().method() === "GET")
      return route.fulfill({ json: teams });
    if (retry) {
      retry = false;
      return route.fulfill({ status: 503, json: { error: "private failure" } });
    }
    const team = route.request().postDataJSON();
    teams.push({ ...team, id: 7 });
    return route.fulfill({ json: teams[0] });
  });
  await page.goto("/specialists");
  const pause = page.getByRole("button", { name: "Pause specialist" });
  const resume = page.getByRole("button", { name: "Resume specialist" });
  await pause.press("Enter");
  await expect(resume).toBeVisible();
  expect(updates).toEqual([["PATCH", { id: 14, paused: true }]]);
  await resume.press("Enter");
  await expect(pause).toBeVisible();
  expect(updates[1]).toEqual(["PATCH", { id: 14, paused: false }]);
  await page.getByRole("button", { name: "New team" }).click();
  await page.locator("#team-name").fill("review");
  await page.locator("#team-description").fill("Local review");
  const orchestrator = page.getByRole("tab", {
    name: "Orchestrator",
    exact: true,
  });
  await page.getByRole("tab", { name: "Details", exact: true }).press("End");
  await page
    .getByRole("tab", { name: "Members", exact: true })
    .press("ArrowLeft");
  await expect(orchestrator).toBeFocused();
  await page.locator("#team-orchestrator-name").selectOption("reviewer");
  const save = page.getByRole("button", { name: "Save", exact: true });
  await save.click();
  await expect(
    page.getByRole("alert").filter({ hasText: "Could not save the team" }),
  ).toBeVisible();
  await expect(page.locator("#team-orchestrator-name")).toHaveValue("reviewer");
  await save.click();
  await expect.poll(() => teams.length).toBe(1);
  expect(teams[0]).toEqual({
    id: 7,
    name: "review",
    description: "Local review",
    orchestratorName: "reviewer",
    members: ["reviewer"],
  });
  await page.reload();
  await page.getByRole("tab", { name: /^Specialists/ }).press("ArrowRight");
  await expect(page.getByRole("tab", { name: /^Teams/ })).toBeFocused();
  await expect(
    page.getByRole("heading", { name: "review", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await expect(page.locator("#team-name")).toBeDisabled();
  await expect(page.locator("#team-description")).toHaveValue("Local review");
});

test("a context window survives a stale save and relaunch", async ({
  page,
}) => {
  const path = "/settings?section=llm";
  await useDesktop(page, path);
  const changes: unknown[] = [];
  let settingsRevision = 5;
  let models = { contextWindows: {}, defaultContextWindowTokens: 0 };
  await page.route("**/api/config/agentd", async (route) => {
    if (route.request().method() !== "GET") {
      const edit = route.request().postDataJSON();
      changes.push(edit);
      if (changes.length === 1) {
        settingsRevision++;
        return route.fulfill({
          status: 409,
          json: { error: "private-details" },
        });
      }
      models = edit.configPatch.models;
      settingsRevision++;
    }
    await route.fulfill({
      json: { settingsRevision, serverConfig: { models } },
    });
  });
  await page.goto(path);
  await page
    .getByRole("button", { name: "Add model", exact: true })
    .press("Enter");
  const name = page.getByLabel("Model 1", { exact: true });
  await expect(name).toBeFocused();
  await name.fill("local-model");
  await page.getByLabel("Window 1 in tokens").fill("65536");
  const save = page.getByRole("button", { name: "Save context windows" });
  await save.click();
  await expect(
    page.getByRole("alert").filter({ hasText: "Reload" }),
  ).toBeVisible();
  await expect(page.getByText("private-details")).toHaveCount(0);
  await expect(name).toHaveValue("local-model");
  await Promise.all([
    page.waitForResponse(
      (response) =>
        response.url().endsWith("/api/config/agentd") &&
        response.request().method() === "GET",
    ),
    page.getByRole("button", { name: "Reload", exact: true }).click(),
  ]);
  await expect(page.getByText("Loading configuration…")).toHaveCount(0);
  await expect(name).toHaveValue("local-model");
  await save.press("Enter");
  await expect(
    page.getByRole("status").filter({ hasText: "saved and active" }),
  ).toBeVisible();
  expect(changes).toEqual(
    [5, 6].map((settingsRevision) => ({
      settingsRevision,
      configPatch: {
        models: {
          defaultContextWindowTokens: 0,
          contextWindows: { "local-model": 65536 },
        },
      },
    })),
  );
  await page.reload();
  await expect(name).toHaveValue("local-model");
  await page.getByRole("button", { name: "Remove model 1" }).click();
  await save.click();
  await expect(
    page.getByRole("status").filter({ hasText: "saved and active" }),
  ).toBeVisible();
  expect(changes[2]).toEqual({
    settingsRevision: 7,
    configPatch: {
      models: { defaultContextWindowTokens: 0, contextWindows: {} },
    },
  });
});

test("vision settings bind the key to the chosen destination", async ({
  page,
}) => {
  const path = "/settings?section=llm";
  await useDesktop(page, path);
  let settingsRevision = 4;
  let imageTool = {
    baseURL: "https://previous.example/v1",
    model: "vision",
    apiKeySecret: "old-key",
  };
  const changes: unknown[] = [];
  await page.route("**/api/secrets", (route) =>
    route.fulfill({
      json: [
        { name: "old-key", hasValue: true },
        { name: "local-key", hasValue: true },
      ],
    }),
  );
  await page.route("**/api/config/agentd", async (route) => {
    if (route.request().method() !== "GET") {
      const edit = route.request().postDataJSON();
      changes.push(edit);
      imageTool = edit.configPatch.imageTool;
      settingsRevision++;
    }
    await route.fulfill({
      json: { settingsRevision, serverConfig: { imageTool } },
    });
  });
  await page.goto(path);
  const key = page.getByLabel("Image credential");
  const url = page.getByLabel("Image provider URL");
  await expect(key).toHaveValue("old-key");
  await url.fill("http://127.0.0.1:4012/v1");
  await expect(key).toHaveValue("");
  await key.selectOption("local-key");
  await page.getByRole("button", { name: "Save image settings" }).click();
  await expect
    .poll(() => changes)
    .toEqual([
      {
        settingsRevision: 4,
        configPatch: {
          imageTool: {
            baseURL: "http://127.0.0.1:4012/v1",
            model: "vision",
            apiKeySecret: "local-key",
          },
        },
      },
    ]);
  await page.reload();
  await expect(key).toHaveValue("local-key");
  await page
    .getByRole("button", { name: "Use chat provider and model" })
    .click();
  await expect(url).toHaveValue("");
  await expect(key).toBeDisabled();
  await page.getByRole("button", { name: "Save image settings" }).click();
  await expect
    .poll(() => changes[1])
    .toEqual({
      settingsRevision: 5,
      configPatch: { imageTool: { baseURL: "", model: "", apiKeySecret: "" } },
    });
});

test("Runtime saves tool defaults separately from code quality and workspace", async ({
  page,
}) => {
  const path = "/settings?section=runtime";
  await useDesktop(page, path);
  const changes: unknown[] = [];
  const toolDefaults = {
    enableTools: true,
    allowTools: ["help"],
    maxDiscoveredTools: 8,
  };
  const codeQA = {
    enabled: false,
    artifactDir: "reviews",
    maxConcurrentRuns: 2,
  };
  let settingsRevision = 8;
  await page.route("**/api/config/agentd", async (route) => {
    if (route.request().method() !== "GET") {
      changes.push(route.request().postDataJSON());
      settingsRevision++;
    }
    await route.fulfill({
      json: {
        settingsRevision,
        serverConfig: {
          ...toolDefaults,
          codeQA,
          systemPrompt: "obsolete",
          workdir: "legacy",
        },
      },
    });
  });
  await page.goto(path);
  await expect(page.locator('input[value="obsolete"]')).toHaveCount(0);
  await page.getByRole("button", { name: "Save Initial tools" }).click();
  await expect
    .poll(() => changes[0])
    .toEqual({ settingsRevision: 8, configPatch: { toolDefaults } });
  await page.getByRole("button", { name: "Save Code quality" }).click();
  await expect
    .poll(() => changes[1])
    .toEqual({ settingsRevision: 9, configPatch: { codeQA } });
});

test("desktop limits and reranking save only active edits", async ({
  page,
}) => {
  const path = "/settings?section=embeddings";
  await useDesktop(page, "/settings*");
  const changes: unknown[] = [];
  const values = {
    settingsRevision: 3,
    rerankApiKeySecret: "key",
    rerankBaseUrl: "https://previous.example",
    rerankModel: "ranker",
    agentRunTimeoutSeconds: 20,
  };
  await page.route("**/api/secrets", (route) =>
    route.fulfill({ json: [{ name: "key", hasValue: true }] }),
  );
  await page.route("**/api/config/agentd", async (route) => {
    if (route.request().method() !== "GET") {
      const edit = route.request().postDataJSON();
      changes.push(edit);
      Object.assign(values, edit);
      values.settingsRevision++;
    }
    await route.fulfill({ json: values });
  });
  await page.goto(path);
  const save = page.getByRole("button", { name: "Save Changes", exact: true });
  await expect(page.locator("#rerank-key")).toHaveCount(0);
  const credential = page.getByLabel("Reranking credential");
  await expect(credential).toHaveValue("key");
  await page.locator("#rerank-base").fill("https://rank.example");
  await expect(credential).toHaveValue("");
  await save.click();
  await expect
    .poll(() => changes[0])
    .toEqual({
      settingsRevision: 3,
      rerankBaseUrl: "https://rank.example",
      rerankApiKeySecret: "",
    });
  await page
    .getByRole("button", { name: "Timeouts & Safety", exact: true })
    .click();
  await expect(page).toHaveURL(/section=timeouts/);
  await page.locator("#timeout-agent").fill("31");
  await save.click();
  await expect
    .poll(() => changes[1])
    .toEqual({ settingsRevision: 4, agentRunTimeoutSeconds: 31 });
  await page.reload();
  await expect(page.locator("#timeout-agent")).toHaveValue("31");
});
