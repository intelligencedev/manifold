import { describe, expect, it } from "vitest";

import router from "@/router";

function record(name: string) {
  return router.getRoutes().find((route) => route.name === name);
}

describe("studio routes", () => {
  it("registers the project browser at /studio in the navigation", () => {
    const studio = record("studio");

    expect(studio).toBeDefined();
    expect(studio?.path).toBe("/studio");
    // Studio ships ungated: it is the desktop app's flagship workspace and must
    // appear in a default `make build-desktop-app` build.
    expect(studio?.meta.gate).toBeUndefined();
    expect(studio?.meta.nav).toBe(true);
    expect(studio?.meta.label).toBe("Studio");
    expect(studio?.meta.glyph).toBe("ST");
    expect(studio?.meta.title).toBe("Studio");
    expect(studio?.meta.purpose).toBe("Music production workspace");
  });

  it("registers the workstation at /studio/:projectId outside the navigation", () => {
    const project = record("studio-project");

    expect(project).toBeDefined();
    expect(project?.path).toBe("/studio/:projectId");
    expect(project?.meta.gate).toBeUndefined();
    // Only the parent advertises itself in nav surfaces; the workstation is
    // reached by opening a song.
    expect(project?.meta.nav).toBeFalsy();
  });

  it("orders Studio with the Build group entries", () => {
    expect(record("studio")?.meta.order).toBeGreaterThan(
      Number(record("flow")?.meta.order),
    );
    expect(record("studio")?.meta.order).toBeLessThan(
      Number(record("codeqa")?.meta.order),
    );
  });

  it("code-splits both studio views", () => {
    for (const name of ["studio", "studio-project"]) {
      const component = record(name)?.components?.default;
      // A lazy route stores the importer itself; a statically imported SFC
      // would already be an options object here and would ship in the main
      // bundle.
      expect(typeof component).toBe("function");
      expect((component as { render?: unknown })?.render).toBeUndefined();
    }
  });
});
