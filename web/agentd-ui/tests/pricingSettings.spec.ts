import { flushPromises, mount } from "@vue/test-utils";
import { it, expect, vi, beforeEach } from "vitest";
import PricingSettings from "@/components/settings/PricingSettings.vue";
const { get, put } = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/api/clientCore", () => ({ apiClient: { get, put } }));
const rate = {
  provider: "openai",
  model: "exact",
  currency: "USD",
  from: "2025-02-01",
  input: 2,
  output: 4,
};
beforeEach(() => {
  vi.resetAllMocks();
  get.mockResolvedValue({ data: { revision: 3, rules: [] } });
});
it("keeps missing and zero rates distinct and uses the latest local revision", async () => {
  const w = mount(PricingSettings);
  await flushPromises();
  const button = (name: string) =>
    w.findAll("button").find((b) => b.text() === name)!;
  await button("Add rate").trigger("click");
  expect(button("Save rates").attributes("disabled")).toBeDefined();
  for (const [index, value] of [
    "exact",
    "2025-02-01",
    "usd",
    "2",
    "4",
    "0",
  ].entries())
    await w.findAll("input")[index].setValue(value);
  await w.setProps({ siblingSave: [3, 4] });
  put.mockResolvedValueOnce({
    data: { revision: 5, rules: [{ ...rate, cached: 0 }] },
  });
  await button("Save rates").trigger("click");
  await flushPromises();
  expect(put).toHaveBeenCalledWith(
    "/settings/pricing",
    { revision: 4, rules: [{ ...rate, cached: 0 }] },
    expect.anything(),
  );
  expect(w.emitted("saved")).toEqual([[4, 5]]);
  await button("Remove").trigger("click");
  await button("Discard").trigger("click");
  expect(w.findAll("input")[5].element.value).toBe("0");
  expect(put).toHaveBeenCalledTimes(1);
  w.unmount();
});
it("requires reload after a conflicting edit and preserves a failed draft", async () => {
  get.mockResolvedValueOnce({ data: { revision: 1, rules: [rate] } });
  const w = mount(PricingSettings);
  await flushPromises();
  put.mockRejectedValueOnce({ response: { status: 409, data: "private" } });
  await w.get("input").setValue("changed");
  await w
    .findAll("button")
    .find((b) => b.text() === "Save rates")!
    .trigger("click");
  await flushPromises();
  expect(w.get("fieldset").attributes("disabled")).toBeDefined();
  expect(w.get("input").element.value).toBe("changed");
  expect(w.text()).not.toContain("private");
  await w.get('[role="alert"] button').trigger("click");
  await flushPromises();
  expect(w.findAll("input")).toHaveLength(0);
  w.unmount();
});
it("aborts pending reads on teardown", () => {
  get.mockReturnValueOnce(new Promise(() => {}));
  const w = mount(PricingSettings);
  const signal = get.mock.calls[0][1].signal;
  w.unmount();
  expect(signal.aborted).toBe(true);
});
