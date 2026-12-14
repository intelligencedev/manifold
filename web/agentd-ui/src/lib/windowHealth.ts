import { onNativeEvent } from "./native";

export interface WindowReadings {
  errors: number;
  blockedFrames: number | null;
  lookups: number;
  failedLookups: number;
  lastLookupMs: number | null;
}

// WebView lifetime only. Keep event details, paths and return values out of
// this module. A new document starts fresh, regardless of the history filter.
let current: WindowReadings | null = null;
let visibleSince: number | null = null;
let epoch = 0;

export function windowHealth() {
  return current && { ...current };
}

export function countWindowError() {
  if (current) current.errors++;
}

export function startStreamLookup() {
  const data = current;
  const start = performance.now();
  const generation = epoch;
  return (ok: boolean) => {
    if (!data || data !== current) return;
    const elapsed = performance.now() - start;
    data.lookups++;
    if (!ok) data.failedLookups++;
    data.lastLookupMs =
      generation === epoch && visibleSince !== null && elapsed >= 0
        ? elapsed
        : null;
  };
}

function observeFrames(data: WindowReadings) {
  try {
    if (
      !globalThis.PerformanceObserver?.supportedEntryTypes?.includes(
        "long-animation-frame",
      )
    )
      return;
    const observer = new PerformanceObserver((list) => {
      if (
        current !== data ||
        data.blockedFrames === null ||
        visibleSince === null
      )
        return;
      let count = 0;
      for (const entry of list.getEntries()) {
        // Discard background entries and long gaps that could include sleep.
        if (entry.startTime < visibleSince || entry.duration > 2000) continue;
        if (
          "blockingDuration" in entry &&
          typeof entry.blockingDuration === "number" &&
          entry.blockingDuration > 0
        )
          count++;
      }
      data.blockedFrames += count;
    });
    observer.observe({ type: "long-animation-frame" });
    return observer;
  } catch {
    // Unsupported WebViews must still mount, with no animation polling loop.
    return;
  }
}

export function observeWindow() {
  let hidden = false;
  let sleeping = false;
  function transition() {
    epoch++;
    visibleSince =
      document.hidden || hidden || sleeping ? null : performance.now();
  }
  transition();
  const offWindow = onNativeEvent("manifold:window-visible", (visible) => {
    hidden = visible !== true;
    transition();
  });
  const offPower = onNativeEvent("manifold:system-sleeping", (value) => {
    sleeping = value !== false;
    transition();
  });
  document.addEventListener("visibilitychange", transition);
  window.addEventListener("error", countWindowError);
  window.addEventListener("unhandledrejection", countWindowError);
  const data: WindowReadings = {
    errors: 0,
    blockedFrames: null,
    lookups: 0,
    failedLookups: 0,
    lastLookupMs: null,
  };
  current = data;
  const observer = observeFrames(data);
  if (observer) data.blockedFrames = 0;
  return () => {
    if (current !== data) return;
    observer?.disconnect();
    offWindow();
    offPower();
    document.removeEventListener("visibilitychange", transition);
    window.removeEventListener("error", countWindowError);
    window.removeEventListener("unhandledrejection", countWindowError);
    current = null;
    visibleSince = null;
    epoch++;
  };
}
