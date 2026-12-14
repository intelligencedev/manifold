import { onScopeDispose, ref } from "vue";
import {
  cancelProviderOAuth,
  fetchProviderOAuthStatus,
  startProviderOAuth,
} from "@/api/client";
import { openProviderSignIn } from "@/lib/providerSignIn";

// A poll schedules its successor only after a response. The deadline has its
// own timer so a stalled status request cannot leave the dialog busy.
export function useProviderSignIn(onConnected?: () => void) {
  const pending = ref(false);
  const error = ref("");
  const identity = ref("");
  let generation = 0;
  let active = "";
  let timer = 0;
  let deadline = 0;

  function finish() {
    generation++;
    window.clearTimeout(timer);
    window.clearTimeout(deadline);
    pending.value = false;
    const id = active;
    active = "";
    return id;
  }
  async function discard(id: string) {
    if (!id) return;
    try {
      await cancelProviderOAuth(id);
    } catch {
      // The callback may already have consumed or expired this flow.
    }
  }
  function cancel() {
    return discard(finish());
  }
  onScopeDispose(() => void cancel());

  async function start(provider: string) {
    if (pending.value) return;
    const current = ++generation;
    pending.value = true;
    identity.value = "";
    error.value = "";
    function fail(message: string) {
      if (generation !== current) return;
      error.value = message;
      void cancel();
    }
    async function poll() {
      if (generation !== current) return;
      try {
        const result = await fetchProviderOAuthStatus(active);
        if (generation !== current) return;
        if (result.id !== active) {
          fail("Unexpected sign-in response. Try again.");
        } else if (result.state === "pending") {
          timer = window.setTimeout(() => void poll(), 1500);
        } else if (result.state === "complete") {
          finish();
          identity.value =
            result.status?.email || result.status?.org_name || "Connected";
          onConnected?.();
        } else {
          fail("Sign-in did not complete. Try again.");
        }
      } catch {
        fail("Unable to check sign-in status. Try again.");
      }
    }
    try {
      const flow = await startProviderOAuth(provider);
      if (generation !== current) return discard(flow.id);
      active = flow.id;
      const remaining = Date.parse(flow.expires_at) - Date.now();
      if (
        !active ||
        flow.provider !== provider ||
        !Number.isFinite(remaining) ||
        remaining <= 0
      ) {
        fail("Unable to start sign-in. Try again.");
        return;
      }
      deadline = window.setTimeout(
        () => fail("Sign-in timed out. Try again."),
        Math.min(remaining, 15 * 60 * 1000),
      );
      await openProviderSignIn(flow.auth_url);
      await poll();
    } catch {
      fail("Unable to start sign-in. Try again.");
    }
  }
  return { start, cancel, pending, error, identity };
}
