import { enableAutoUnmount, mount } from "@vue/test-utils";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import StudioTransportBar from "@/components/studio/transport/StudioTransportBar.vue";
import { useStudioStore } from "@/stores/studio/studioStore";

// Component coverage for the transport bar. It is the surface that says whether
// audio is running, so a wrong readout here is a wrong answer to "is this
// working?" — the one question the bar exists to answer.
//
// (These live in their own file rather than transport.spec.ts, which covers the
// engine's Transport class. An earlier version of this suite was lost by being
// written to that filename; the total test count still rose, so nothing flagged
// it.)

describe("StudioTransportBar", () => {
  // Unmount between tests: a component left mounted keeps its watchers alive
  // against a store that beforeEach has already replaced, which makes results
  // depend on declaration order.
  enableAutoUnmount(afterEach);

  let pinia: ReturnType<typeof createPinia>;

  beforeEach(() => {
    pinia = createPinia();
    setActivePinia(pinia);
  });

  /**
   * Mounts with the test's own pinia installed on the app.
   *
   * Relying on the ambient active instance turned out not to isolate: state set
   * in one test was still visible in the next, which made results depend on
   * declaration order.
   */
  const mountBar = () =>
    mount(StudioTransportBar, { global: { plugins: [pinia] } });

  it("starts at the top of bar one", () => {
    const wrapper = mountBar();
    expect(
      wrapper.get('[aria-label="Position in bars, beats and ticks"]').text(),
    ).toBe("1.1.000");
    expect(wrapper.get('[aria-label="Position in seconds"]').text()).toBe(
      "0:00.000",
    );
  });

  it("exposes transport controls with accessible names", () => {
    const wrapper = mountBar();
    expect(wrapper.get('[aria-label="Play"]').exists()).toBe(true);
    expect(wrapper.get('[aria-label="Return to start"]').exists()).toBe(true);
    expect(wrapper.get('[aria-label="Toggle loop"]').exists()).toBe(true);
  });

  // Browsers refuse to start audio without a gesture, so the honest state is
  // "click play", not "broken" and not a silent pretence of readiness.
  it("says audio needs a click before it has started", () => {
    const wrapper = mountBar();
    expect(wrapper.text()).toContain("CLICK PLAY");
  });

  it("reflects the engine's running and playing state", async () => {
    const wrapper = mountBar();
    const studio = useStudioStore(pinia);

    studio.engineStatus = "running";
    await wrapper.vm.$nextTick();
    expect(wrapper.text()).toContain("READY");

    studio.playing = true;
    await wrapper.vm.$nextTick();
    expect(wrapper.text()).toContain("PLAYING");
    expect(wrapper.find('[aria-label="Stop"]').exists()).toBe(true);
  });

  it("surfaces an audio error rather than looking idle", async () => {
    const wrapper = mountBar();
    const studio = useStudioStore(pinia);

    studio.engineStatus = "error";
    await wrapper.vm.$nextTick();
    expect(wrapper.text()).toContain("AUDIO ERROR");
  });

  // An xrun is a dropout the user just heard; hiding it would leave them
  // guessing why the audio glitched.
  it("shows dropouts when the engine reports them", async () => {
    const wrapper = mountBar();
    const studio = useStudioStore(pinia);

    studio.engineOverruns = 3;
    await wrapper.vm.$nextTick();
    expect(wrapper.text()).toContain("3 xrun");
  });

  it("follows the worklet's position rather than a local clock", async () => {
    const wrapper = mountBar();
    const studio = useStudioStore(pinia);

    // One bar of 4/4 at PPQ 960.
    studio.positionTick = 3840;
    await wrapper.vm.$nextTick();
    expect(
      wrapper.get('[aria-label="Position in bars, beats and ticks"]').text(),
    ).toBe("2.1.000");
    // Two seconds at 120 BPM.
    expect(wrapper.get('[aria-label="Position in seconds"]').text()).toBe(
      "0:02.000",
    );
  });

  it("derives the grid tick count from the selected division", async () => {
    const wrapper = mountBar();
    const readout = () => wrapper.get('[data-testid="grid-ticks"]').text();

    expect(readout()).toBe("240t");
    // A triplet division is two thirds of the straight one, so 1/8T is 320 and
    // not 240 — the case most likely to be got wrong by hand.
    await wrapper.get('[aria-label="Snap grid"]').setValue("1/8T");
    expect(readout()).toBe("320t");
  });

  it("survives a half-typed tempo without rendering NaN", async () => {
    const wrapper = mountBar();
    await wrapper.get('[aria-label="Tempo in beats per minute"]').setValue("");

    const seconds = wrapper.get('[aria-label="Position in seconds"]').text();
    expect(seconds).not.toContain("NaN");
    expect(seconds).toBe("0:00.000");
  });

  it("shows the master level as a meter", async () => {
    const wrapper = mountBar();
    const meter = wrapper.find("canvas[role=img]");

    // Drawn through the renderer seam rather than as stacked divs, so the same
    // surface can be a waveform later without being rebuilt.
    expect(meter.exists()).toBe(true);
    // Decibels, not percent of linear amplitude: half amplitude is -6 dB, not
    // "50%", and a percentage readout is not a thing anyone mixes against.
    expect(meter.attributes("aria-label")).toContain("Master level");
    expect(meter.attributes("aria-label")).toContain("silent");
  });
});
