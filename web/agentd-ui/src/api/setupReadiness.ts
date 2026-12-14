// Cache only a well-formed probe. A late probe may not reverse a newer save.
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

export async function setupReady(probe: () => Promise<{ ready: boolean }>) {
  if (ready !== undefined) return ready;
  const started = revision;
  try {
    const status = await probe();
    if (started === revision && typeof status?.ready === "boolean")
      ready = status.ready;
  } catch {
    // Leave settings reachable while the runtime recovers. Retry on navigation.
  }
  return ready === true;
}
