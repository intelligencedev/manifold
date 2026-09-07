import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";

import MKbd from "@/components/ui/MKbd.vue";
import MKnob from "@/components/ui/MKnob.vue";
import MMeter from "@/components/ui/MMeter.vue";
import MNumberScrubber from "@/components/ui/MNumberScrubber.vue";
import MSlider from "@/components/ui/MSlider.vue";
import MToggle from "@/components/ui/MToggle.vue";

function lastEmit(wrapper: ReturnType<typeof mount>, event: string) {
  const emitted = wrapper.emitted(event);
  return emitted?.[emitted.length - 1];
}

describe("MSlider", () => {
  it("exposes the slider ARIA contract", () => {
    const wrapper = mount(MSlider, {
      props: {
        modelValue: 0.5,
        label: "Gain",
        format: (v: number) => `${v} dB`,
      },
    });

    expect(wrapper.attributes("role")).toBe("slider");
    expect(wrapper.attributes("aria-label")).toBe("Gain");
    expect(wrapper.attributes("aria-valuemin")).toBe("0");
    expect(wrapper.attributes("aria-valuemax")).toBe("1");
    expect(wrapper.attributes("aria-valuenow")).toBe("0.5");
    expect(wrapper.attributes("aria-valuetext")).toBe("0.5 dB");
    expect(wrapper.attributes("aria-orientation")).toBe("horizontal");
    expect(wrapper.attributes("tabindex")).toBe("0");
  });

  it("steps with arrows, fine-steps with shift, and jumps with page keys", async () => {
    const wrapper = mount(MSlider, {
      props: { modelValue: 0.5, label: "Gain" },
    });

    await wrapper.trigger("keydown", { key: "ArrowRight" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([0.51]);

    await wrapper.trigger("keydown", { key: "ArrowLeft" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([0.49]);

    await wrapper.trigger("keydown", { key: "ArrowUp", shiftKey: true });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([0.501]);

    await wrapper.trigger("keydown", { key: "PageUp" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([0.6]);

    await wrapper.trigger("keydown", { key: "PageDown" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([0.4]);
  });

  it("snaps to the ends with Home and End", async () => {
    const wrapper = mount(MSlider, {
      props: { modelValue: 5, label: "Steps", min: 0, max: 10, step: 1 },
    });

    await wrapper.trigger("keydown", { key: "Home" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([0]);

    await wrapper.trigger("keydown", { key: "End" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([10]);
  });

  it("supports a vertical orientation", () => {
    const wrapper = mount(MSlider, {
      props: { modelValue: 0.5, label: "Fader", orientation: "vertical" },
    });

    expect(wrapper.attributes("aria-orientation")).toBe("vertical");
    expect(wrapper.attributes("data-orientation")).toBe("vertical");
  });

  it("ignores keyboard and pointer input while disabled", async () => {
    const wrapper = mount(MSlider, {
      props: { modelValue: 0.5, label: "Gain", disabled: true },
    });

    await wrapper.trigger("keydown", { key: "ArrowRight" });
    await wrapper.trigger("pointerdown", { clientX: 10 });

    expect(wrapper.emitted("update:modelValue")).toBeUndefined();
    expect(wrapper.attributes("tabindex")).toBe("-1");
    expect(wrapper.attributes("aria-disabled")).toBe("true");
  });
});

describe("MKnob", () => {
  it("renders a rotary slider with unit-aware value text", () => {
    const wrapper = mount(MKnob, {
      props: {
        modelValue: 40,
        label: "Cutoff",
        min: 0,
        max: 100,
        step: 1,
        unit: "Hz",
      },
    });

    const knob = wrapper.get("[role='slider']");
    expect(knob.attributes("aria-valuenow")).toBe("40");
    expect(knob.attributes("aria-valuetext")).toBe("40 Hz");
    expect(knob.attributes("aria-orientation")).toBe("vertical");
    expect(wrapper.find("svg").exists()).toBe(true);
  });

  it("steps from the keyboard and honours the fine step", async () => {
    const wrapper = mount(MKnob, {
      props: {
        modelValue: 40,
        label: "Cutoff",
        min: 0,
        max: 100,
        step: 1,
        fineStep: 0.1,
      },
    });
    const knob = wrapper.get("[role='slider']");

    await knob.trigger("keydown", { key: "ArrowUp" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([41]);

    await knob.trigger("keydown", { key: "ArrowDown", shiftKey: true });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([39.9]);
  });

  it("resets to the default value on double click", async () => {
    const wrapper = mount(MKnob, {
      props: {
        modelValue: 40,
        label: "Cutoff",
        min: 0,
        max: 100,
        step: 1,
        default: 50,
      },
    });

    await wrapper.get("[role='slider']").trigger("dblclick");
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([50]);
  });

  it("does not emit while disabled", async () => {
    const wrapper = mount(MKnob, {
      props: {
        modelValue: 40,
        label: "Cutoff",
        min: 0,
        max: 100,
        disabled: true,
      },
    });
    const knob = wrapper.get("[role='slider']");

    await knob.trigger("keydown", { key: "ArrowUp" });
    await knob.trigger("dblclick");

    expect(wrapper.emitted("update:modelValue")).toBeUndefined();
    expect(knob.attributes("tabindex")).toBe("-1");
  });

  it("maps a logarithmic curve onto the arc", () => {
    const wrapper = mount(MKnob, {
      props: {
        modelValue: 200,
        label: "Cutoff",
        min: 20,
        max: 20000,
        curve: "log",
      },
    });

    // 200 Hz sits roughly a third of the way up a 20 Hz..20 kHz log sweep.
    expect(wrapper.get("[role='slider']").attributes("aria-valuenow")).toBe(
      "200",
    );
    expect(wrapper.find("path").attributes("d")).toBeTruthy();
  });
});

describe("MToggle", () => {
  it("exposes switch semantics", () => {
    const wrapper = mount(MToggle, {
      props: { modelValue: true, label: "Metronome" },
    });

    expect(wrapper.attributes("role")).toBe("switch");
    expect(wrapper.attributes("aria-checked")).toBe("true");
    expect(wrapper.attributes("aria-label")).toBe("Metronome");
  });

  it("toggles on click, Space and Enter", async () => {
    const wrapper = mount(MToggle, {
      props: { modelValue: false, label: "Metronome" },
    });

    await wrapper.trigger("click");
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([true]);

    await wrapper.trigger("keydown", { key: " " });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([true]);

    await wrapper.trigger("keydown", { key: "Enter" });
    expect(wrapper.emitted("update:modelValue")).toHaveLength(3);
  });

  it("does nothing while disabled", async () => {
    const wrapper = mount(MToggle, {
      props: { modelValue: false, label: "Metronome", disabled: true },
    });

    await wrapper.trigger("click");
    await wrapper.trigger("keydown", { key: "Enter" });

    expect(wrapper.emitted("update:modelValue")).toBeUndefined();
    expect(wrapper.attributes("disabled")).toBeDefined();
  });
});

describe("MNumberScrubber", () => {
  it("renders a spinbutton readout", () => {
    const wrapper = mount(MNumberScrubber, {
      props: {
        modelValue: 120,
        label: "Tempo",
        min: 20,
        max: 300,
        precision: 0,
      },
    });

    expect(wrapper.attributes("role")).toBe("spinbutton");
    expect(wrapper.attributes("aria-label")).toBe("Tempo");
    expect(wrapper.attributes("aria-valuenow")).toBe("120");
    expect((wrapper.element as HTMLInputElement).value).toBe("120");
  });

  it("edits as a text input once focused", async () => {
    const wrapper = mount(MNumberScrubber, {
      props: { modelValue: 120, label: "Tempo", min: 20, max: 300 },
    });

    await wrapper.trigger("focus");
    (wrapper.element as HTMLInputElement).value = "140";
    await wrapper.trigger("input");
    await wrapper.trigger("keydown", { key: "Enter" });

    expect(lastEmit(wrapper, "update:modelValue")).toEqual([140]);
  });

  it("clamps out-of-range typed values", async () => {
    const wrapper = mount(MNumberScrubber, {
      props: { modelValue: 120, label: "Tempo", min: 20, max: 300 },
    });

    await wrapper.trigger("focus");
    (wrapper.element as HTMLInputElement).value = "9000";
    await wrapper.trigger("input");
    await wrapper.trigger("blur");

    expect(lastEmit(wrapper, "update:modelValue")).toEqual([300]);
  });

  it("scrubs with a horizontal pointer drag", async () => {
    const wrapper = mount(MNumberScrubber, {
      props: { modelValue: 120, label: "Tempo", min: 20, max: 300, step: 1 },
    });

    await wrapper.trigger("pointerdown", { clientX: 0 });
    window.dispatchEvent(
      new MouseEvent("pointermove", { clientX: 40, bubbles: true }),
    );
    window.dispatchEvent(new MouseEvent("pointerup", { bubbles: true }));

    expect(lastEmit(wrapper, "update:modelValue")).toEqual([130]);
  });

  it("steps with arrow keys and stays inert when disabled", async () => {
    const wrapper = mount(MNumberScrubber, {
      props: { modelValue: 120, label: "Tempo", step: 5 },
    });
    await wrapper.trigger("keydown", { key: "ArrowUp" });
    expect(lastEmit(wrapper, "update:modelValue")).toEqual([125]);

    const disabled = mount(MNumberScrubber, {
      props: { modelValue: 120, label: "Tempo", disabled: true },
    });
    await disabled.trigger("keydown", { key: "ArrowUp" });
    expect(disabled.emitted("update:modelValue")).toBeUndefined();
    expect(disabled.attributes("disabled")).toBeDefined();
  });
});

describe("MMeter", () => {
  it("reports a normalised level", () => {
    const wrapper = mount(MMeter, { props: { value: 0.25, label: "Master" } });

    expect(wrapper.attributes("role")).toBe("meter");
    expect(wrapper.attributes("aria-label")).toBe("Master");
    expect(wrapper.attributes("aria-valuemin")).toBe("0");
    expect(wrapper.attributes("aria-valuemax")).toBe("1");
    expect(wrapper.attributes("aria-valuenow")).toBe("0.25");
  });

  it("clamps and converts dB values", () => {
    const wrapper = mount(MMeter, {
      props: { value: -30, db: true, minDb: -60 },
    });
    expect(wrapper.attributes("aria-valuenow")).toBe("0.5");
    expect(wrapper.attributes("aria-valuetext")).toBe("-30 dB");

    const hot = mount(MMeter, { props: { value: 4 } });
    expect(hot.attributes("aria-valuenow")).toBe("1");
  });

  it("drives the fill through custom properties rather than DOM churn", async () => {
    const wrapper = mount(MMeter, {
      props: { value: 0.5, segments: 12, peak: 0.9 },
    });
    await wrapper.vm.$nextTick();

    const root = wrapper.element as HTMLElement;
    expect(root.style.getPropertyValue("--m-level")).toBe("0.5");
    expect(root.style.getPropertyValue("--m-peak")).toBe("0.9");
    expect(root.style.getPropertyValue("--m-mask")).toContain(
      "repeating-linear-gradient",
    );
    expect(wrapper.attributes("data-segments")).toBe("12");
    expect(wrapper.find(".m-meter-peak").exists()).toBe(true);

    // Updating the level must not add or remove any elements.
    const before = root.querySelectorAll("*").length;
    await wrapper.setProps({ value: 0.75 });
    expect(root.querySelectorAll("*").length).toBe(before);
    expect(root.style.getPropertyValue("--m-level")).toBe("0.75");
  });

  it("switches to the destructive stroke when clipping", () => {
    const wrapper = mount(MMeter, { props: { value: 1, clip: true } });
    expect(wrapper.attributes("data-clip")).toBe("true");
    expect(wrapper.get(".m-meter-fill").classes()).toContain("bg-destructive");
  });
});

describe("MKbd", () => {
  const originalPlatform = Object.getOwnPropertyDescriptor(
    window.navigator,
    "platform",
  );

  afterEach(() => {
    if (originalPlatform) {
      Object.defineProperty(window.navigator, "platform", originalPlatform);
    }
  });

  function setPlatform(value: string) {
    Object.defineProperty(window.navigator, "platform", {
      value,
      configurable: true,
    });
  }

  it("renders Ctrl for Mod off Apple platforms", () => {
    setPlatform("Linux x86_64");
    const wrapper = mount(MKbd, { props: { keys: "Mod+K" } });

    const keys = wrapper.findAll("kbd").map((k) => k.text());
    expect(keys).toEqual(["Ctrl", "K"]);
    expect(wrapper.attributes("aria-label")).toBe("Ctrl plus K");
  });

  it("renders the command glyph on Apple platforms", () => {
    setPlatform("MacIntel");
    const wrapper = mount(MKbd, { props: { keys: ["Mod", "Shift", "P"] } });

    const keys = wrapper.findAll("kbd").map((k) => k.text());
    expect(keys).toEqual(["⌘", "⇧", "P"]);
    expect(wrapper.attributes("aria-label")).toBe("Command plus Shift plus P");
  });

  it("maps named keys and hides the glyphs from assistive tech", () => {
    setPlatform("Linux x86_64");
    const wrapper = mount(MKbd, { props: { keys: "Escape" } });

    expect(wrapper.get("kbd").text()).toBe("Esc");
    expect(wrapper.get("kbd").attributes("aria-hidden")).toBe("true");
  });
});
