import { pageFixture, snapshotFixture } from "../tests/fixtures/diagnostics";
import type { Page } from "@playwright/test";
import { expect, test } from "./support/app";
import { useDesktop } from "./support/native";

const storageKey = "overview-dashboard-layout";

async function dashboard(page: Page) {
  await expect(
    page.getByRole("button", { name: "Dashboard", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator("[data-panel]")).toHaveCount(8);
  await page.evaluate(() => document.fonts.ready);
  return page.locator("[data-panel]").evaluateAll((panels) =>
    panels.map((panel) => {
      const { x, y, width, height } = panel.getBoundingClientRect();
      return { x, y, width, height };
    }),
  );
}

test("legacy coordinates, drag, refresh and reopening leave the desktop layout fixed", async ({
  page,
  context,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await context.route("**/api/diagnostics/overview**", (route) =>
    route.fulfill({ json: snapshotFixture() }),
  );
  await context.route("**/api/diagnostics/events**", (route) =>
    route.fulfill({ json: pageFixture() }),
  );
  const url = "/overview?tab=customize";
  await page.goto(url);
  await expect(page.locator(".summary dd span:first-child")).toHaveText([
    "36",
    "90.9%",
    "1.5 s",
    "120",
  ]);
  await expect(page.locator("[data-panel=runs] tbody tr")).toHaveCount(6);
  await expect(page.locator("[data-panel=runs]")).not.toContainText(
    "private prompt marker",
  );
  const original = await dashboard(page);
  const [chart, agents, traces, tokens] = original;
  expect(chart.y).toBe(agents.y);
  expect(chart.width).toBeGreaterThan(agents.width);
  expect(traces.y).toBe(tokens.y);
  expect(traces.width).toBeCloseTo(tokens.width, 0);
  for (const [x, y] of [
    [chart.x + 32, chart.y + 24],
    [chart.x + chart.width - 4, chart.y + chart.height - 4],
  ]) {
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 90, y + 60, { steps: 8 });
    await page.mouse.up();
    expect(await dashboard(page)).toEqual(original);
  }
  const legacy = '[{"i":"logs","x":0,"y":0,"w":12,"h":100}]';
  await page.evaluate(
    ([key, value]) => localStorage.setItem(key, value),
    [storageKey, legacy],
  );
  await page.reload();
  await expect(page.locator("[data-panel=runs] tbody tr")).toHaveCount(6);
  expect(await dashboard(page)).toEqual(original);
  await page.close();
  const reopened = await context.newPage();
  await reopened.setViewportSize({ width: 1440, height: 900 });
  await reopened.goto(url);
  await expect(reopened.locator("[data-panel=runs] tbody tr")).toHaveCount(6);
  expect(await dashboard(reopened)).toEqual(original);
  expect(
    await reopened.evaluate((key) => localStorage.getItem(key), storageKey),
  ).toBe(legacy);
});

test("keyboard navigation and deep links preserve unrelated query parameters", async ({
  page,
  browserName,
}) => {
  // macOS WebKit uses Option+Tab to include buttons in keyboard traversal.
  const tab =
    browserName === "webkit" && process.platform === "darwin"
      ? "Alt+Tab"
      : "Tab";
  await page.goto("/overview?tab=memory&scope=local");
  await expect(
    page.getByRole("heading", { name: "Memory Command Center" }),
  ).toBeVisible();
  const nav = page.getByRole("navigation", { name: "Overview sections" });
  await nav.getByRole("button", { name: "Memory" }).focus();
  await page.keyboard.press(tab);
  await expect(nav.getByRole("button", { name: "Queue Ops" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/tab=queue-ops/);
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Queue Operations" }),
  ).toBeVisible();
  await nav.getByRole("button", { name: "Dashboard" }).press("Space");
  await expect(page).toHaveURL(/\/overview\?scope=local$/);
  await dashboard(page);
  const range = page.getByRole("combobox", { name: "Time range" });
  await nav.getByRole("button", { name: "Queue Ops" }).focus();
  await page.keyboard.press(tab);
  await expect(range).toBeFocused();
  await range.selectOption("7d");
  await expect(page.locator(".summary")).toContainText("Last 7d");
});

test("compact columns follow the available width with the sidebar open", async ({
  page,
}) => {
  await page.setViewportSize({ width: 900, height: 640 });
  await page.goto("/overview");
  await page.getByRole("button", { name: "Expand sidebar" }).click();
  await expect
    .poll(
      async () => new Set((await dashboard(page)).map((panel) => panel.x)).size,
    )
    .toBe(1);
  const panels = await dashboard(page);
  expect(
    panels.every(
      (box, i) => i === 0 || box.y >= panels[i - 1].y + panels[i - 1].height,
    ),
  ).toBe(true);
  const columns = () =>
    page
      .locator(".summary > div")
      .evaluateAll(
        (tiles) =>
          new Set(tiles.map((el) => el.getBoundingClientRect().left)).size,
      );
  await expect.poll(columns).toBe(2);
  await page.setViewportSize({ width: 520, height: 640 });
  await expect.poll(columns).toBe(1);
  expect(
    await page
      .locator(".overview")
      .evaluate((el) => el.scrollWidth - el.clientWidth),
  ).toBeLessThanOrEqual(1);
});

test("keyboard opens exact values and run detail, then returns to the same row", async ({
  page,
  context,
}) => {
  await context.route("**/api/diagnostics/overview**", (route) =>
    route.fulfill({ json: snapshotFixture() }),
  );
  await context.route("**/api/diagnostics/events**", (route) =>
    route.fulfill({ json: pageFixture() }),
  );
  await page.goto("/overview");
  const outcomes = page.locator("[data-panel=outcomes]");
  await outcomes.getByRole("button", { name: "Data table" }).press("Enter");
  await expect(outcomes.getByRole("table")).toBeVisible();
  await expect(
    outcomes.getByRole("columnheader", { name: "Minutes recorded" }),
  ).toBeVisible();
  await expect(
    outcomes.getByRole("cell", { name: "0 of 30", exact: true }),
  ).toHaveCount(1);
  await expect(
    outcomes.getByRole("cell", { name: "30 of 30", exact: true }),
  ).toHaveCount(47);
  await expect(page.locator("[data-panel=diagnostics]")).toContainText(
    "Recorder active in 1,410 of 1,440 minutes",
  );
  await outcomes.getByRole("button", { name: "Chart" }).press("Enter");
  const row = page.locator("[data-panel=runs] tbody button").first();
  await row.focus();
  await row.press("Enter");
  await expect(page.getByRole("dialog", { name: "Run details" })).toBeVisible();
  await expect(page.getByRole("dialog")).not.toContainText(
    "private prompt marker",
  );
  await page.keyboard.press("Escape");
  await expect(row).toBeFocused();
});

test("browser activity opens by keyboard, preserves layout and returns focus", async ({
  page,
  context,
}) => {
  await context.route("**/api/diagnostics/overview**", (route) =>
    route.fulfill({ json: snapshotFixture() }),
  );
  await context.route("**/api/diagnostics/events**", (route) =>
    route.fulfill({ json: pageFixture() }),
  );
  await page.goto("/overview");
  const trigger = page.getByRole("button", { name: "Browser activity" });
  await trigger.scrollIntoViewIfNeeded();
  await trigger.focus();
  const original = await dashboard(page);
  const popup = page.getByRole("dialog", { name: "Browser activity" });
  await trigger.press("Enter");
  await expect(popup).toBeVisible();
  await expect(popup).toContainText("Chrome · read");
  await page.keyboard.press("Escape");
  await expect(popup).not.toBeVisible();
  await expect(trigger).toBeFocused();
  expect(await dashboard(page)).toEqual(original);
  await trigger.press("Enter");
  await popup.getByRole("button", { name: "Close" }).click();
  await expect(popup).not.toBeVisible();
});

const reviewSizes = [
  { width: 900, height: 640, theme: "orbital-cobalt", scale: 1 },
  { width: 1280, height: 800, theme: "orbital-ceramic", scale: 1.25 },
  { width: 1440, height: 900, theme: "orbital-cobalt", scale: 2 },
  { width: 1920, height: 1080, theme: "orbital-ceramic", scale: 1 },
];
for (const { width, height, theme, scale } of reviewSizes) {
  test(
    "summary and panels reflow at " +
      width +
      "x" +
      height +
      " with " +
      Math.round(100 * scale) +
      "% text",
    async ({ page, context }) => {
      const fixture = snapshotFixture();
      fixture.activeRuns = 1;
      fixture.runs = {
        ended: 12,
        success: 8,
        failed: 1,
        timeout: 1,
        cancelled: 2,
      };
      fixture.successRate = 0.8;
      fixture.measured = {
        attempts: 2,
        input: 140,
        output: 30,
        cached: 0,
        reasoning: 0,
      };
      fixture.missingUsage = 1;
      fixture.points[47]!.runs = fixture.runs;
      await context.route("**/api/diagnostics/overview**", (route) =>
        route.fulfill({ json: fixture }),
      );
      await context.route("**/api/diagnostics/events**", (route) =>
        route.fulfill({ json: pageFixture() }),
      );
      await page.setViewportSize({ width, height });
      await page.goto("/overview?uiTheme=" + theme);
      await page.addStyleTag({
        content: "html { font-size:" + scale * 100 + "% !important; }",
      });
      await expect(page.locator(".summary")).toContainText("1 active now");
      await expect(page.locator(".summary dd span:first-child")).toHaveText([
        "12",
        "80%",
        "1.5 s",
        "170",
      ]);
      for (let i = 0; i < 2; i++) {
        await dashboard(page);
        const overflow = () =>
          page
            .locator(".overview,.summary,.summary > div,.dashboard")
            .evaluateAll((nodes) =>
              Math.max(...nodes.map((n) => n.scrollWidth - n.clientWidth)),
            );
        await expect.poll(overflow).toBeLessThanOrEqual(1);
        if (!i)
          await page
            .getByRole("button", { name: /^(Expand|Collapse) sidebar$/ })
            .click();
      }
    },
  );
}

test("inspecting a retry keeps the run filter and never replays work", async ({
  page,
  context,
}) => {
  const visited: string[] = [];
  await context.route("**/api/diagnostics/overview**", (route) =>
    route.fulfill({ json: snapshotFixture() }),
  );
  await context.route("**/api/diagnostics/events**", (route) => {
    const req = route.request();
    const params = new URL(req.url()).searchParams;
    if (!params.has("run")) return route.fulfill({ json: pageFixture() });
    const prior = params.get("cursor");
    visited.push([req.method(), params.get("run"), prior].join("/"));
    const sample = pageFixture().events[0]!;
    return route.fulfill({
      json: {
        events: prior
          ? [{ ...sample, message: "Run accepted.", event: "run.started" }]
          : [
              {
                ...sample,
                event: "provider.attempt.ended",
                message: "Provider attempt ended.",
                provider_try: 2,
                usage_state: "unavailable",
                span_id: "child",
                parent_span_id: "root",
                level: "warn",
                component: "llm",
                recovery_action: "open_model_settings",
              },
              {
                ...sample,
                event_id: "ev_parent",
                event: "run.started",
                message: "Run accepted.",
                span_id: "root",
              },
            ],
        partial: false,
        next: prior ? undefined : "page-2",
      },
    });
  });
  await page.goto("/overview");
  const row = page.locator("[data-panel=runs] tbody button").first();
  await row.focus();
  await row.press("Enter");
  const inspector = page.getByRole("dialog", { name: "Run details" });
  await inspector.getByLabel("Inspect span").selectOption({ label: "Span 2" });
  await expect(inspector.getByRole("listitem")).toHaveCount(1);
  await expect(inspector).toContainText("Usage unavailable");
  await expect(inspector).toContainText("Try 2");
  await inspector.getByText("Log entry", { exact: true }).press("Enter");
  await expect(
    inspector.getByText(/warn llm provider\.attempt\.ended/),
  ).toBeVisible();
  await expect(inspector).not.toContainText("private prompt marker");
  await inspector.getByRole("button", { name: "Older events" }).press("Enter");
  await expect(inspector).toContainText("Run accepted.");
  await expect(inspector).not.toContainText("Try 2");
  expect(visited).toEqual(["GET/run_0/", "GET/run_0/page-2"]);
  await page.keyboard.press("Escape");
  await expect(row).toBeFocused();
});

test("a failure warning opens the filtered list and preserves the window", async ({
  page,
  context,
}) => {
  await context.route("**/api/diagnostics/overview**", (route) =>
    route.fulfill({ json: snapshotFixture() }),
  );
  await context.route("**/api/diagnostics/events**", (route) => {
    const params = new URL(route.request().url()).searchParams;
    const result = pageFixture();
    if (
      params.get("outcome") === "failed" &&
      params.get("window") === "24h" &&
      !params.has("cursor")
    )
      result.events = result.events
        .slice(0, 2)
        .map((event) => ({ ...event, outcome: "failed" }));
    return route.fulfill({ json: result });
  });
  await page.goto("/overview");
  const filter = page.getByRole("combobox", { name: "Filter recent runs" });
  const rows = page.locator("[data-panel=runs] tbody tr");
  await expect(rows).toHaveCount(6);
  await page.getByRole("button", { name: /2 failed runs/ }).press("Enter");
  await expect(filter).toBeFocused();
  await expect(filter).toHaveValue("failed");
  await expect(rows).toHaveCount(2);
  await filter.selectOption("");
  await expect(rows).toHaveCount(6);
});

test("desktop pricing opens from Overview and saves explicit rates", async ({
  page,
}) => {
  await useDesktop(page, "/overview");
  await page.route("**/api/diagnostics/overview**", (route) =>
    route.fulfill({ json: snapshotFixture() }),
  );
  await page.route("**/api/settings/logging", (route) =>
    route.fulfill({ json: { revision: 3, level: "info" } }),
  );
  const saved: unknown[] = [];
  await page.route("**/api/settings/pricing", (route) => {
    if (route.request().method() === "GET")
      return route.fulfill({ json: { revision: 3, rules: [] } });
    const body = route.request().postDataJSON();
    saved.push(body);
    return route.fulfill({ json: { revision: 4, rules: body.rules } });
  });
  await page.goto("/overview");
  await page
    .getByRole("button", { name: /Configure API rates/ })
    .press("Enter");
  const region = page.getByRole("region", { name: "API cost estimates" });
  await region.getByRole("button", { name: "Add rate" }).press("Enter");
  await region.getByLabel("Exact model ID").fill("fixture");
  await region.getByLabel("Effective from").fill("2025-01-01");
  await region.getByLabel("Currency").fill("usd");
  await region.getByLabel("Input", { exact: true }).fill("2.25");
  await region.getByLabel("Output", { exact: true }).fill("5");
  await region.getByRole("button", { name: "Save rates" }).press("Enter");
  await expect(region.getByRole("status")).toHaveText("Rates saved");
  expect(saved).toEqual([
    {
      revision: 3,
      rules: [
        {
          provider: "openai",
          model: "fixture",
          from: "2025-01-01",
          currency: "USD",
          input: 2.25,
          output: 5,
        },
      ],
    },
  ]);
});

test("app activity keeps startup samples distinct from host actions", async ({
  page,
  context,
}) => {
  const fixture = snapshotFixture();
  fixture.host = {
    sampledAt: "2026-01-01T12:30:00Z",
    residentBytes: 328 * 2 ** 20,
    heapBytes: 64 * 2 ** 20,
    goroutines: 79,
    lastGCPauseSeconds: 0.000045,
    profileFreeBytes: 0,
  };
  fixture.lifecycle = {
    starts: 6,
    launches: { ended: 5, success: 4, failed: 1, cancelled: 0, timeout: 0 },
    startup: { samples: 4, medianSeconds: 1.25, p95Seconds: null },
    shows: 12,
    hides: 7,
    handoffs: 3,
    trayFailures: 1,
    sleeps: 2,
    wakes: 3,
    shutdownsStarted: 4,
  };
  await context.route("**/api/diagnostics/overview**", (route) =>
    route.fulfill({ json: fixture }),
  );
  await context.route("**/api/diagnostics/events**", (route) =>
    route.fulfill({ json: pageFixture() }),
  );
  await page.setViewportSize({ width: 900, height: 720 });
  await page.goto("/overview");
  const button = page.getByRole("button", {
    name: "App activity",
    exact: true,
  });
  await button.press("Enter");
  const panel = page.getByRole("region", { name: "App activity" });
  await expect(panel).toContainText("1.25 s");
  await expect(panel).toContainText("4 startup samples");
  const host = page.getByRole("region", { name: "Current resources" });
  await expect(host).toContainText("328.0 MiB");
  await expect(host).toContainText("0.045 ms");
  await expect(host).toContainText("0 B");
  await expect(panel).toContainText("Partial history");
  await expect(
    panel.getByText("Show or focus", { exact: true }).locator(".."),
  ).toContainText("12");
  await expect(
    panel.getByText("Shutdown requests", { exact: true }).locator(".."),
  ).toContainText("4");
  await expect(panel).not.toContainText("0 s");
  expect(
    await panel.evaluate((el) => el.scrollWidth - el.clientWidth),
  ).toBeLessThanOrEqual(1);
  await button.press("Space");
  await expect(panel).toHaveCount(0);
  await expect(button).toBeFocused();
});
