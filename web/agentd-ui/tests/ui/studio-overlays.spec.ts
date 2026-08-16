import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import MContextMenu from "@/components/ui/MContextMenu.vue";
import MDialog from "@/components/ui/MDialog.vue";
import MPopover from "@/components/ui/MPopover.vue";
import MTooltip from "@/components/ui/MTooltip.vue";

describe("MTooltip", () => {
  it("shows on hover and on focus, and links the trigger by aria-describedby", async () => {
    const wrapper = mount(MTooltip, {
      props: { content: "Toggle metronome", delay: 0 },
      slots: { default: "<button>M</button>" },
    });

    expect(wrapper.find("[role='tooltip']").exists()).toBe(false);
    expect(wrapper.attributes("aria-describedby")).toBeUndefined();

    await wrapper.trigger("mouseenter");
    const tip = wrapper.get("[role='tooltip']");
    expect(tip.text()).toBe("Toggle metronome");
    expect(wrapper.attributes("aria-describedby")).toBe(tip.attributes("id"));

    await wrapper.trigger("mouseleave");
    expect(wrapper.find("[role='tooltip']").exists()).toBe(false);

    await wrapper.trigger("focusin");
    expect(wrapper.find("[role='tooltip']").exists()).toBe(true);

    await wrapper.trigger("focusout");
    expect(wrapper.find("[role='tooltip']").exists()).toBe(false);
  });

  it("dismisses on Escape", async () => {
    const wrapper = mount(MTooltip, {
      props: { content: "Toggle metronome", delay: 0 },
      slots: { default: "<button>M</button>" },
    });

    await wrapper.trigger("focusin");
    expect(wrapper.find("[role='tooltip']").exists()).toBe(true);

    await wrapper.trigger("keydown", { key: "Escape" });
    expect(wrapper.find("[role='tooltip']").exists()).toBe(false);
  });

  it("honours a delay before appearing", async () => {
    const wrapper = mount(MTooltip, {
      props: { content: "Later", delay: 50 },
      slots: { default: "<button>M</button>" },
    });

    await wrapper.trigger("mouseenter");
    expect(wrapper.find("[role='tooltip']").exists()).toBe(false);

    await new Promise((resolve) => setTimeout(resolve, 70));
    await wrapper.vm.$nextTick();
    expect(wrapper.find("[role='tooltip']").exists()).toBe(true);
  });

  it("stays hidden while disabled", async () => {
    const wrapper = mount(MTooltip, {
      props: { content: "Nope", delay: 0, disabled: true },
      slots: { default: "<button>M</button>" },
    });

    await wrapper.trigger("mouseenter");
    expect(wrapper.find("[role='tooltip']").exists()).toBe(false);
  });
});

describe("MPopover", () => {
  const slots = {
    trigger: "<button id='pop-trigger'>Open</button>",
    default: "<button id='pop-action'>Act</button>",
  };

  it("opens from the trigger and reports state", async () => {
    const wrapper = mount(MPopover, { slots, attachTo: document.body });

    expect(wrapper.find("[role='dialog']").exists()).toBe(false);
    await wrapper.get("[data-popover-trigger]").trigger("click");

    expect(wrapper.find("[role='dialog']").exists()).toBe(true);
    expect(wrapper.emitted("update:open")?.[0]).toEqual([true]);
    wrapper.unmount();
  });

  it("moves focus into the panel and returns it to the trigger on Escape", async () => {
    const wrapper = mount(MPopover, { slots, attachTo: document.body });

    await wrapper.get("[data-popover-trigger]").trigger("click");
    await wrapper.vm.$nextTick();
    expect(document.activeElement?.id).toBe("pop-action");

    await wrapper.get("[role='dialog']").trigger("keydown", { key: "Escape" });
    expect(wrapper.find("[role='dialog']").exists()).toBe(false);
    expect(document.activeElement?.id).toBe("pop-trigger");
    wrapper.unmount();
  });

  it("traps Tab inside the open panel", async () => {
    const wrapper = mount(MPopover, { slots, attachTo: document.body });
    await wrapper.get("[data-popover-trigger]").trigger("click");
    await wrapper.vm.$nextTick();

    const panel = wrapper.get("[role='dialog']");
    await panel.trigger("keydown", { key: "Tab" });
    expect(document.activeElement?.id).toBe("pop-action");
    wrapper.unmount();
  });

  it("closes on an outside pointerdown", async () => {
    const wrapper = mount(MPopover, { slots, attachTo: document.body });
    await wrapper.get("[data-popover-trigger]").trigger("click");
    expect(wrapper.find("[role='dialog']").exists()).toBe(true);

    document.body.dispatchEvent(
      new MouseEvent("pointerdown", { bubbles: true }),
    );
    await wrapper.vm.$nextTick();
    expect(wrapper.find("[role='dialog']").exists()).toBe(false);
    wrapper.unmount();
  });

  it("does not open while disabled", async () => {
    const wrapper = mount(MPopover, { slots, props: { disabled: true } });
    await wrapper.get("[data-popover-trigger]").trigger("click");
    expect(wrapper.find("[role='dialog']").exists()).toBe(false);
  });
});

