import { defineConfig, devices } from "@playwright/test";

import {
  loopbackOnlyResolver,
  previewPort,
  previewURL,
} from "./e2e/support/network";

// The suite is a fixture harness for the embedded UI: it builds the bundle,
// serves it from its own preview server and answers every backend call itself
// (see e2e/support/app.ts). It never attaches to a running Manifold, so there
// is no base URL to override and no server to reuse.
export default defineConfig({
  testDir: "e2e",
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  retries: 0,
  use: {
    baseURL: previewURL,
    trace: "retain-on-failure",
    serviceWorkers: "block",
  },
  projects: [
    {
      name: "chromium",
      use: {
        ...devices["Desktop Chrome"],
        launchOptions: { args: [loopbackOnlyResolver] },
      },
    },
    // The desktop app ships on WKWebView. Chromium cannot see engine gaps that
    // only reach users there, so routes and Overview interactions run on WebKit too. Screenshot
    // baselines and the Chromium-only fake-media realtime specs stay out: their
    // snapshots are engine-specific and their flags are Chromium flags.
    {
      name: "webkit",
      use: { ...devices["Desktop Safari"] },
      testMatch:
        /(?:wkwebview-routes|overview|feature-operations|first-chat|chat-pacing|rich-rendering)\.spec\.ts/,
    },
  ],
  webServer: {
    // Built here so the run tests this checkout, not whatever dist/ held.
    // Bound explicitly: `vite preview` defaults to localhost, which resolves
    // to ::1 only, and the 127.0.0.1 base URL would never connect. A port
    // already in use is an error, never a server to borrow.
    command: `pnpm build && pnpm exec vite preview --host 127.0.0.1 --port ${previewPort} --strictPort`,
    url: previewURL,
    reuseExistingServer: false,
    timeout: 180_000,
  },
});
