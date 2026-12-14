import { flushPromises, mount } from "@vue/test-utils";
import { it, expect, vi, beforeEach } from "vitest";
import LogLevelSettings from "@/components/settings/LogLevelSettings.vue";
const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/api/clientCore", () => ({ apiClient: { get, put } }));
beforeEach(() => {
  vi.resetAllMocks();
  get.mockResolvedValue({ data: { revision: 3, level: "warn" } });
});
it("discards drafts and publishes a confirmed revision", async () => {
  const w = mount(LogLevelSettings);
  await flushPromises();
  const field = w.get("select");
  await field.setValue("debug");
  await w.findAll("button")[1].trigger("click");
  expect(field.element.value).toBe("warn");
  expect(put).not.toHaveBeenCalled();
  await field.setValue("info");
  put.mockResolvedValueOnce({ data: { revision: 4, level: "info" } });
  await w.get("button").trigger("click");
  await flushPromises();
  expect(put).toHaveBeenCalledWith(
    "/settings/logging",
    { revision: 3, level: "info" },
    expect.anything(),
  );
  expect(w.emitted("saved")).toEqual([[3, 4]]);
  expect(w.text()).toContain("Active level · info");
  w.unmount();
});
it("blocks stale saves until reload and keeps errors local", async () => {
  const w = mount(LogLevelSettings);
  await flushPromises();
  put.mockRejectedValueOnce({
    response: { status: 409, data: "private path" },
  });
  await w.get("select").setValue("trace");
  await w.get("button").trigger("click");
  await flushPromises();
  expect(w.get("select").attributes("disabled")).toBeDefined();
  expect(w.text()).not.toContain("private");
  expect(w.emitted("saved")).toBeUndefined();
  await w.get('[role="alert"] button').trigger("click");
  await flushPromises();
  expect(w.get("select").element.value).toBe("warn");
  w.unmount();
});
it("aborts a pending read on unmount", async () => {
  get.mockReturnValueOnce(new Promise(() => {}));
  const w = mount(LogLevelSettings);
  const signal = get.mock.calls[0][1].signal;
  w.unmount();
  expect(signal.aborted).toBe(true);
});
