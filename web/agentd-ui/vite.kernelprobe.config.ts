import { fileURLToPath, URL } from "node:url";

import { defineConfig } from "vite";

/**
 * Bundles the kernel probe for the WKWebView harness.
 *
 * Separate from the app build because it produces a standalone ES module with
 * one export, driven by `scripts/studio/wkkernel.swift`. It imports the real
 * kernel modules, so what WebKit runs is the shipping code rather than a
 * lookalike written for the probe.
 *
 *   pnpm -C web/agentd-ui build:kernelprobe
 */
export default defineConfig({
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  build: {
    lib: {
      entry: "wasm/probe-entry.ts",
      formats: ["es"],
      fileName: "kernel-probe",
    },
    outDir: "dist-kernelprobe",
    emptyOutDir: true,
    // Unminified: when a probe disagrees with the unit suite the next step is
    // reading the code WebKit actually ran.
    minify: false,
  },
});
