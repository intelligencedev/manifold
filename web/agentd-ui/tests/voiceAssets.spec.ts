import { mount, flushPromises } from "@vue/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import VoiceAssets from "@/components/settings/VoiceAssets.vue";
const action = vi.hoisted(() => vi.fn());
vi.mock("@/api/tts", () => ({ voiceAssets: action }));
const idle = { state: "idle", received: 0, total: 20, stored: 0 };
afterEach(() => {
  action.mockReset();
  vi.useRealTimers();
});
it("only downloads on request, reports progress and cancels polling", async () => {
  vi.useFakeTimers();
  action
    .mockResolvedValueOnce(idle)
    .mockResolvedValueOnce({ ...idle, state: "downloading", received: 5 })
    .mockResolvedValueOnce(idle);
  const panel = mount(VoiceAssets);
  await flushPromises();
  expect(action.mock.calls).toEqual([["status"]]);
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(panel.text()).toContain("25%");
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(action.mock.calls).toEqual([["status"], ["install"], ["cancel"]]);
  panel.unmount();
  expect(vi.getTimerCount()).toBe(0);
});
it("requires confirmation to delete and never supplies a folder", async () => {
  action
    .mockResolvedValueOnce({ ...idle, state: "ready", stored: 20 })
    .mockResolvedValueOnce(idle);
  const panel = mount(VoiceAssets);
  await flushPromises();
  await panel.get("button").trigger("click");
  expect(action).toHaveBeenCalledTimes(1);
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(action).toHaveBeenLastCalledWith("remove");
  expect(panel.emitted("changed")).toBeTruthy();
  panel.unmount();
});
