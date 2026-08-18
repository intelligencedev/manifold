import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: "e2e",
  fullyParallel: true,
  retries: process.env.CI ? 2 : 0,
  use: {
    baseURL: process.env.PLAYWRIGHT_BASE_URL || "http://127.0.0.1:4173",
    trace: "on-first-retry",
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
    // The desktop app ships on WKWebView. Chromium cannot see engine gaps that
    // only reach users there, so route coverage runs on WebKit too. Screenshot
    // baselines and the Chromium-only fake-media realtime specs stay out: their
    // snapshots are engine-specific and their flags are Chromium flags.
    {
      name: "webkit",
      use: { ...devices["Desktop Safari"] },
      // The renderer seam runs here too: the desktop app ships on WebKit, and
      // a GPU path that works in Chromium and draws nothing in WebKit is
      // exactly the gap this project cannot afford to find late.
      testMatch: /(wkwebview-routes|studio-renderer|studio-graph)\.spec\.ts/,
    },
  ],
  webServer: process.env.CI
    ? {
        // Bind explicitly: `vite preview` defaults to localhost, which resolves
        // to ::1 only, so the 127.0.0.1 baseURL never connects and the run hangs
        // until the webServer timeout.
        command: "pnpm preview --host 127.0.0.1 --port 4173",
        url: "http://127.0.0.1:4173",
        reuseExistingServer: !process.env.CI,
      }
    : undefined,
});
