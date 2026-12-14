import type { SetupStatus } from "./client";

type Probe = Pick<SetupStatus, "ready" | "state"> &
  Partial<Pick<SetupStatus, "needsSetup">>;

// A configured profile may be offline. Never authorize a contradictory
// response or turn an in-progress probe into a new provider draft.
export function setupPhase(status: Probe) {
  if (
    typeof status?.ready !== "boolean" ||
    (status.needsSetup !== undefined && status.needsSetup !== !status.ready)
  )
    return "unavailable";
  switch (status.state) {
    case undefined:
      return status.ready ? "ready" : "needs_setup";
    case "ready":
    case "degraded":
      return status.ready ? "ready" : "unavailable";
    case "repair_required":
    case "needs_setup":
      return status.ready ? "unavailable" : status.state;
    default:
      return "unavailable";
  }
}

// Cache confirmed readiness only. A late probe may not reverse a newer save.
let ready: boolean | undefined;
let revision = 0;

export function invalidateSetup() {
  revision++;
  ready = undefined;
}

export function markSetupComplete() {
  revision++;
  ready = true;
}

export async function setupReady(probe: () => Promise<Probe>) {
  if (ready !== undefined) return ready;
  const started = revision;
  try {
    const status = await probe();
    if (started === revision && setupPhase(status) === "ready") ready = true;
  } catch {
    // Leave settings reachable while the runtime recovers. Retry on navigation.
  }
  return ready === true;
}
