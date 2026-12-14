import { afterEach, expect, it, vi } from "vitest";
import { nextTick } from "vue";
import { apiClient } from "@/api/clientCore";
import { responseTiming } from "@/composables/responseTiming";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.replaceChildren();
});

it("records one visible response after rendering and ignores replay", async () => {
  const post = vi.spyOn(apiClient, "post").mockResolvedValue({ data: null });
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) =>
    frames.push(cb),
  );
  const content = document.createElement("p");
  content.dataset.responseId = "assistant";
  content.textContent = "private";
  document.body.append(content);
  const submit = responseTiming("assistant", () => true);
  submit("run_id", "streamed");
  submit("run_id", "streamed");
  await nextTick();
  expect(frames).toHaveLength(1);
  frames.shift()?.(1);
  expect(post).not.toHaveBeenCalled();
  frames.shift()?.(2);
  submit("run_id", "nonstream");
  expect(post).toHaveBeenCalledExactlyOnceWith("/diagnostics/visible", {
    run: "run_id",
    mode: "streamed",
    milliseconds: expect.any(Number),
  });
});

it("excludes missing and superseded views", async () => {
  const post = vi.spyOn(apiClient, "post").mockResolvedValue({ data: null });
  let visible = true;
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) =>
    frames.push(cb),
  );
  const submit = responseTiming("assistant", () => visible);
  submit("run_id", "streamed");
  await nextTick();
  visible = false;
  while (frames.length) frames.shift()?.(1);
  expect(post).not.toHaveBeenCalled();
});
