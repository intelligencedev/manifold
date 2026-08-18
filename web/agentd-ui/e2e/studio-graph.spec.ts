import { readFileSync } from "node:fs";
import { fileURLToPath, URL } from "node:url";

import { expect, test, type Page } from "@playwright/test";

/**
 * The test M2 rests on.
 *
 * A user builds a patch on the canvas and hears it. Everything else in Phase 3
 * is machinery for that sentence, and this is the only test that checks the
 * whole sentence at once: the patch is built through the canvas's own store —
 * the same code the pointer drives — and then rendered through the offline
 * renderer, which is the same engine the worklet runs.
 *
 * A test that hand-wrote a document and rendered it would prove the engine
 * works, which is already covered. What is uncovered without this is whether
 * the canvas and the engine agree about what the user drew.
 *
 * Runs on chromium and webkit, because the desktop app ships on WebKit.
 */

const PROBE = fileURLToPath(
  new URL("../dist-probes/graph.js", import.meta.url),
);

type GraphProbeResult = {
  nodes: number;
  edges: number;
  rms: number;
  peak: number;
  frames: number;
  unknownTypes: string[];
  errors: string[];
  diagnostics: string[];
  refusal: string;
  rmsBypassed: number;
  error?: string;
};

async function run(page: Page): Promise<GraphProbeResult> {
  let source: string;
  try {
    source = readFileSync(PROBE, "utf8");
  } catch {
    throw new Error(
      "probes not built — run: pnpm -C web/agentd-ui build:probes",
    );
  }

  await page.goto("/");
  await page.addScriptTag({ content: source, type: "module" });
  await page.waitForFunction(() => "studioGraphProbe" in globalThis);

  return page.evaluate(() =>
    (
      globalThis as unknown as {
        studioGraphProbe: () => Promise<GraphProbeResult>;
      }
    ).studioGraphProbe(),
  );
}

test.describe("building a patch on the canvas", () => {
  test("produces a graph the engine can render", async ({ page }) => {
    const result = await run(page);

    expect(result.error).toBeUndefined();
    // Three nodes dropped and two wires drawn, through the canvas store.
    expect(result.nodes).toBe(3);
    expect(result.edges).toBe(2);
    expect(result.diagnostics).toEqual([]);
    expect(result.unknownTypes).toEqual([]);
    expect(result.errors).toEqual([]);
  });

  test("is audible", async ({ page }) => {
    const result = await run(page);

    // The sentence M2 is about. A silent render here means the canvas and the
    // engine disagree about the patch, and no unit test would say which.
    expect(result.frames).toBeGreaterThan(0);
    expect(result.rms).toBeGreaterThan(0.01);
    expect(result.peak).toBeGreaterThan(0.05);
    // Not clipping: a patch that renders full-scale noise would also pass an
    // RMS check, and would not be what was drawn.
    expect(result.peak).toBeLessThanOrEqual(1);
  });

  test("really is the drawn graph driving the sound", async ({ page }) => {
    const result = await run(page);

    // Bypassing a node in the middle of the chain has to change the result.
    // Without this, a render that was loud for some unrelated reason — a stuck
    // oscillator, a leftover buffer — would pass the audibility check above.
    expect(result.rmsBypassed).not.toBeCloseTo(result.rms, 4);
  });

  test("refuses an invalid wire with a reason a person can act on", async ({
    page,
  }) => {
    const result = await run(page);

    // The probe tries to wire the master's output back into the oscillator's
    // frequency, which would make a loop.
    expect(result.refusal).not.toBe("");
    expect(result.refusal.length).toBeGreaterThan(15);
    expect(result.refusal).not.toMatch(/^invalid/i);
    // And it was refused, so the graph still has exactly the two wires drawn.
    expect(result.edges).toBe(2);
  });
});
