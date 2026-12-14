import { flushPromises, mount } from "@vue/test-utils";
import { it, expect, vi, beforeEach } from "vitest";
import ChromePreferences from "@/components/settings/ChromePreferences.vue";
const { get, put, confirmDialog } = vi.hoisted(() => ({
  get: vi.fn(),
  put: vi.fn(),
  confirmDialog: vi.fn(),
}));
vi.mock("@/api/clientCore", () => ({ apiClient: { get, put } }));
vi.mock("@/composables/dialogs", () => ({ confirmDialog }));
const active = {
  enabled: false,
  drafts: false,
  origins: ["https://docs.example.org"],
  restricted: true,
};
const data = { active, next: active, revision: 3 };
beforeEach(() => {
  vi.resetAllMocks();
  get.mockResolvedValue({ data });
});
it("preserves opt-outs and narrow scopes until access is confirmed", async () => {
  const panel = mount(ChromePreferences);
  await flushPromises();
  const inputs = panel.findAll("input");
  expect((inputs[0]!.element as HTMLInputElement).checked).toBe(false);
  await inputs[0]!.setValue(true);
  await inputs[1]!.setValue(false);
  confirmDialog.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  const next = { enabled: true, drafts: false, origins: [], restricted: false };
  put.mockResolvedValue({ data: { active, next, revision: 4 } });
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(put).not.toHaveBeenCalled();
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(put).toHaveBeenCalledWith(
    "/settings/chrome",
    { revision: 3, next },
    expect.anything(),
  );
  expect(panel.emitted("saved")).toEqual([[3, 4]]);
  expect(panel.text()).toContain("disabled for this launch");
});
it("does not broaden an empty list or hide a stale revision", async () => {
  const panel = mount(ChromePreferences);
  await flushPromises();
  await panel.get("textarea").setValue(" ");
  await panel.get("button").trigger("click");
  expect(put).not.toHaveBeenCalled();
  expect(panel.get("[role=alert]").text()).toContain("Add at least");
  await panel.get("textarea").setValue(active.origins[0]!);
  put.mockRejectedValue({ response: { status: 409 }, message: "private" });
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(panel.text()).toContain("Settings changed");
  expect(panel.text()).not.toContain("private");
  expect(panel.emitted("saved")).toBeUndefined();
});
