import { afterEach, expect, it, vi } from "vitest";
import { apiClient } from "@/api/clientCore";
import { reportLaunch } from "@/composables/launch";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("waits for the routed view and two frames before acknowledging interactivity", async () => {
  const post = vi.spyOn(apiClient, "post").mockResolvedValue({ data: null });
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal("requestAnimationFrame", (fn: FrameRequestCallback) =>
    frames.push(fn),
  );
  let resolveReady!: () => void;
  const ready = new Promise<void>((resolve) => {
    resolveReady = resolve;
  });
  const reporting = reportLaunch(ready);
  expect(post.mock.calls.map(([path]) => path)).toEqual([
    "/desktop/launch/mounted",
  ]);
  expect(frames).toHaveLength(0);
  resolveReady();
  await vi.waitFor(() => expect(frames).toHaveLength(1));
  frames.shift()?.(5);
  expect(post).toHaveBeenCalledTimes(1);
  frames.shift()?.(10);
  await reporting;
  expect(post.mock.calls[1]).toEqual(["/desktop/launch/interactive"]);
});

it("never reports a successful frame if the route fails", async () => {
  const post = vi.spyOn(apiClient, "post").mockResolvedValue({ data: null });
  await expect(
    reportLaunch(Promise.reject(new Error("unavailable"))),
  ).resolves.toBeUndefined();
  expect(post).toHaveBeenCalledTimes(1);
});
