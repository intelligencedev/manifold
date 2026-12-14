import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  emitNative,
  nativeListeners,
  resetNative,
  Streams,
} from "./support/native";
import { fetchDesktopStream } from "@/api/desktopStream";
import {
  observeWindow,
  startStreamLookup,
  windowHealth,
} from "@/lib/windowHealth";

let stop: (() => void) | undefined;
beforeEach(() => resetNative("desktop"));
afterEach(() => {
  stop?.();
  stop = undefined;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("counts exceptions without retaining messages or swallowing errors", () => {
  vi.stubGlobal("PerformanceObserver", undefined);
  stop = observeWindow();
  expect(windowHealth()?.blockedFrames).toBeNull();
  const event = new ErrorEvent("error", {
    message: "private-path",
    cancelable: true,
  });
  expect(window.dispatchEvent(event)).toBe(true);
  window.dispatchEvent(new Event("unhandledrejection"));
  expect(windowHealth()?.errors).toBe(2);
  expect(JSON.stringify(windowHealth())).not.toContain("private");
  const old = windowHealth();
  stop();
  expect(nativeListeners("manifold:window-visible")).toBe(0);
  window.dispatchEvent(event);
  expect(old?.errors).toBe(2);
  expect(windowHealth()).toBeNull();
});

it("counts only blocking foreground frames observed after the last transition", () => {
  let entries!: (list: { getEntries: () => unknown[] }) => void;
  const disconnect = vi.fn();
  vi.stubGlobal(
    "PerformanceObserver",
    class {
      static supportedEntryTypes = ["long-animation-frame"];
      constructor(cb: typeof entries) {
        entries = cb;
      }
      observe() {}
      disconnect = disconnect;
    },
  );
  const clock = vi.spyOn(performance, "now").mockReturnValue(10);
  stop = observeWindow();
  const frame = (startTime: number, blockingDuration = 25, duration = 95) =>
    entries({
      getEntries: () => [
        { startTime, blockingDuration, duration, name: "private" },
      ],
    });
  frame(11, 0);
  frame(11);
  emitNative("manifold:window-visible", false);
  frame(200);
  clock.mockReturnValue(300);
  emitNative("manifold:window-visible", true);
  frame(290);
  emitNative("manifold:system-sleeping", true);
  frame(350);
  clock.mockReturnValue(600);
  emitNative("manifold:system-sleeping", false);
  frame(400);
  frame(600, 25, 30000);
  frame(610);
  expect(windowHealth()?.blockedFrames).toBe(2);
  expect(JSON.stringify(windowHealth())).not.toContain("private");
  stop();
  expect(disconnect).toHaveBeenCalledOnce();
});

it("measures only the stream binding and ignores interrupted timings", async () => {
  const clock = vi.spyOn(performance, "now").mockReturnValue(100);
  stop = observeWindow();
  Streams.GetConfig.mockImplementationOnce(async () => {
    clock.mockReturnValue(113);
    return { baseURL: "http://127.0.0.1:4000", token: "private-credential" };
  });
  const send = vi.fn().mockRejectedValue(new Error("network failure"));
  await expect(fetchDesktopStream("/api/private", {}, send)).rejects.toThrow(
    "network failure",
  );
  expect(windowHealth()).toMatchObject({
    lookups: 1,
    failedLookups: 0,
    lastLookupMs: 13,
  });
  Streams.GetConfig.mockImplementationOnce(async () => {
    emitNative("manifold:window-visible", false);
    emitNative("manifold:window-visible", true);
    clock.mockReturnValue(2000);
    throw new Error("private-error");
  });
  await expect(fetchDesktopStream("/api/private", {}, send)).rejects.toThrow(
    "private-error",
  );
  expect(send).toHaveBeenCalledTimes(1);
  expect(windowHealth()).toMatchObject({
    lookups: 2,
    failedLookups: 1,
    lastLookupMs: null,
  });
  expect(JSON.stringify(windowHealth())).not.toContain("private");
});

it("does not charge late IPC replies to a new window or mutate prior samples", () => {
  stop = observeWindow();
  const finish = startStreamLookup();
  const old = windowHealth();
  window.dispatchEvent(new Event("unhandledrejection"));
  expect(old?.errors).toBe(0);
  stop();
  stop = observeWindow();
  finish(false);
  expect(windowHealth()).toMatchObject({
    errors: 0,
    lookups: 0,
    failedLookups: 0,
  });
});
