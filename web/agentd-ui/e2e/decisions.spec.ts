import { expect, test } from "./support/app";

test("keeps controls inside a narrow desktop window", async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1024 });
  await page.goto("/decisions");
  await expect(page.getByLabel("Model", { exact: true })).toHaveValue(
    "vllm-sr/d3-mini",
  );
  for (const control of [
    page.getByLabel("Question 1 type"),
    page.getByRole("button", { name: "Add question" }),
    page.getByTestId("decision-request"),
  ]) {
    const box = await control.boundingBox();
    expect(box).not.toBeNull();
    expect(box!.x + box!.width).toBeLessThanOrEqual(768);
  }
});

test.beforeEach(async ({ page }) => {
  await page.route("**/api/**", (route) => route.fulfill({ json: [] }));
  await page.route("**/api/setup/status", (route) =>
    route.fulfill({ json: { ready: true } }),
  );
  await page.route("**/api/me", (route) =>
    route.fulfill({ json: { name: "Operator" } }),
  );
  await page.route("**/api/secrets", (route) =>
    route.fulfill({ json: [{ name: "openai-key", hasValue: true }] }),
  );
  await page.route("**/api/decisions/defaults", (route) =>
    route.fulfill({
      json: [
        {
          protocol: "systemone",
          label: "Local d3",
          endpoint: "http://127.0.0.1:8899/v1/systemone",
          model: "vllm-sr/d3-mini",
        },
        {
          protocol: "openai",
          label: "OpenAI",
          endpoint: "https://api.openai.com/v1/decisions",
          model: "gpt-6-luna",
        },
      ],
    }),
  );
});

test("runs local decisions, inspects the exact sent request, and marks stale results", async ({
  page,
}) => {
  await page.route("**/api/decisions/run", async (route) => {
    const req = route.request().postDataJSON();
    expect(req.payload.questions.has_receipt.type).toBe("noul");
    expect(req.payload.questions.urgency.criteria).toHaveLength(3);
    await route.fulfill({
      json: {
        status: 200,
        elapsedMs: 312,
        body: {
          model: "d3-mini",
          usage: { input_tokens: 342 },
          answers: {
            route: {
              type: "choice",
              choice: "returns",
              confidence: 0.98,
              probabilities: { returns: 0.99, billing: 0.01 },
            },
            has_receipt: { type: "noul", noul: 0.97 },
          },
        },
      },
    });
  });
  await page.goto("/decisions");
  await expect(
    page
      .getByRole("main")
      .getByRole("heading", { name: "Decisions", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Run decision", exact: true }).click();
  await expect(page.getByText("HTTP 200")).toBeVisible();
  await expect(page.getByText("97.0% true", { exact: true })).toBeVisible();
  await page
    .getByLabel("State / context shared by every question")
    .fill("A different input");
  await expect(page.getByText("Inputs changed since this run")).toBeVisible();
  await page.getByRole("button", { name: "Sent request", exact: true }).click();
  await expect(page.getByTestId("decision-output-json")).toContainText(
    "The order arrived damaged",
  );
  await page.getByRole("button", { name: "Raw response", exact: true }).click();
  await expect(page.getByTestId("decision-output-json")).toContainText(
    '"noul": 0.97',
  );
});

test("switches protocols, uses a named secret, and displays provider errors", async ({
  page,
}) => {
  await page.route("**/api/decisions/run", async (route) => {
    const req = route.request().postDataJSON();
    expect(req.protocol).toBe("openai");
    expect(req.apiKeySecret).toBe("openai-key");
    expect(req.payload.questions[1].type).toBe("predicate");
    expect(req.payload.questions[0].choices[0].value).toBe("returns");
    await route.fulfill({
      json: {
        status: 403,
        elapsedMs: 80,
        body: {
          error: { message: "This model is not enabled for your account" },
        },
      },
    });
  });
  await page.goto("/decisions");
  await expect(page.getByLabel("Model", { exact: true })).toHaveValue(
    "vllm-sr/d3-mini",
  );
  await page.getByLabel("Protocol", { exact: true }).selectOption("openai");
  await page.getByLabel("API key secret").selectOption("openai-key");
  await page.getByRole("button", { name: "Run decision", exact: true }).click();
  await expect(page.getByText("HTTP 403")).toBeVisible();
  await expect(page.getByTestId("decision-output-json")).toContainText(
    "not enabled for your account",
  );
  await page.getByLabel("Protocol", { exact: true }).selectOption("systemone");
  await expect(page.getByLabel("API key secret")).toHaveValue("");
});

test("preselects the secret saved with the default endpoint and drops it elsewhere", async ({
  page,
}) => {
  const endpoint = "https://hosted.example/v1/decisions";
  await page.route("**/api/decisions/defaults", (route) =>
    route.fulfill({
      json: [
        {
          protocol: "openai",
          label: "OpenAI",
          endpoint,
          model: "hosted-model",
          apiKeySecret: "openai-key",
        },
        {
          protocol: "systemone",
          label: "Local d3",
          endpoint: "http://127.0.0.1:8899/v1/systemone",
          model: "vllm-sr/d3-mini",
        },
      ],
    }),
  );
  await page.goto("/decisions");
  const secret = page.getByLabel("API key secret");
  const url = page.getByLabel("Decision endpoint");
  await expect(secret).toHaveValue("openai-key");
  await url.fill("https://other.example/v1/decisions");
  await expect(secret).toHaveValue("");
  await url.fill(endpoint);
  await expect(secret).toHaveValue("openai-key");
  await page.getByLabel("Protocol", { exact: true }).selectOption("systemone");
  await expect(secret).toHaveValue("");
});

test("saves an API key secret with the Decisions defaults", async ({
  page,
}) => {
  const decisions = {
    endpoint: "https://hosted.example/v1/decisions",
    model: "hosted-model",
    apiKeySecret: "",
  };
  let saved: unknown;
  await page.route("**/api/config/agentd", (route) => {
    if (route.request().method() !== "GET")
      saved = route.request().postDataJSON().configPatch;
    return route.fulfill({
      json: { settingsRevision: 1, serverConfig: { decisions } },
    });
  });
  await page.goto("/settings?section=decisions");
  await page
    .getByLabel(/Named secret for Api Key Secret/i)
    .selectOption("openai-key");
  await page.getByRole("button", { name: "Save Decisions" }).click();
  await expect
    .poll(() => saved)
    .toEqual({ decisions: { ...decisions, apiKeySecret: "openai-key" } });
});
