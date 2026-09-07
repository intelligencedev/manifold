import path from "node:path";
import { defineConfig } from "vite";

// The Studio audio engine's AudioWorkletProcessor is built by this second Vite
// config rather than dropped into public/.
//
// public/ assets are served with `Cache-Control: immutable` by internal/webui,
// so a shipped worklet would be pinned in caches across releases — the failure
// mode is an old DSP graph running against new engine messages. Emitting a
// hashed file into src/generated/ and importing it with `?url` lets the main
// build fingerprint it like any other asset.
//
// An AudioWorkletGlobalScope has no module loader in every engine Manifold
// targets, so the output must be a self-contained IIFE with no imports.
export default defineConfig({
  build: {
    lib: {
      entry: path.resolve(__dirname, "src/lib/studio/engine/worklet/processor.ts"),
      formats: ["iife"],
      name: "ManifoldStudioWorklet",
      fileName: () => "studio-engine.worklet.js",
    },
    outDir: path.resolve(__dirname, "src/generated"),
    emptyOutDir: false,
    // The worklet is loaded by URL, never inlined into the importing chunk.
    assetsInlineLimit: 0,
    // Debuggable in DevTools without shipping a separate map request.
    sourcemap: "inline",
    target: "es2022",
    minify: false,
  },
  resolve: {
    alias: { "@": path.resolve(__dirname, "src") },
  },
});
