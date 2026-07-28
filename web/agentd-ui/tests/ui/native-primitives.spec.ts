import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import AppButton from "@/components/ui/AppButton.vue";
import AppShell from "@/components/ui/AppShell.vue";
import InspectorPane from "@/components/ui/InspectorPane.vue";
import MAlert from "@/components/ui/MAlert.vue";
import MIconButton from "@/components/ui/MIconButton.vue";
import MStatus from "@/components/ui/MStatus.vue";
import MTabs from "@/components/ui/MTabs.vue";

describe("native UI primitives", () => {
  it("renders run actions as phosphor outlines without a filled success surface", () => {
    const wrapper = mount(AppButton, {
      props: { variant: "run" },
      slots: { default: "Run workflow" },
    });

    expect(wrapper.classes()).toContain("border-live/45");
    expect(wrapper.classes()).toContain("bg-transparent");
    expect(wrapper.text()).toContain("Run workflow");
  });

  it("disables and exposes loading actions", () => {
    const wrapper = mount(AppButton, {
      props: { loading: true },
      attrs: { "aria-label": "Saving" },
    });

    expect(wrapper.attributes("disabled")).toBeDefined();
    expect(wrapper.attributes("aria-busy")).toBe("true");
    expect(wrapper.attributes("aria-label")).toBe("Saving");
  });

  it("forwards an accessible name and emits icon-button clicks", async () => {
    const wrapper = mount(MIconButton, {
      attrs: { "aria-label": "Open inspector" },
      slots: { default: "i" },
    });

    await wrapper.trigger("click");
    expect(wrapper.attributes("aria-label")).toBe("Open inspector");
    expect(wrapper.emitted("click")).toHaveLength(1);
  });

  it("provides textual status semantics even when only the dot is visible", () => {
    const wrapper = mount(MStatus, { props: { state: "run", pulse: true } });

    expect(wrapper.attributes("role")).toBe("status");
    expect(wrapper.attributes("aria-label")).toBe("Running");
    expect(wrapper.get("[aria-hidden='true']").classes()).toContain("bg-live");
  });

  it("renders neutral alerts with a semantic two-pixel status stroke", () => {
    const wrapper = mount(MAlert, {
      props: { state: "warn", label: "Warning" },
      slots: { default: "Check the provider configuration." },
    });

    expect(wrapper.attributes("role")).toBe("status");
    expect(wrapper.classes()).toContain("border-l-2");
    expect(wrapper.text()).toContain("Check the provider configuration.");
  });

  it("exposes tab selection and emits keyboard-compatible button activation", async () => {
    const wrapper = mount(MTabs, {
      props: {
        modelValue: "one",
        tabs: [
          { value: "one", label: "One" },
          { value: "two", label: "Two" },
        ],
      },
    });

    const tabs = wrapper.findAll("[role='tab']");
    expect(tabs[0].attributes("aria-selected")).toBe("true");
    await tabs[1].trigger("click");
    expect(wrapper.emitted("update:modelValue")?.[0]).toEqual(["two"]);
  });

  it("exposes the web host contract and compact sidebar geometry", () => {
    const wrapper = mount(AppShell, {
      props: { sidebarCollapsed: true },
      slots: {
        rail: "Navigation",
        topbar: "Toolbar",
        default: "Content",
      },
    });

    expect(wrapper.attributes("data-host")).toBe("web");
    expect(wrapper.attributes("style")).toContain(
      "var(--app-sidebar-collapsed-width)",
    );
    expect(wrapper.text()).toContain("NavigationToolbarContent");
  });

  it("does not render a closed inspector", async () => {
    const wrapper = mount(InspectorPane, {
      props: { title: "Details", open: false },
      slots: { default: "Metadata" },
    });
    expect(wrapper.find("aside").exists()).toBe(false);

    await wrapper.setProps({ open: true });
    expect(wrapper.get("aside").attributes("class")).toContain(
      "inspector-pane",
    );
    expect(wrapper.get("h2").text()).toBe("Details");
  });
});
