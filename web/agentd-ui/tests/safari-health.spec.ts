import { expect, it, vi } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import BrowserSettingsPanel from "@/components/settings/BrowserSettingsPanel.vue";
import { apiClient } from "@/api/clientCore";
vi.mock("@/api/clientCore", () => ({
  apiClient: {
    request: vi.fn().mockResolvedValue({ status: 204 }),
    post: vi.fn(),
  },
}));
it("checks only on demand even without Chromium and clears previous verification", async () => {
  const wrapper = mount(BrowserSettingsPanel, {
    global: { stubs: { AppButton: { template: "<button><slot/></button>" } } },
  });
  await flushPromises();
  const post = vi.mocked(apiClient.post);
  expect(post).not.toHaveBeenCalled();
  post
    .mockResolvedValueOnce({ data: { status: "native" } })
    .mockResolvedValueOnce({ data: { status: "unpaired" } })
    .mockRejectedValueOnce(Error("secret"));
  const button = wrapper.get("button");
  await button.trigger("click");
  await flushPromises();
  expect(post).toHaveBeenCalledWith("/browser/safari/health", undefined, {
    headers: { "X-Manifold-Browser": "1" },
  });
  expect(wrapper.text()).toContain("Verified by native push");
  await button.trigger("click");
  await flushPromises();
  expect(wrapper.text()).not.toContain("Verified");
  expect(wrapper.text()).toContain("Pair a profile");
  await button.trigger("click");
  await flushPromises();
  expect(wrapper.text()).toContain("Check failed");
  expect(wrapper.text()).not.toContain("secret");
  wrapper.unmount();
});
