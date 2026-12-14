import { mount, flushPromises } from "@vue/test-utils";
import { beforeEach, expect, it, vi } from "vitest";
import ModelSettings from "@/components/settings/ModelSettings.vue";
import { normalizeAgentdSettings } from "@/config/settingsDraft";

const { post, confirmDialog } = vi.hoisted(() => ({
  post: vi.fn(),
  confirmDialog: vi.fn(),
}));
vi.mock("@/api/client", () => ({ apiClient: { post } }));
vi.mock("@/composables/dialogs", () => ({ confirmDialog }));
const settings = {
  ...normalizeAgentdSettings(),
  providerRevision: 4,
  settingsRevision: 4,
  llmModel: "model",
  llmApiKey: "private-key",
  llmBaseUrl: "https://private.invalid",
  summaryEnabled: true,
  summaryModel: "summarizer",
};
function panel() {
  return mount(ModelSettings, { props: { settings, saving: false } });
}
beforeEach(() => vi.resetAllMocks());
it("keeps credentials and private endpoints off the role list", async () => {
  const w = panel();
  expect(w.text()).not.toContain("private");
  expect(w.text()).toContain("summarizer");
  const buttons = w.findAll("button");
  for (const button of buttons.slice(2)) await button.trigger("click");
  expect(w.emitted("section")).toEqual([
    ["summarization"],
    ["embeddings"],
    ["integrations"],
    ["general"],
  ]);
  await buttons[0]!.trigger("click");
  expect(w.emitted("change")).toHaveLength(1);
});
it("confirms before disconnecting and never sends credentials", async () => {
  const w = panel();
  const button = w.findAll("button")[1]!;
  confirmDialog.mockResolvedValueOnce(false).mockResolvedValueOnce(true);
  post.mockResolvedValue({ data: { revision: 5 } });
  await button.trigger("click");
  await flushPromises();
  expect(post).not.toHaveBeenCalled();
  await button.trigger("click");
  await flushPromises();
  expect(post).toHaveBeenCalledWith("/settings/provider/disconnect", {
    revision: 4,
  });
  expect(w.emitted("disconnected")).toEqual([[4, 5]]);
  await w.setProps({
    settings: {
      ...settings,
      providerRevision: undefined,
      disconnectPending: true,
    },
  });
  expect(w.get("[role=status]").text()).toContain("Quit Manifold");
});
it("reports stale edits without assuming a disconnect", async () => {
  const w = panel();
  confirmDialog.mockResolvedValue(true);
  post.mockRejectedValue({ response: { status: 409 }, message: "private-key" });
  await w.findAll("button")[1]!.trigger("click");
  await flushPromises();
  expect(w.get("[role=alert]").text()).toContain("Reload");
  expect(w.text()).not.toContain("private");
  expect(w.emitted("disconnected")).toBeUndefined();
});
