import { flushPromises, mount } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import { browserSettings } from "@/api/browser";
import BrowserSettingsPanel from "@/components/settings/BrowserSettingsPanel.vue";
vi.mock("@/api/browser", () => ({ browserSettings: vi.fn() }));
it("saves the owner revision and narrower policy without changing the host", async () => {
  const prefs = { revision: 4, paused: false, textOnly: false, noEdits: true };
  const api = vi.mocked(browserSettings).mockResolvedValue({
    preferences: { ...prefs },
    sites: ["https://fixture.invalid"],
    drafts: false,
  });
  const w = mount(BrowserSettingsPanel);
  await flushPromises();
  expect(w.text()).toContain("https://fixture.invalid");
  await w.findAll("input")[1].setValue(true);
  await w.get("button").trigger("click");
  await flushPromises();
  expect(api).toHaveBeenLastCalledWith({ ...prefs, textOnly: true });
  expect(w.text()).toContain("Preferences saved");
  w.unmount();
});

it("explains a missing isolated runtime without exposing permission controls", async () => {
  vi.mocked(browserSettings).mockResolvedValueOnce({ unavailable: true });
  const w = mount(BrowserSettingsPanel);
  await flushPromises();
  expect(w.text()).toContain("Chat is still available");
  expect(w.find("input").exists()).toBe(false);
  w.unmount();
});
