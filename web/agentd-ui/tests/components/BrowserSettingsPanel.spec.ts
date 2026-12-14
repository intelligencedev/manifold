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
    chrome: false,
    managed: true,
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

it("lets Chrome work without the managed runtime and reloads on conflicts", async () => {
  const preferences = {
    revision: 3,
    paused: false,
    textOnly: true,
    noEdits: true,
  };
  const policy = {
    preferences: { ...preferences },
    chrome: true,
    managed: false,
    sites: [],
    drafts: true,
  };
  const api = vi
    .mocked(browserSettings)
    .mockResolvedValueOnce(policy)
    .mockRejectedValueOnce(new Error("conflict"))
    .mockResolvedValueOnce({
      ...policy,
      preferences: { ...preferences, revision: 4 },
    });
  const w = mount(BrowserSettingsPanel);
  await flushPromises();
  expect(w.text()).toContain("Applies to connected Chrome.");
  expect(w.text()).not.toContain("Approved sites");
  await w.get("input").setValue(true);
  await w.get("fieldset button").trigger("click");
  await flushPromises();
  expect(api).toHaveBeenLastCalledWith({ ...preferences, paused: true });
  expect(w.get("fieldset button").attributes("disabled")).toBeDefined();
  expect(w.get("[role=alert]").text()).toContain("Reload");
  await w.findAll("button")[1].trigger("click");
  await flushPromises();
  expect(w.get("input").element.checked).toBe(false);
  expect(w.find("[role=alert]").exists()).toBe(false);
  w.unmount();
});
