import { flushPromises, mount } from "@vue/test-utils";
import { it, expect, vi, beforeEach } from "vitest";
import LegacySettings from "@/components/settings/LegacySettings.vue";
const { get, post, confirmDialog } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  confirmDialog: vi.fn(),
}));
vi.mock("@/api/clientCore", () => ({ apiClient: { get, post } }));
vi.mock("@/composables/dialogs", () => ({ confirmDialog }));
const preview = {
  available: true,
  imported: false,
  revision: 3,
  ticket: "fixture",
  chrome: false,
  sites: 2,
  drafts: false,
  sandbox: "enforced",
  maxSteps: 12,
  logLevel: "warn",
  maxToolParallelism: 3,
};
beforeEach(() => {
  vi.resetAllMocks();
  get.mockResolvedValue({ data: preview });
});
it("shows effective limits and copies only the reviewed revision", async () => {
  const panel = mount(LegacySettings);
  await flushPromises();
  expect(panel.text()).toContain("2 sites");
  expect(panel.text()).toContain("3 per step");
  expect(panel.text()).toContain("warn");
  expect(panel.text()).toContain("12 steps");
  expect(panel.text()).not.toContain("fixture");
  confirmDialog.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  post.mockResolvedValue({
    data: { available: false, imported: true, revision: 4 },
  });
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(post).not.toHaveBeenCalled();
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(post).toHaveBeenCalledWith(
    "/settings/import",
    { revision: 3, ticket: "fixture" },
    expect.anything(),
  );
  expect(panel.emitted("saved")).toEqual([[3, 4]]);
  expect(panel.text()).toContain("saved");
  expect(panel.find("button").exists()).toBe(false);
});
it("discards a stale ticket and does not print the server error", async () => {
  const panel = mount(LegacySettings);
  await flushPromises();
  confirmDialog.mockResolvedValue(true);
  post.mockRejectedValue(new Error("secret-path"));
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(panel.get('[role="alert"]').text()).not.toContain("secret-path");
  get.mockResolvedValueOnce({ data: { available: false, imported: false } });
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(panel.text()).toBe("");
});
