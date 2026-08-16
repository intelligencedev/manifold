import type { RouteMeta, RouteRecordNormalized } from "vue-router";

// Feature gating used to be a hardcoded list of route names in AppSidebar.vue
// and MCommandBar.vue, which meant every gated route had to be added in three
// places and the two lists could silently drift apart. A route now declares its
// own gate in `meta.gate` and both surfaces ask this module.

/** The only gate defined today. Unknown gates stay closed. */
export const BETA_GATE = "beta";

/**
 * Whether the build was produced with the beta feature gate on. The value is
 * inlined by Vite at build time (`FEATURE_GATE=beta make frontend`).
 */
export function betaGateEnabled(): boolean {
  return import.meta.env.VITE_MANIFOLD_FEATURE_GATE === BETA_GATE;
}

/**
 * Whether a route's gate lets it be shown. Ungated routes are always visible;
 * a route carrying a gate this build does not know about stays hidden, so a
 * future gate cannot leak a surface by being misspelled.
 */
export function isRouteGateOpen(
  meta: RouteMeta | undefined,
  betaEnabled: boolean = betaGateEnabled(),
): boolean {
  const gate = meta?.gate;
  if (gate === undefined || gate === null || gate === "") return true;
  if (gate === BETA_GATE) return betaEnabled;
  return false;
}

/** Whether the named route exists and its gate is open. */
export function isNamedRouteGateOpen(
  routes: readonly RouteRecordNormalized[],
  name: string,
  betaEnabled: boolean = betaGateEnabled(),
): boolean {
  const record = routes.find((route) => route.name === name);
  if (!record) return false;
  return isRouteGateOpen(record.meta, betaEnabled);
}

/** The named, nav-eligible routes whose gate is open, for command surfaces. */
export function visibleNavRoutes(
  routes: readonly RouteRecordNormalized[],
  betaEnabled: boolean = betaGateEnabled(),
): RouteRecordNormalized[] {
  return routes.filter(
    (route) =>
      Boolean(route.meta?.nav) &&
      typeof route.name === "string" &&
      isRouteGateOpen(route.meta, betaEnabled),
  );
}
