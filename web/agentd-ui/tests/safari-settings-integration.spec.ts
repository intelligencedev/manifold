import { expect, it, vi } from "vitest";
import { mount } from "@vue/test-utils";
import BrowserSettingsPanel from "@/components/settings/BrowserSettingsPanel.vue";

import { permitLoopbackFixture } from "./support/networkGuard";

const endpoint = process.env.MANIFOLD_TEST_SETTINGS_URL;
it.skipIf(!endpoint || location.origin !== endpoint)(
  "checks through the desktop proxy and clears stale success",
  async () => {
    expect(endpoint).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
    permitLoopbackFixture(endpoint!);
    const panel = mount(BrowserSettingsPanel);
    try {
      const button = panel
        .findAll("button")
        .find((b) => b.text() === "Test Safari connection")!;
      await button.trigger("click");
      expect(button.element.disabled).toBe(true);
      await vi.waitFor(
        () => expect(panel.text()).toContain("Verified by native push."),
        { timeout: 12000 },
      );
      await button.trigger("click");
      expect(panel.text()).not.toContain("Verified");
      await vi.waitFor(
        () =>
          expect(panel.text()).toContain("Install the signed ManifoldProbe"),
        { timeout: 12000 },
      );
      expect(button.element.disabled).toBe(false);
    } finally {
      panel.unmount();
    }
  },
  30000,
);
