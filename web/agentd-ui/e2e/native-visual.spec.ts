import type { Page } from "@playwright/test";
import { expect, test } from "./support/app";

const routedViews = [
  "/chat",
  "/overview",
  "/projects",
  "/specialists",
  "/realtime",
  "/pulse",
  "/playground/prompts",
  "/playground/datasets",
  "/playground/experiments",
  "/flow",
  "/durable",
  "/codeqa",
  "/beliefs",
  "/settings",
] as const;

const desktopViewports = [
  { width: 1024, height: 768 },
  { width: 1280, height: 800 },
  { width: 1440, height: 900 },
  { width: 1728, height: 1117 },
] as const;

async function stabilize(page: Page, theme = "orbital-cobalt") {
  await page.addInitScript((selectedTheme) => {
    window.localStorage.setItem("agentd.ui.theme-choice", selectedTheme);
  }, theme);
  await page.addInitScript(() => {
    document.addEventListener("DOMContentLoaded", () => {
      const style = document.createElement("style");
      style.textContent = `
        *, *::before, *::after {
          animation: none !important;
          caret-color: transparent !important;
          transition: none !important;
        }
      `;
      document.head.append(style);
    });
  });
}

test.describe("native-quality shell", () => {
  for (const route of routedViews) {
    for (const size of desktopViewports) {
      test(`${route} fits at ${size.width}x${size.height}`, async ({
        page,
      }) => {
        await page.setViewportSize(size);
        await stabilize(page);
        await page.goto(route);
        await expect(page.locator("[data-host='web']")).toBeVisible();

        const overflow = await page.evaluate(() => ({
          document: document.documentElement.scrollWidth - window.innerWidth,
          body: document.body.scrollWidth - window.innerWidth,
        }));
        expect(overflow.document).toBeLessThanOrEqual(1);
        expect(overflow.body).toBeLessThanOrEqual(1);
      });
    }
  }

  for (const size of desktopViewports) {
    for (const theme of [
      "orbital-cobalt",
      "orbital-ceramic",
      "desert-night",
    ] as const) {
      test(`chat pane ownership at ${size.width}x${size.height} in ${theme}`, async ({
        page,
      }) => {
        await page.setViewportSize(size);
        await stabilize(page, theme);
        await page.goto(`/chat?uiTheme=${theme}`);

        await expect(page.locator(".chat-pane")).toBeVisible();
        // Conversations live in the sidebar, which starts collapsed in a
        // window up to 1100px wide and opens on request.
        const conversations = page.locator(".chat-session-panel");
        if (size.width <= 1100) {
          await expect(conversations).toBeHidden();
          await page.getByRole("button", { name: "Expand sidebar" }).click();
        }
        await expect(conversations).toBeVisible();
        if (size.width <= 1320) {
          await expect(page.locator(".chat-participants-panel")).toBeHidden();
        } else {
          await expect(page.locator(".chat-participants-panel")).toBeVisible();
        }
        await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      });
    }
  }

  test("System appearance follows the operating-system preference", async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: "light" });
    await stabilize(page, "system");
    await page.goto("/chat");
    await expect(page.locator("html")).toHaveAttribute(
      "data-theme",
      "orbital-ceramic",
    );
  });

  for (const fixture of [
    {
      name: "chat-night-1440",
      route: "/chat",
      theme: "orbital-cobalt",
      size: { width: 1440, height: 900 },
    },
    {
      name: "chat-paper-1024",
      route: "/chat",
      theme: "orbital-ceramic",
      size: { width: 1024, height: 768 },
    },
    {
      name: "projects-night-1024",
      route: "/projects",
      theme: "orbital-cobalt",
      size: { width: 1024, height: 768 },
    },
    {
      name: "settings-models-1024",
      route: "/settings?section=llm",
      theme: "orbital-cobalt",
      size: { width: 1024, height: 768 },
    },
    {
      name: "settings-paper-1440",
      route: "/settings",
      theme: "orbital-ceramic",
      size: { width: 1440, height: 900 },
    },
  ] as const) {
    test(`visual fixture ${fixture.name}`, async ({ page }) => {
      await page.setViewportSize(fixture.size);
      await stabilize(page, fixture.theme);
      const separator = fixture.route.includes("?") ? "&" : "?";
      await page.goto(`${fixture.route}${separator}uiTheme=${fixture.theme}`);
      if (fixture.name === "settings-models-1024") {
        await expect(page.getByRole("group", { name: "Primary model" })).toBeVisible();
      }
      await expect(page.locator("[data-host='web']")).toBeVisible();
      await page.waitForLoadState("networkidle");
      await expect(page).toHaveScreenshot(`${fixture.name}.png`, {
        animations: "disabled",
        fullPage: true,
      });
    });
  }
});
