import { readFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { fileURLToPath, URL } from "node:url";

import { expect, test, type Page } from "@playwright/test";

async function openDefaultSong(page: Page): Promise<{ name: string }> {
  const document = JSON.parse(
    execFileSync("go", ["run", "./cmd/studiotemplate"], {
      cwd: "../..",
      encoding: "utf8",
    }),
  );
  await page.route("**/api/**", (route) => route.fulfill({ json: [] }));
  await page.route("**/api/setup/status", (route) =>
    route.fulfill({ json: { ready: true } }),
  );
  await page.route("**/api/me", (route) =>
    route.fulfill({ json: { name: "Operator" } }),
  );
  await page.route("**/api/studio/projects/inspector-test", (route) =>
    route.fulfill({ json: { document, version: 1, name: document.name } }),
  );
  await page.route("**/api/studio/projects/inspector-test/events", (route) =>
    route.fulfill({
      contentType: "text/event-stream",
      body: ": connected\n\n",
    }),
  );

  await page.goto("/studio/inspector-test");
  return { name: document.name };
}

test.describe("the default song in the studio", () => {
  // The desktop window opens at 1440x920. Playwright's 1280x720 default leaves
  // the canvas about 350px wide once the sidebar, track list, palette, and
  // inspector take theirs, and fitView cannot zoom below 0.5, so the LFO at
  // (40, 400) would sit behind the palette and be unclickable.
  test.use({ viewport: { width: 1440, height: 920 } });

  test("inspector shows node parameters and the arrangement round-trips a note edit", async ({
    page,
  }) => {
    const { name } = await openDefaultSong(page);

    const inspector = page.locator(".inspector-pane");
    await expect(inspector).toContainText("Nothing selected");
    await page.locator('.vue-flow__node[data-id="synth-lead"]').click();
    await expect(inspector.locator("select")).toHaveCount(2);
    await expect(inspector).toContainText("cutoff");
    await expect(inspector).toContainText("resonance");

    await page.locator('.vue-flow__node[data-id="lfo-filter"]').click();
    await expect(inspector).toContainText("Filter Sweep");
    await expect(inspector).toContainText("rate");

    await page.locator('.vue-flow__node[data-id="in-lead"]').click();
    await expect(inspector).toContainText(
      "This node has nothing to configure.",
    );

    let savedPitch: number | undefined;
    await page.route("**/api/studio/projects/inspector-test/ops", (route) => {
      const batch = route.request().postDataJSON();
      savedPitch = batch.ops.find(
        (op: { op: string }) => op.op === "notes.update",
      )?.args.notes[0].pitch;
      return route.fulfill({
        json: { version: 2, name, inverse: [] },
      });
    });
    await page.getByRole("button", { name: "Arp", exact: true }).click();
    const pitch = page.getByRole("spinbutton", {
      name: "Pitch for note n-1",
      exact: true,
    });
    await pitch.fill("72");
    // Blur commits the edit; immediately leaving must drain the 400ms debounce.
    await page.getByRole("button", { name: "All songs", exact: true }).click();
    await expect(page).toHaveURL(/\/studio$/);
    expect(savedPitch).toBe(72);
  });
});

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
