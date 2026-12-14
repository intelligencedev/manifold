import { defineConfig, loadEnv } from "vite";
import vue from "@vitejs/plugin-vue";
import vueJsx from "@vitejs/plugin-vue-jsx";
import path from "node:path";
// Ensure global crypto is available for tools that use getRandomValues at build time
import { webcrypto as nodeCrypto } from "node:crypto";
// In Node 20+, globalThis.crypto is a getter-only on some runtimes; avoid direct assignment
try {
  const g = globalThis as typeof globalThis & { crypto?: Crypto };
  if (!g.crypto) {
    Object.defineProperty(g, "crypto", {
      value: nodeCrypto,
      writable: false,
      configurable: false,
      enumerable: false,
    });
  }
} catch (_) {
  // Fallback: leave as-is; most libs directly import from node:crypto in build
}

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  const proxyTarget = env.VITE_DEV_SERVER_PROXY;
  const isTest =
    mode === "test" ||
    process.env.VITEST === "true" ||
    process.env.VITEST === "1";

  // The Go fixture runners explicitly select one integration spec. An ambient
  // settings URL must never opt the ordinary unit suite in to a live endpoint.
  const fixtureURL =
    isTest &&
    process.argv.some((arg) =>
      [
        "tests/chrome-live.spec.ts",
        "tests/safari-settings-integration.spec.ts",
      ].includes(arg),
    )
      ? process.env.MANIFOLD_TEST_SETTINGS_URL
      : undefined;

  const alias: Record<string, string> = {
    "@": path.resolve(__dirname, "src"),
  };
  if (isTest) {
    alias["vue3-grid-layout-next/dist/style.css"] = path.resolve(
      __dirname,
      "tests/styleMock.css",
    );
  }

  return {
    plugins: [vue(), vueJsx()],
    resolve: {
      alias,
    },
    build: {
      chunkSizeWarningLimit: 650,
      target: "esnext",
    },
    optimizeDeps: {
      exclude: ["onnxruntime-web"],
    },
    worker: {
      format: "es",
    },
    // Preview is an offline test fixture even if the developer set a dev proxy.
    preview: { proxy: {} },
    server: proxyTarget
      ? {
          proxy: {
            "/api": {
              target: proxyTarget,
              changeOrigin: true,
              secure: false,
            },
            "/stt": {
              target: proxyTarget,
              changeOrigin: true,
              secure: false,
            },
            "/audio": {
              target: proxyTarget,
              changeOrigin: true,
              secure: false,
            },
            "/auth": {
              target: proxyTarget,
              changeOrigin: true,
              secure: false,
            },
          },
        }
      : undefined,
    test: {
      environment: "jsdom",
      ...(fixtureURL && {
        environmentOptions: {
          jsdom: { url: fixtureURL },
        },
      }),
      globals: true,
      // A failed test must not leave its stubs, spies or environment behind
      // for the next one, so these are undone by the runner, not by the spec.
      unstubGlobals: true,
      unstubEnvs: true,
      restoreMocks: true,
      setupFiles: "./tests/setupTests.ts",
      include: ["tests/**/*.spec.ts", "tests/**/*.test.ts"],
      exclude: ["e2e/**", "node_modules/**", "dist/**"],
      css: true,
      deps: {
        inline: [/vue3-grid-layout-next/],
      },
    },
  };
});
