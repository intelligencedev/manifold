import { describe, expect, it } from "vitest";

import router from "@/router";
import {
  BETA_GATE,
  isNamedRouteGateOpen,
  isRouteGateOpen,
  visibleNavRoutes,
} from "@/router/gates";

const routes = router.getRoutes();

function names(betaEnabled: boolean) {
  return visibleNavRoutes(routes, betaEnabled).map((route) => route.name);
}

describe("route gates", () => {
  it("always shows ungated routes", () => {
    expect(isRouteGateOpen(undefined, false)).toBe(true);
    expect(isRouteGateOpen({}, false)).toBe(true);
    expect(isRouteGateOpen({ nav: true }, false)).toBe(true);
  });

  it("shows beta routes only when the gate is on", () => {
    expect(isRouteGateOpen({ gate: BETA_GATE }, false)).toBe(false);
    expect(isRouteGateOpen({ gate: BETA_GATE }, true)).toBe(true);
  });

  it("keeps unknown gates closed in both builds", () => {
    expect(isRouteGateOpen({ gate: "alpha" }, false)).toBe(false);
    expect(isRouteGateOpen({ gate: "alpha" }, true)).toBe(false);
  });

  it("hides the gated routes from nav surfaces in a stable build", () => {
    const stable = names(false);

    expect(stable).toContain("chat");
    expect(stable).toContain("flow");
    // The refactor must preserve exactly what the hardcoded name check did.
    expect(stable).not.toContain("codeqa");
    expect(stable).not.toContain("beliefs");
    // Studio is deliberately ungated: it is the desktop app's flagship
    // workspace and must appear in a default build.
    expect(stable).toContain("studio");
  });

  it("reveals the gated routes in a beta build", () => {
    const beta = names(true);

    expect(beta).toContain("codeqa");
    expect(beta).toContain("beliefs");
    expect(beta).toContain("studio");
  });

  it("never lists routes that opted out of nav", () => {
    expect(names(true)).not.toContain("studio-project");
    expect(names(true)).not.toContain("durable");
    expect(names(true)).not.toContain("setup");
  });

  it("resolves gates by route name for the sidebar", () => {
    expect(isNamedRouteGateOpen(routes, "chat", false)).toBe(true);
    expect(isNamedRouteGateOpen(routes, "durable", false)).toBe(true);
    expect(isNamedRouteGateOpen(routes, "studio", false)).toBe(true);
    expect(isNamedRouteGateOpen(routes, "studio", true)).toBe(true);
    expect(isNamedRouteGateOpen(routes, "codeqa", false)).toBe(false);
    expect(isNamedRouteGateOpen(routes, "codeqa", true)).toBe(true);
    // A nav item pointing at a route that does not exist cannot be navigated
    // to, so it is hidden rather than rendered as a dead link.
    expect(isNamedRouteGateOpen(routes, "nope", true)).toBe(false);
  });
});
