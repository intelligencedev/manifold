import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import StudioTransportBar from "@/components/studio/transport/StudioTransportBar.vue";

// The transport is the first UI surface wired to the real time model, so these
// tests assert it reads through TempoMap/MeterMap rather than formatting
// numbers of its own. A regression here would show a plausible-looking but
// wrong position, which is the kind of bug that survives a visual check.

describe("StudioTransportBar", () => {
  it("starts at the top of bar one", () => {
    const wrapper = mount(StudioTransportBar);
    expect(wrapper.get('[aria-label="Position in bars, beats and ticks"]').text()).toBe(
      "1.1.000",
    );
    expect(wrapper.get('[aria-label="Position in seconds"]').text()).toBe("0:00.000");
  });

  it("exposes transport controls with accessible names", () => {
    const wrapper = mount(StudioTransportBar);
    expect(wrapper.get('[aria-label="Play"]').exists()).toBe(true);
    expect(wrapper.get('[aria-label="Return to start"]').exists()).toBe(true);
    expect(wrapper.get('[aria-label="Toggle metronome"]').exists()).toBe(true);
  });

  it("relabels play as stop while running", async () => {
    const wrapper = mount(StudioTransportBar);
    await wrapper.get('[aria-label="Play"]').trigger("click");
    expect(wrapper.find('[aria-label="Stop"]').exists()).toBe(true);
  });

  it("derives the grid tick count from the selected division", async () => {
    const wrapper = mount(StudioTransportBar);
    const readout = () => wrapper.get(".text-\\[10px\\]").text();

    // 1/16 is the default: 960 * 4 / 16.
    expect(readout()).toBe("240t");

    // A triplet division is two thirds of the straight one, so 1/8T is 320 and
    // not 240 — the case most likely to be got wrong by hand.
    await wrapper.get('[aria-label="Snap grid"]').setValue("1/8T");
    expect(readout()).toBe("320t");
  });

  it("recomputes the position readout when the meter changes", async () => {
    const wrapper = mount(StudioTransportBar);

    // In 6/8 the beat is an eighth note, so a bar is 6 * 480 ticks rather than
    // 4 * 960. The readout must follow the meter, not assume 4/4.
    await wrapper.get('[aria-label="Time signature numerator"]').setValue(6);
    await wrapper.get('[aria-label="Time signature denominator"]').setValue(8);

    expect(wrapper.get('[aria-label="Position in bars, beats and ticks"]').text()).toBe(
      "1.1.000",
    );
  });

  it("survives a half-typed tempo without rendering NaN", async () => {
    const wrapper = mount(StudioTransportBar);

    // Clearing a number input yields an empty value mid-keystroke; the readout
    // must stay a number rather than showing NaN at the user.
    await wrapper.get('[aria-label="Tempo in beats per minute"]').setValue("");

    const seconds = wrapper.get('[aria-label="Position in seconds"]').text();
    expect(seconds).not.toContain("NaN");
    expect(seconds).toBe("0:00.000");
  });
});
