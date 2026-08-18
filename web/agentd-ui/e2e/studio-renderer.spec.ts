import { readFileSync } from "node:fs";
import { fileURLToPath, URL } from "node:url";

import { expect, test, type Page } from "@playwright/test";

/**
 * The renderer seam, in real browser engines.
 *
 * Unit tests stub the GPU device, which proves the selection logic and the
 * instancing arithmetic and cannot prove the one thing that matters most: that
 * a real driver, on a real canvas, actually puts colour on screen. A WebGPU
 * path that acquires a device, builds a pipeline and renders nothing passes
 * every jsdom test there is.
 *
 * Runs on chromium and on webkit, because the desktop app ships on WebKit and
 * an engine gap there reaches users that Chromium coverage never sees.
 */

const PROBE = fileURLToPath(
  new URL("../dist-renderprobe/render-probe.js", import.meta.url),
);

type ProbeResult = {
  kind: string;
  gpuPresent: boolean;
  adapterPresent: boolean;
  quads: number;
  pixel: number[] | null;
  error?: string;
};

async function loadProbe(page: Page): Promise<void> {
  let source: string;
  try {
    source = readFileSync(PROBE, "utf8");
  } catch {
    throw new Error(
      "render probe not built — run: pnpm -C web/agentd-ui build:renderprobe",
    );
  }
  // Injected rather than served, so the probe never ships in a production
  // build. It needs a real origin, hence navigating first.
  await page.goto("/");
  await page.addScriptTag({ content: source, type: "module" });
  await page.waitForFunction(() => "studioRenderProbe" in globalThis);
}

async function run(page: Page, preference: string): Promise<ProbeResult> {
  return page.evaluate(
    (pref) =>
      (
        globalThis as unknown as {
          studioRenderProbe: (p: string) => Promise<ProbeResult>;
        }
      ).studioRenderProbe(pref),
    preference,
  );
}

test.describe("studio renderer seam", () => {
  test("selects a renderer and actually draws", async ({ page }) => {
    await loadProbe(page);
    const result = await run(page, "auto");

    expect(result.error).toBeUndefined();
    expect(["webgpu", "canvas2d"]).toContain(result.kind);
    expect(result.quads).toBeGreaterThan(0);

    // The assertion that matters: real pixels, not just a selected backend.
    expect(result.pixel).not.toBeNull();
    const [r, g, b, a] = result.pixel!;
    expect(a).toBeGreaterThan(0);
    // The level band is green in the probe's palette. A blank canvas reads as
    // transparent black and a cleared-but-undrawn one as opaque black; both
    // fail here.
    expect(g).toBeGreaterThan(100);
    expect(g).toBeGreaterThan(r);
    expect(g).toBeGreaterThan(b);
  });

  test("takes the WebGPU path where the engine offers one", async ({
    page,
  }) => {
    await loadProbe(page);
    const result = await run(page, "auto");

    // Keyed on whether an adapter was actually returned, not on whether
    // `navigator.gpu` exists. Headless Chromium exposes the API and then
    // provides no adapter, so asserting on the API's presence fails on exactly
    // the machine CI runs on — and the fix would have been to weaken the test
    // rather than to state the condition correctly.
    if (result.adapterPresent) {
      expect(result.kind).toBe("webgpu");
    } else {
      expect(result.kind).toBe("canvas2d");
    }
  });

  test("reports what this engine offers", async ({ page }, testInfo) => {
    await loadProbe(page);
    const result = await run(page, "auto");
    // Recorded rather than asserted: the host matrix in docs/studio.md is only
    // trustworthy if re-measuring it is one command.
    await testInfo.attach("renderer-capabilities", {
      body: JSON.stringify(
        {
          engine: testInfo.project.name,
          gpuPresent: result.gpuPresent,
          adapterPresent: result.adapterPresent,
          selected: result.kind,
        },
        null,
        2,
      ),
      contentType: "application/json",
    });
    expect(result.kind).not.toBe("error");
  });

  test("still renders when Canvas2D is forced", async ({ page }) => {
    await loadProbe(page);
    const result = await run(page, "canvas2d");

    // The override is the escape hatch for a machine with a bad driver, so it
    // has to produce a working picture rather than merely a different label.
    expect(result.kind).toBe("canvas2d");
    expect(result.error).toBeUndefined();
    expect(result.pixel).not.toBeNull();
    expect(result.pixel![3]).toBeGreaterThan(0);
    expect(result.pixel![1]).toBeGreaterThan(100);
  });

  test("both renderers agree on what they drew", async ({ page }) => {
    await loadProbe(page);
    const auto = await run(page, "auto");
    const forced = await run(page, "canvas2d");

    if (auto.kind !== "webgpu") test.skip();

    // Not a bit-exact comparison: GPU and CPU rasterisers round edges
    // differently and colour conversion through the swapchain is not exact.
    // Sampling well inside a flat band, the two must still agree closely — a
    // channel swap, a premultiplication mistake or a flipped Y all show here.
    for (let channel = 0; channel < 4; channel++) {
      expect(
        Math.abs(auto.pixel![channel] - forced.pixel![channel]),
      ).toBeLessThan(12);
    }
  });
});
