import { expect, test } from "./support/app";

const richReply = [
  "Here are all rich blocks with [a link][docs]:",
  "",
  "```mermaid",
  "flowchart LR",
  "  Client --> API --> DB",
  "```",
  "",
  "```svg",
  '<svg viewBox="0 0 120 60"><title>Status badge</title><style>rect{fill:#2563eb}</style><rect width="120" height="60" rx="8"/><text x="16" y="36" fill="#fff">Ready</text></svg>',
  "```",
  "",
  "```html-preview",
  '<style>.card{padding:8px;border:1px solid #444}</style><div class="card">Static preview <a href="https://example.org/spec">Spec</a></div><script>window.__escaped=true</script><img src="https://tracking.invalid/pixel.png">',
  "```",
  "",
  "```html",
  "<div>Raw HTML source block</div>",
  "```",
  "",
  "```html-app",
  '<title>Click Counter</title><h1>Click Counter</h1><button id="inc" type="button">Count: 0</button><script>let n=0;const b=document.getElementById("inc");b.addEventListener("click",()=>{n++;b.textContent="Count: "+n;});</script>',
  "```",
  "",
  "[docs]: https://example.org/docs",
].join("\n");

test("renders Mermaid, SVG, HTML preview, source toggle, lightbox, and interactive Artifact pane without escaping CSP", async ({
  page,
}) => {
  const session = {
    id: "rich-demo",
    name: "Rich Demo",
    createdAt: "2026-01-01",
    updatedAt: "2026-01-01",
  };

  await page.route("**/api/chat/sessions", (route) =>
    route.fulfill({ json: [session] }),
  );
  await page.route("**/api/chat/sessions/rich-demo/messages**", (route) =>
    route.fulfill({
      json: [
        {
          id: "m-user",
          role: "user",
          content: "Show rich blocks",
          createdAt: "2026-01-01T00:00:00Z",
        },
        {
          id: "m-assistant",
          role: "assistant",
          content: richReply,
          createdAt: "2026-01-01T00:00:01Z",
        },
      ],
    }),
  );

  await page.goto("/chat?session=rich-demo");

  const response = page.locator('[data-response-id="m-assistant"]');
  await expect(response).toBeVisible();

  // Reference link defined after all blocks resolves in opening prose
  await expect(
    response.locator('a[href="https://example.org/docs"]'),
  ).toHaveText("a link");

  // Mermaid and SVG render as isolated blob: <img> elements
  const blobImages = response.locator('img[src^="blob:"]');
  await expect(blobImages).toHaveCount(2);

  // Static HTML preview runs with allow-same-origin ONLY (no allow-scripts) and shows script notice + external link below
  const previewFrame = response.locator("iframe").first();
  await expect(previewFrame).toBeVisible();
  expect(await previewFrame.getAttribute("sandbox")).toBe("allow-same-origin");
  await expect(response).toContainText(
    "This page has a script. Manifold did not run it.",
  );
  await expect(
    response.locator('a[href="https://example.org/spec"]'),
  ).toBeVisible();

  // Source toggle works on SVG / Mermaid block
  const sourceButtons = response.getByRole("button", { name: "Source" });
  await sourceButtons.first().click();
  await expect(response).toContainText("flowchart LR");

  // Lightbox ("Open larger") opens native <dialog>
  await response.getByRole("button", { name: "Open larger" }).first().click();
  const dialog = page.locator("dialog[open]");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);

  // Interactive html-app renders as an Artifact card and opens the Claude-style side pane
  await expect(response).toContainText("Click Counter");
  await response.getByRole("button", { name: "Open Artifact" }).click();

  const pane = page.locator("#chat-artifact-pane");
  await expect(pane).toBeVisible();

  // Verify strict sandbox invariant: allow-scripts WITHOUT allow-same-origin
  const artifactIframe = pane.locator("iframe");
  await expect(artifactIframe).toBeVisible();
  const artifactSandbox = (await artifactIframe.getAttribute("sandbox")) || "";
  expect(artifactSandbox).toContain("allow-scripts");
  expect(artifactSandbox).not.toContain("allow-same-origin");

  // Verify interactive JavaScript actually runs inside the sandbox
  const frameLoc = pane.frameLocator("iframe");
  const counterBtn = frameLoc.locator("#inc");
  await expect(counterBtn).toHaveText("Count: 0");
  await counterBtn.click();
  await expect(counterBtn).toHaveText("Count: 1");

  // Stop button immediately terminates the iframe
  await pane.getByRole("button", { name: "Stop" }).click();
  await expect(pane.locator("iframe")).toHaveCount(0);
  await expect(pane).toContainText("Interactive artifact stopped");

  // Code toggle shows source
  await pane.getByRole("button", { name: "Code", exact: true }).click();
  await expect(pane.locator("pre code")).toContainText("Click Counter");

  // Reloading the page preserves all rendered blocks cleanly
  await page.reload();
  await expect(
    page.locator('[data-response-id="m-assistant"] img[src^="blob:"]'),
  ).toHaveCount(2);

  // Main page was never compromised by the inline script
  expect(
    await page.evaluate(() => (window as unknown as Record<string, unknown>).__escaped),
  ).toBeUndefined();
});
