import { fileURLToPath, URL } from "node:url";

import { defineConfig } from "vite";

/**
 * Bundles the renderer probe for the Playwright e2e check.
 *
 * Kept beside `vite.kernelprobe.config.ts` rather than merged with it: the two
 * probes are consumed by different harnesses — one by a Swift WKWebView host,
 * one by Playwright — and a shared config would couple their output layout for
 * no benefit.
 *
 * The bundle is injected as a script tag by the spec, so nothing here reaches a
 * production build.
 *
 *   pnpm -C web/agentd-ui build:renderprobe
 */
export default defineConfig({
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  build: {
    lib: {
      entry: "probes/render.ts",
      formats: ["es"],
      fileName: "render-probe",
    },
    outDir: "dist-renderprobe",
    emptyOutDir: true,
    minify: false,
  },
});
