import { onMounted, onScopeDispose, watch, type Ref } from "vue";

// Page-level resources of the chat view. Each helper starts its resource and
// stops it with the calling scope, so the view controller never has to
// remember what to tear down.

/** Refreshes the Pulse conversation while the page is visible. */
export function usePulseSessionRefresh(
  refresh: () => Promise<unknown>,
  intervalMs = 5_000,
) {
  let timer: ReturnType<typeof setInterval> | undefined;
  let pending = false;
  onMounted(() => {
    timer = setInterval(() => {
      if (document.hidden || pending) return;
      pending = true;
      void refresh()
        .catch(() => {})
        .finally(() => {
          pending = false;
        });
    }, intervalMs);
  });
  onScopeDispose(() => {
    if (timer) clearInterval(timer);
    timer = undefined;
  });
}

/** Stops the document from scrolling behind the full-height chat layout. */
export function useBodyScrollLock(enabled: boolean) {
  let previous: string | null = null;
  onMounted(() => {
    if (!enabled) return;
    previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
  });
  onScopeDispose(() => {
    if (enabled && previous !== null) document.body.style.overflow = previous;
    previous = null;
  });
}

/**
 * Calls clear() a fixed time after source becomes truthy. A newer value
 * restarts the countdown, and the timer does not outlive the scope.
 */
export function useTimedDismiss(
  source: Ref<unknown>,
  clear: () => void,
  delayMs: number,
) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const cancel = () => {
    if (timer) clearTimeout(timer);
    timer = undefined;
  };
  watch(source, (value) => {
    cancel();
    if (value) timer = setTimeout(clear, delayMs);
  });
  onScopeDispose(cancel);
}
