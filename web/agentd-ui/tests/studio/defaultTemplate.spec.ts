import { execFileSync } from "node:child_process";
import { describe, expect, it } from "vitest";

import { renderOffline } from "@/lib/studio/engine/offline/OfflineRenderer";
import { validateProject } from "@/lib/studio/model";
import type { StudioProject } from "@/types/studio";

/**
 * The template a new song opens with, rendered by the real engine.
 *
 * The Go tests check that it is a valid document with the right shape. Only
 * this can check that it is *music*: the template is the first thing anyone
 * sees, and a template that opens to silence is indistinguishable from a broken
 * engine — which is precisely the impression a new user would take away.
 *
 * The document is produced by the Go code that ships, not rebuilt here, so the
 * two cannot drift.
 */
function defaultTemplate(): StudioProject {
  const json = execFileSync("go", ["run", "./cmd/studiotemplate"], {
    cwd: "../..",
    encoding: "utf8",
  });
  return JSON.parse(json) as StudioProject;
}

describe("the default template", () => {
  const template = defaultTemplate();

  it("is a valid document to this build as well as to Go", () => {
    expect(validateProject(template)).toBeNull();
  });

  it("uses only node types this build can construct", () => {
    const rendered = renderOffline(template, {
      sampleRate: 48000,
      endTick: 960,
    });
    // An unknown type here means the Go template and the TypeScript registry
    // have drifted, and the new song would open with a silent stub on the
    // canvas.
    expect(rendered.unknownTypes).toEqual([]);
    expect(rendered.errors).toEqual([]);
  });

  it("plays music when the transport rolls", () => {
    const rendered = renderOffline(template, { sampleRate: 48000 });
    let peak = 0;
    let energy = 0;
    for (const sample of rendered.channels[0]) {
      peak = Math.max(peak, Math.abs(sample));
      energy += sample * sample;
    }

    expect(peak).toBeGreaterThan(0.02);
    // Not a single click somewhere: there is sustained sound across the render.
    expect(Math.sqrt(energy / rendered.channels[0].length)).toBeGreaterThan(
      0.005,
    );
    // And not clipping, which a template has no excuse for.
    expect(peak).toBeLessThan(1);
  });

  it("has no drone: it is silent where there are no notes", () => {
    // The previous template was a bare oscillator, which sounded the instant a
    // project opened and never stopped. An instrument is supposed to be silent
    // until it is played, and that difference is the whole reason this template
    // is a song rather than a test tone.
    //
    // Measured past the end of the clip, allowing for the release tail.
    const clip = template.arrangement.clips[0];
    const after = clip.start_tick + clip.length_tick;
    const rendered = renderOffline(template, {
      sampleRate: 48000,
      startTick: after + 960,
      endTick: after + 1920,
    });

    let peak = 0;
    for (const sample of rendered.channels[0]) {
      peak = Math.max(peak, Math.abs(sample));
    }
    expect(peak).toBe(0);
  });
});