describe("MContextMenu", () => {
  const items = [
    { id: "rename", label: "Rename" },
    { id: "duplicate", label: "Duplicate", disabled: true },
    { id: "delete", label: "Delete", danger: true, separatorBefore: true },
  ];

  function open() {
    const wrapper = mount(MContextMenu, {
      props: { items },
      slots: { default: "<div id='target'>Clip</div>" },
      attachTo: document.body,
    });
    return wrapper;
  }

  it("opens on right click with menu semantics", async () => {
    const wrapper = open();
    await wrapper.get("#target").trigger("contextmenu", {
      clientX: 24,
      clientY: 32,
    });

    const menu = wrapper.get("[role='menu']");
    expect(menu.attributes("aria-label")).toBe("Context menu");
    expect(menu.attributes("style")).toContain("left: 24px");

    const entries = wrapper.findAll("[role='menuitem']");
    expect(entries).toHaveLength(3);
    expect(entries[1].attributes("aria-disabled")).toBe("true");
    expect(wrapper.find("[role='separator']").exists()).toBe(true);
    wrapper.unmount();
  });

  it("navigates with arrows, skipping disabled items, and activates with Enter", async () => {
    const wrapper = open();
    await wrapper
      .get("#target")
      .trigger("contextmenu", { clientX: 0, clientY: 0 });

    const menu = wrapper.get("[role='menu']");
    expect(
      wrapper.findAll("[role='menuitem']")[0].attributes("data-active"),
    ).toBe("true");

    await menu.trigger("keydown", { key: "ArrowDown" });
    const entries = wrapper.findAll("[role='menuitem']");
    expect(entries[1].attributes("data-active")).toBeUndefined();
    expect(entries[2].attributes("data-active")).toBe("true");

    await menu.trigger("keydown", { key: "Enter" });
    expect(wrapper.emitted("select")?.[0]).toEqual(["delete"]);
    expect(wrapper.find("[role='menu']").exists()).toBe(false);
    wrapper.unmount();
  });

  it("emits on click but ignores disabled entries", async () => {
    const wrapper = open();
    await wrapper
      .get("#target")
      .trigger("contextmenu", { clientX: 0, clientY: 0 });

    await wrapper.findAll("[role='menuitem']")[1].trigger("click");
    expect(wrapper.emitted("select")).toBeUndefined();
    expect(wrapper.find("[role='menu']").exists()).toBe(true);

    await wrapper.findAll("[role='menuitem']")[0].trigger("click");
    expect(wrapper.emitted("select")?.[0]).toEqual(["rename"]);
    wrapper.unmount();
  });

  it("closes on Escape and on an outside pointerdown", async () => {
    const wrapper = open();
    await wrapper
      .get("#target")
      .trigger("contextmenu", { clientX: 0, clientY: 0 });
    await wrapper.get("[role='menu']").trigger("keydown", { key: "Escape" });
    expect(wrapper.find("[role='menu']").exists()).toBe(false);

    await wrapper
      .get("#target")
      .trigger("contextmenu", { clientX: 0, clientY: 0 });
    document.body.dispatchEvent(
      new MouseEvent("pointerdown", { bubbles: true }),
    );
    await wrapper.vm.$nextTick();
    expect(wrapper.find("[role='menu']").exists()).toBe(false);
    wrapper.unmount();
  });

  it("does not open while disabled", async () => {
    const wrapper = mount(MContextMenu, {
      props: { items, disabled: true },
      slots: { default: "<div id='target'>Clip</div>" },
    });
    await wrapper
      .get("#target")
      .trigger("contextmenu", { clientX: 0, clientY: 0 });
    expect(wrapper.find("[role='menu']").exists()).toBe(false);
  });
});

describe("MDialog", () => {
  function panel() {
    return document.body.querySelector<HTMLElement>("[role='dialog']");
  }

  it("renders nothing while closed", () => {
    const wrapper = mount(MDialog, {
      props: { open: false, title: "Export" },
      slots: { default: "<p>Body</p>" },
    });
    expect(panel()).toBeNull();
    wrapper.unmount();
  });

  it("exposes modal semantics and the footer slot", async () => {
    const wrapper = mount(MDialog, {
      props: { open: true, title: "Export", size: "lg" },
      slots: {
        default: "<p>Body</p>",
        footer: "<button id='dlg-confirm'>Confirm</button>",
      },
      attachTo: document.body,
    });
    await wrapper.vm.$nextTick();

    const el = panel()!;
    expect(el).not.toBeNull();
    expect(el.getAttribute("aria-modal")).toBe("true");
    expect(el.getAttribute("aria-label")).toBe("Export");
    expect(el.className).toContain("max-w-[820px]");
    expect(el.textContent).toContain("Body");
    expect(el.querySelector("#dlg-confirm")).not.toBeNull();
    wrapper.unmount();
  });

  it("focuses the first control, traps Tab, and restores focus on close", async () => {
    const opener = document.createElement("button");
    opener.id = "opener";
    document.body.append(opener);
    opener.focus();

    const wrapper = mount(MDialog, {
      props: { open: false, title: "Export" },
      slots: { footer: "<button id='dlg-confirm'>Confirm</button>" },
      attachTo: document.body,
    });

    await wrapper.setProps({ open: true });
    await wrapper.vm.$nextTick();
    expect(document.activeElement?.id).toBe("dlg-confirm");

    const el = panel()!;
    el.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Tab", bubbles: true }),
    );
    expect(document.activeElement?.id).toBe("dlg-confirm");

    await wrapper.setProps({ open: false });
    expect(document.activeElement?.id).toBe("opener");

    wrapper.unmount();
    opener.remove();
  });

  it("closes on Escape and on an overlay click", async () => {
    const wrapper = mount(MDialog, {
      props: { open: true, title: "Export" },
      slots: { default: "<p>Body</p>" },
      attachTo: document.body,
    });
    await wrapper.vm.$nextTick();

    panel()!.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
    );
    expect(wrapper.emitted("update:open")?.[0]).toEqual([false]);
    expect(wrapper.emitted("close")).toHaveLength(1);

    const overlay = document.body.querySelector<HTMLElement>(
      "[role='presentation']",
    )!;
    overlay.dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
    expect(wrapper.emitted("update:open")).toHaveLength(2);
    wrapper.unmount();
  });
});
