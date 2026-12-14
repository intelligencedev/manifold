import { expect, test } from "./support/app";

test("configures a MASS shadow experiment and inspects paired evidence", async ({
  page,
}) => {
  const config = {
    mode: "off",
    protocol: "systemone",
    endpoint: "http://127.0.0.1:8899/v1/systemone",
    model: "vllm-sr/d3-mini",
    timeoutSeconds: 30,
    maxComparisons: 50,
    maxInputBytes: 10000,
  };
  const study = {
    id: "shadow-study",
    task: { id: "t", prompt: "Compare evidence for a research claim" },
    generation: 0,
    iteration: 1,
    models: {},
    budget: { spentTokens: 800, spentCostUsd: 0 },
    decision: config,
    feedback: [],
  };
  await page.route("**/api/**", (route) => route.fulfill({ json: [] }));
  await page.route("**/api/setup/status", (route) =>
    route.fulfill({ json: { ready: true } }),
  );
  await page.route("**/api/me", (route) =>
    route.fulfill({ json: { name: "Operator" } }),
  );
  await page.route("**/api/mass/defaults", (route) =>
    route.fulfill({
      json: { config: { decision: config }, phases: ["search", "rank"] },
    }),
  );
  await page.route("**/api/mass/studies", (route) =>
    route.fulfill({ json: { studies: [study] } }),
  );
  await page.route("**/api/mass/studies/shadow-study", (route) =>
    route.fulfill({
      json: {
        study,
        report: {
          iterations: 1,
          championWins: 0,
          judgeAgreement: 0,
          budgetSpentTokens: 800,
        },
      },
    }),
  );
  await page.route("**/api/decisions/defaults", (route) =>
    route.fulfill({ json: [{ ...config, label: "Local d3" }] }),
  );
  await page.route("**/api/mass/studies/shadow-study/events", (route) =>
    route.fulfill({
      json: {
        feedback: [],
        judgments: [
          {
            id: "j",
            createdAt: "2026-10-12T14:00:00Z",
            preference: {
              winner: "B",
              rationale: "B supports its claims with evidence.",
            },
            decision: {
              stage: "rank",
              status: "ok",
              config: { ...config, mode: "shadow" },
              winner: "A",
              probability: 0.85,
              primaryMs: 2200,
              elapsedMs: 145,
              inputBytes: 345,
              request: {
                state:
                  "Task: compare evidence. Workspace A: unsupported claim. Workspace B: measured result.",
              },
              response: { answers: { preference: { choice: "A" } } },
            },
          },
        ],
      },
    }),
  );
  await page.route(
    "**/api/mass/studies/shadow-study/decision",
    async (route) => {
      const payload = route.request().postDataJSON();
      expect(payload.mode).toBe("shadow");
      study.decision = payload;
      await route.fulfill({ json: payload });
    },
  );
  await page.goto("/mass");
  await page.getByRole("button", { name: /shadow-study/ }).click();
  await page
    .getByRole("combobox", { name: "Mode", exact: true })
    .selectOption("shadow");
  await page.getByRole("button", { name: "Save experiment settings" }).click();
  await expect(
    page.getByText("Settings saved.", { exact: false }),
  ).toBeVisible();
  await page.getByText(/rank · vllm-sr\/d3-mini/).click();
  await expect(
    page.getByText("Control feedback: B supports its claims with evidence."),
  ).toBeVisible();
  await page.getByText("Configuration and exact request / response").click();
  await expect(
    page.getByText(/Workspace A: unsupported claim/, { exact: false }),
  ).toBeVisible();
  await page.screenshot({
    path: test.info().outputPath("mass-decision-shadow.png"),
    fullPage: true,
  });
});

test("displays the model-free plan and stage results in the active MASS study", async ({
  page,
}) => {
  const config = {
    mode: "off",
    protocol: "systemone",
    endpoint: "http://127.0.0.1:8899/v1/systemone",
    model: "vllm-sr/d3-mini",
    timeoutSeconds: 30,
    maxComparisons: 50,
    maxInputBytes: 10000,
  };
  const study = {
    id: "shadow-study",
    task: { id: "t", prompt: "Compare evidence for a research claim" },
    generation: 0,
    iteration: 1,
    models: {},
    budget: { spentTokens: 800, spentCostUsd: 0 },
    decision: config,
    feedback: [],
  };
  await page.route("**/api/**", (route) => route.fulfill({ json: [] }));
  await page.route("**/api/setup/status", (route) =>
    route.fulfill({ json: { ready: true } }),
  );
  await page.route("**/api/me", (route) =>
    route.fulfill({ json: { name: "Operator" } }),
  );
  let phase = "";
  const stages = [
    "plan",
    "search",
    "collect",
    "rank",
    "select",
    "render",
    "export",
    "report",
  ];
  const results: Record<string, unknown> = {
    plan: {
      searchRuns: 16,
      searchComparisons: 96,
      collectRuns: 18,
      rankPairs: 153,
      selectedTrain: 15,
      selectedVal: 1,
    },
    search: { reason: "limit" },
    collect: [{}, {}],
    rank: [{}],
    select: { train: [{}], val: [{}] },
    render: { train: 1, val: 1 },
    export: { trainExamples: 1, valExamples: 1 },
    report: { collectedRuns: 2 },
  };
  await page.route("**/api/mass/defaults", (route) =>
    route.fulfill({ json: { config: { decision: config }, phases: stages } }),
  );
  await page.route("**/api/mass/studies", (route) =>
    route.fulfill({ json: { studies: [study] } }),
  );
  await page.route("**/api/mass/studies/shadow-study", (route) =>
    route.fulfill({
      json: {
        study,
        report: {
          iterations: 1,
          championWins: 0,
          judgeAgreement: 0,
          budgetSpentTokens: 800,
        },
        lastPhase: phase,
        lastResult: results[phase],
      },
    }),
  );
  await page.route("**/api/mass/studies/shadow-study/advance?*", (route) => {
    phase = new URL(route.request().url()).searchParams.get("phase") ?? "";
    return route.fulfill({ json: { phase, result: results[phase] } });
  });
  await page.goto("/mass");
  for (const stage of stages) {
    await page.getByRole("button", { name: stage, exact: true }).click();
    const result = page.getByRole("status", { name: "Stage result" });
    await expect(result.locator("strong")).toHaveText(stage);
    if (stage === "plan") {
      await expect(result).toContainText("153 ranking pairs");
      await expect(result).toContainText("No model calls");
    }
    if (stage === "render")
      await expect(result).toContainText("1 training and 1 validation");
    expect(phase).toBe(stage);
  }
});
