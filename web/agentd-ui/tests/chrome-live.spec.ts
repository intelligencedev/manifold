import { expect, it, vi } from "vitest";
import { mount } from "@vue/test-utils";
import ChromeConnection from "@/components/settings/ChromeConnection.vue";
import ChatBrowser from "@/components/chat/ChatBrowser.vue";

import { permitLoopbackFixture } from "./support/networkGuard";

const endpoint = process.env.MANIFOLD_TEST_SETTINGS_URL;
it.skipIf(
  !endpoint ||
    location.origin !== endpoint ||
    process.env.MANIFOLD_CHROME_FIXTURE !== "1",
)(
  "pairs and grants chat access through the desktop proxy",
  async () => {
    expect(endpoint).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
    permitLoopbackFixture(endpoint!);
    const settings = mount(ChromeConnection);
    try {
      await vi.waitFor(() =>
        expect(settings.text()).toContain("Create pairing key"),
      );
      await settings.get("button").trigger("click");
      await vi.waitFor(() =>
        expect(settings.find("input").exists()).toBe(true),
      );
      await vi.waitFor(
        () =>
          expect(settings.get("bdi").text()).toContain(
            process.env.MANIFOLD_WIDE_TEST === "1"
              ? "All HTTPS websites"
              : "https://shop.test",
          ),
        { timeout: 15000 },
      );
      expect(settings.find("input").exists()).toBe(false);
    } finally {
      settings.unmount();
    }
    const chat = mount(ChatBrowser, { props: { chrome: true, chat: "A" } });
    try {
      await vi.waitFor(() => expect(chat.find("dialog").exists()).toBe(true));
      const dialog = chat.get("dialog").element as HTMLDialogElement;
      dialog.showModal = vi.fn();
      await chat.get("button").trigger("click");
      await vi.waitFor(() =>
        expect(
          chat.findAll<HTMLButtonElement>("dialog button").at(-1)!.element
            .disabled,
        ).toBe(false),
      );
      expect(chat.text()).toMatch(/Manifold [0-9A-F]{6}/);
      await chat.findAll("dialog button").at(-1)!.trigger("click");
      await vi.waitFor(() => expect(chat.text()).toContain("Chrome active"));
    } finally {
      chat.unmount();
    }
  },
  25000,
);
