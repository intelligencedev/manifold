import { enableAutoUnmount, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";

import OnScreenKeyboard from "@/components/studio/keyboard/OnScreenKeyboard.vue";
import { OnScreenMidiSource, type MidiMessage } from "@/lib/studio/midi";

/**
 * Component coverage for the keyboard.
 *
 * jsdom gives every element a zero-sized rect, so the component's geometry is
 * stubbed here. That is honest about what this can check: the source's own
 * tests cover what a press means, `layoutKeys` covers where a key is, and these
 * cover that pointer events reach the source at all — the wiring neither of the
 * others can see.
 */
function harness(from = 60, to = 71) {
  const source = new OnScreenMidiSource({ now: () => 0 });
  const seen: MidiMessage[] = [];
  source.subscribe((event) => seen.push(event.message));

  const wrapper = mount(OnScreenKeyboard, { props: { source, from, to } });

  // jsdom measures everything as zero, which the component reads as "not laid
  // out yet" and correctly ignores.
  const root = wrapper.element as HTMLElement;
  root.getBoundingClientRect = () =>
    ({ left: 0, top: 0, width: 700, height: 100 }) as DOMRect;
  root.setPointerCapture = () => {};
  root.releasePointerCapture = () => {};

  return { wrapper, source, seen };
}

function pointer(over: Partial<PointerEvent> = {}) {
  return {
    pointerId: 1,
    clientX: 0,
    clientY: 50,
    buttons: 1,
    ...over,
  };
}

describe("OnScreenKeyboard", () => {
  enableAutoUnmount(afterEach);

  it("draws a key per note in range", () => {
    const { wrapper } = harness(60, 71);
    // Twelve semitones: seven white and five black.
    expect(wrapper.findAll("[data-note]")).toHaveLength(12);
  });

  it("plays the key under the pointer", async () => {
    const { wrapper, seen } = harness(60, 71);
    await wrapper.trigger("pointerdown", pointer({ clientX: 10 }));
    expect(seen[0]).toMatchObject({ type: "note_on", note: 60 });
  });

  it("releases on pointer up", async () => {
    const { wrapper, seen } = harness();
    await wrapper.trigger("pointerdown", pointer({ clientX: 10 }));
    await wrapper.trigger("pointerup", pointer({ clientX: 10 }));
    expect(seen.map((m) => m.type)).toEqual(["note_on", "note_off"]);
  });

  it("ignores a move with no button held", async () => {
    const { wrapper, seen } = harness();
    await wrapper.trigger("pointermove", pointer({ clientX: 10, buttons: 0 }));
    // A mouse crossing the keyboard is not playing anything.
    expect(seen).toEqual([]);
  });

  it("glides between keys while held", async () => {
    const { wrapper, seen } = harness(60, 71);
    await wrapper.trigger("pointerdown", pointer({ clientX: 10 }));
    await wrapper.trigger("pointermove", pointer({ clientX: 690 }));

    expect(seen[0]).toMatchObject({ type: "note_on", note: 60 });
    expect(seen[1]).toMatchObject({ type: "note_off", note: 60 });
    expect(seen[2]).toMatchObject({ type: "note_on" });
  });

  it("strikes harder lower down the key", async () => {
    const { wrapper, seen } = harness();
    await wrapper.trigger("pointerdown", pointer({ clientX: 10, clientY: 5 }));
    await wrapper.trigger("pointerup", pointer());
    await wrapper.trigger(
      "pointerdown",
      pointer({ pointerId: 2, clientX: 10, clientY: 95 }),
    );

    const soft = seen[0] as Extract<MidiMessage, { type: "note_on" }>;
    const hard = seen[2] as Extract<MidiMessage, { type: "note_on" }>;
    // How a weighted keyboard behaves, and how every other on-screen keyboard
    // reads.
    expect(hard.velocity).toBeGreaterThan(soft.velocity);
  });

  it("releases everything when it goes away", async () => {
    const { wrapper, seen } = harness();
    await wrapper.trigger("pointerdown", pointer({ clientX: 10 }));
    seen.length = 0;

    wrapper.unmount();
    // A note held while the component unmounts would sound forever.
    expect(seen.map((m) => m.type)).toEqual(["note_off"]);
  });

  it("does nothing before it has been laid out", async () => {
    const source = new OnScreenMidiSource({ now: () => 0 });
    const seen: MidiMessage[] = [];
    source.subscribe((event) => seen.push(event.message));

    // No stubbed rect: jsdom reports zero width, which is what a real browser
    // reports for one frame before layout.
    const wrapper = mount(OnScreenKeyboard, { props: { source } });
    await wrapper.trigger("pointerdown", pointer());
    expect(seen).toEqual([]);
  });
});
