import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import SplitView from "@/components/ui/SplitView.vue";

describe("SplitView", () => {
  it("keeps the existing two-column layout when not resizable", () => {
    const wrapper = mount(SplitView, {
      slots: { secondary: "Sources", default: "Detail" },
    });

    expect(wrapper.classes()).toContain(
      "grid-cols-[var(--split-primary,220px)_minmax(0,1fr)]",
    );
    expect(wrapper.attributes("style")).toBeUndefined();
    expect(wrapper.find("[role='separator']").exists()).toBe(false);
    expect(wrapper.get("aside").classes()).toContain("split-view-source");
    expect(wrapper.text()).toContain("SourcesDetail");
  });

  it("drops the secondary pane when secondary is false", () => {
    const wrapper = mount(SplitView, {
      props: { secondary: false },
      slots: { secondary: "Sources", default: "Detail" },
    });

    expect(wrapper.find("aside").exists()).toBe(false);
    expect(wrapper.find("[role='separator']").exists()).toBe(false);
  });

  it("renders a keyboard-reachable separator when resizable", () => {
    const wrapper = mount(SplitView, {
      props: { resizable: true, primarySize: 220 },
      slots: { secondary: "Sources", default: "Detail" },
    });

    const divider = wrapper.get("[role='separator']");
    expect(divider.attributes("tabindex")).toBe("0");
    expect(divider.attributes("aria-orientation")).toBe("vertical");
    expect(divider.attributes("aria-label")).toBe("Resize panels");
    expect(divider.attributes("aria-valuenow")).toBe("220");
    expect(divider.attributes("aria-valuemin")).toBe("140");
    expect(wrapper.classes()).toContain(
      "grid-cols-[var(--split-primary,220px)_auto_minmax(0,1fr)]",
    );
    expect(wrapper.attributes("style")).toContain("--split-primary: 220px");
  });

  it("moves with arrow keys and snaps with Home and End", async () => {
    const wrapper = mount(SplitView, {
      props: { resizable: true, primarySize: 220, keyboardStep: 16 },
      slots: { secondary: "Sources", default: "Detail" },
    });
    const divider = wrapper.get("[role='separator']");

    await divider.trigger("keydown", { key: "ArrowRight" });
    expect(wrapper.emitted("update:primarySize")?.at(-1)).toEqual([236]);

    await divider.trigger("keydown", { key: "ArrowLeft" });
    expect(wrapper.emitted("update:primarySize")?.at(-1)).toEqual([204]);

    await divider.trigger("keydown", { key: "ArrowRight", shiftKey: true });
    expect(wrapper.emitted("update:primarySize")?.at(-1)).toEqual([221]);

    await divider.trigger("keydown", { key: "Home" });
    expect(wrapper.emitted("update:primarySize")?.at(-1)).toEqual([140]);

    await divider.trigger("keydown", { key: "End" });
    expect(wrapper.emitted("update:primarySize")?.at(-1)).toEqual([640]);
  });

  it("honours minPrimary and maxPrimary", async () => {
    const wrapper = mount(SplitView, {
      props: {
        resizable: true,
        primarySize: 160,
        minPrimary: 160,
        maxPrimary: 300,
      },
      slots: { secondary: "Sources", default: "Detail" },
    });
    const divider = wrapper.get("[role='separator']");

    await divider.trigger("keydown", { key: "ArrowLeft" });
    expect(wrapper.emitted("update:primarySize")).toBeUndefined();

    await divider.trigger("keydown", { key: "End" });
    expect(wrapper.emitted("update:primarySize")?.at(-1)).toEqual([300]);
  });

  it("resizes with a pointer drag", async () => {
    const wrapper = mount(SplitView, {
      props: { resizable: true, primarySize: 220 },
      slots: { secondary: "Sources", default: "Detail" },
    });

    await wrapper.get("[role='separator']").trigger("pointerdown", {
      clientX: 220,
    });
    window.dispatchEvent(
      new MouseEvent("pointermove", { clientX: 260, bubbles: true }),
    );
    expect(wrapper.emitted("update:primarySize")?.at(-1)).toEqual([260]);

    window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true }));
    window.dispatchEvent(
      new MouseEvent("pointermove", { clientX: 400, bubbles: true }),
    );
    expect(wrapper.emitted("update:primarySize")).toHaveLength(1);
  });
});
