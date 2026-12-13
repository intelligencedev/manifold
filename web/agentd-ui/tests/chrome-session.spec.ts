import { it, expect, vi } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";
import ChatBrowser from "@/components/chat/ChatBrowser.vue";
import ChromeConnection from "@/components/settings/ChromeConnection.vue";
import { apiClient } from "@/api/clientCore";
vi.mock("@/api/clientCore", () => ({ apiClient: { request: vi.fn() } }));
const request = vi.mocked(apiClient.request);
const site = "https://shop.test";
it("keeps the pairing invitation in settings and clears it on connection", async () => {
  request.mockResolvedValueOnce({ status: 200, data: { connected: false } });
  const panel = mount(ChromeConnection);
  await flushPromises();
  request.mockResolvedValueOnce({
    status: 200,
    data: { invitation: "fixture-only" },
  });
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(request).toHaveBeenLastCalledWith({
    method: "POST",
    url: "/browser/chrome/connection",
    headers: { "X-Manifold-Browser": "1" },
  });
  expect((panel.get("input").element as HTMLInputElement).value).toBe(
    "fixture-only",
  );
  request.mockResolvedValueOnce({
    status: 200,
    data: { connected: true, origin: site },
  });
  await panel.findAll("button").at(-1)!.trigger("click");
  await flushPromises();
  expect(panel.find("input").exists()).toBe(false);
  expect(panel.text()).toContain(site);
  panel.unmount();
});
it("grants the selected origin to this chat and stops it", async () => {
  const data = { project: "p", origins: [site] };
  request.mockResolvedValue({ status: 200, data });
  const panel = mount(ChatBrowser, { props: { chat: "A", chrome: true } });
  await flushPromises();
  const dialog = panel.get("dialog").element as HTMLDialogElement;
  dialog.showModal = vi.fn();
  await panel.get("button").trigger("click");
  await flushPromises();
  request.mockResolvedValueOnce({
    status: 200,
    data: { ...data, origin: site },
  });
  await panel.findAll("dialog button").at(-1)!.trigger("click");
  await flushPromises();
  expect(request).toHaveBeenLastCalledWith({
    method: "POST",
    url: "/browser/chrome/session",
    params: { session_id: "A" },
    headers: { "X-Manifold-Browser": "1" },
    data: { project: "p", origin: site },
  });
  expect(panel.text()).toContain("Chrome active");
  await panel.findAll("dialog button").at(-1)!.trigger("click");
  await flushPromises();
  expect(request).toHaveBeenLastCalledWith(
    expect.objectContaining({
      method: "DELETE",
      url: "/browser/chrome/session",
      params: { session_id: "A" },
    }),
  );
  expect(panel.text()).not.toContain("Chrome active");
  panel.unmount();
});
it("keeps Chrome discoverable before pairing and refreshes the same chat after connecting", async () => {
  let connected = false;
  request.mockImplementation(async (cfg) => ({
    status: 200,
    data: cfg.url?.endsWith("connection")
      ? { connected }
      : connected
        ? { origins: [site], project: "p" }
        : { disconnected: true },
  }));
  const panel = mount(ChatBrowser, { props: { chat: "A", chrome: true } });
  await flushPromises();
  expect(panel.text()).toContain("Chrome · Connect");
  const dialog = panel.get("dialog").element as HTMLDialogElement;
  dialog.showModal = vi.fn();
  await panel.get("button").trigger("click");
  await flushPromises();
  expect(panel.text()).toContain("Create pairing key");
  expect(panel.findAll("button").map((b) => b.text())).not.toContain("Allow");
  connected = true;
  await panel
    .findAll("button")
    .find((b) => b.text() === "Refresh")!
    .trigger("click");
  await flushPromises();
  expect(panel.findAll("button").map((b) => b.text())).toContain("Allow");
  expect(panel.text()).not.toContain("Create pairing key");
  panel.unmount();
});

it("prepares the bundled folder only on request and flags legacy or mismatched connections", async () => {
  const install = vi
    .fn()
    .mockResolvedValue("/fixture/Manifold-for-Chrome-0.7.0");
  vi.stubGlobal("go", {
    desktop: {
      Browser: {
        ChromeExtensionVersion: async () => "0.7.0",
        InstallChromeExtension: install,
      },
    },
  });
  const { default: Installer } =
    await import("@/components/settings/ChromeInstaller.vue");
  const panel = mount(Installer, { props: { connected: true } });
  try {
    await flushPromises();
    expect(panel.text()).toContain("did not report");
    expect(install).not.toHaveBeenCalled();
    await panel.setProps({ version: "0.6.0" });
    expect(panel.text()).toContain("Disconnect Chrome");
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(panel.text()).toContain("/fixture/Manifold-for-Chrome-0.7.0");
    expect(panel.text()).toContain("Load unpacked");
    await panel.setProps({ version: "0.7.0" });
    expect(panel.text()).not.toContain("Disconnect Chrome");
    install.mockRejectedValueOnce(new Error("unwritable"));
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(panel.get("[role=alert]").text()).toContain("write access");
  } finally {
    panel.unmount();
    vi.unstubAllGlobals();
  }
});
