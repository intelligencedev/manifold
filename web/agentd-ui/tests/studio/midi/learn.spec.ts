import { describe, expect, it } from "vitest";

import {
  isLearnable,
  isTransportPress,
  learnFrom,
  mappingsOf,
  resolveControl,
  withMapping,
  withoutMapping,
} from "@/lib/studio/midi";
import type {
  StudioMidiMapping,
  StudioMidiTarget,
  StudioProject,
} from "@/types/studio";

function doc(midiMap?: StudioMidiMapping[]): StudioProject {
  return {
    schema: 1,
    id: "s",
    name: "s",
    manifold_project_id: "",
    settings: {
      sample_rate: 48000,
      ppq: 960,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
      ...(midiMap ? { midi_map: midiMap } : {}),
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [],
    graph: { nodes: [], edges: [] },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

const cutoff: StudioMidiTarget = {
  kind: "param",
  node: "filter",
  param: "cutoff",
};
const play: StudioMidiTarget = { kind: "transport", action: "play" };

describe("what can be learned from", () => {
  it("accepts an ordinary control change", () => {
    expect(
      isLearnable({
        type: "control_change",
        channel: 0,
        controller: 74,
        value: 64,
      }),
    ).toBe(true);
  });

  it("refuses notes", () => {
    // Pads send notes, and binding one to a parameter would make that pad both
    // play and twist a knob. Pads-as-controls is a separate feature.
    expect(
      isLearnable({ type: "note_on", channel: 0, note: 60, velocity: 90 }),
    ).toBe(false);
  });

  it("refuses channel-mode messages", () => {
    // 120-127 are all-notes-off, omni and the rest. A controller emits them
    // when panicking or when a cable is pulled, so a parameter bound to one
    // moves at the worst possible moment.
    for (const controller of [120, 121, 123, 127]) {
      expect(
        isLearnable({
          type: "control_change",
          channel: 0,
          controller,
          value: 0,
        }),
      ).toBe(false);
    }
  });

  it("refuses pitch bend and aftertouch", () => {
    expect(isLearnable({ type: "pitch_bend", channel: 0, value: 0.5 })).toBe(
      false,
    );
    expect(
      isLearnable({ type: "channel_pressure", channel: 0, value: 40 }),
    ).toBe(false);
  });
});

describe("learning a binding", () => {
  const message = {
    type: "control_change",
    channel: 2,
    controller: 74,
    value: 100,
  } as const;

  it("binds the control that moved", () => {
    const result = learnFrom(message, cutoff, [], () => "m1")!;
    expect(result.mapping).toMatchObject({
      id: "m1",
      controller: 74,
      channel: 2,
      target: cutoff,
    });
  });

  it("replaces an existing binding on the same control", () => {
    const existing: StudioMidiMapping[] = [
      { id: "old", controller: 74, channel: 2, target: play },
    ];
    const result = learnFrom(message, cutoff, existing, () => "new")!;

    // A knob that moves two parameters at once is almost never meant, and the
    // second binding is silent until that parameter happens to be visible.
    expect(result.replaced).toBe(existing[0]);
    expect(result.mapping.id).toBe("old");
    expect(result.mapping.target).toBe(cutoff);
  });

  it("treats the same control on another channel as a different control", () => {
    const existing: StudioMidiMapping[] = [
      { id: "old", controller: 74, channel: 5, target: play },
    ];
    const result = learnFrom(message, cutoff, existing, () => "new")!;
    expect(result.replaced).toBeUndefined();
    expect(result.mapping.id).toBe("new");
  });

  it("stays armed when something unlearnable arrives", () => {
    // A stray note during learn mode leaves it listening rather than binding
    // something surprising.
    expect(
      learnFrom(
        { type: "note_on", channel: 0, note: 60, velocity: 90 },
        cutoff,
        [],
        () => "m1",
      ),
    ).toBeNull();
  });
});

describe("storing mappings in the document", () => {
  it("adds one", () => {
    const settings = withMapping(doc(), {
      id: "m1",
      controller: 74,
      target: cutoff,
    });
    expect(settings.midi_map).toHaveLength(1);
    // Everything else in settings survives, because set_settings replaces
    // wholesale.
    expect(settings.sample_rate).toBe(48000);
  });

  it("replaces one with the same id rather than duplicating", () => {
    const existing = doc([{ id: "m1", controller: 74, target: play }]);
    const settings = withMapping(existing, {
      id: "m1",
      controller: 74,
      target: cutoff,
    });
    expect(settings.midi_map).toHaveLength(1);
    expect(settings.midi_map![0].target).toBe(cutoff);
  });

  it("removes one", () => {
    const existing = doc([
      { id: "m1", controller: 74, target: cutoff },
      { id: "m2", controller: 75, target: play },
    ]);
    expect(withoutMapping(existing, "m1").midi_map).toHaveLength(1);
  });

  it("drops the field entirely when the last mapping goes", () => {
    const existing = doc([{ id: "m1", controller: 74, target: cutoff }]);
    // A document that has never used MIDI should not carry an empty array that
    // shows up in every diff.
    expect(withoutMapping(existing, "m1").midi_map).toBeUndefined();
    expect("midi_map" in withoutMapping(existing, "m1")).toBe(false);
  });

  it("reads an absent map as empty", () => {
    expect(mappingsOf(doc())).toEqual([]);
  });
});

describe("resolving an incoming control", () => {
  const range = () => ({ min: 20, max: 20000 });

  it("scales the controller into the parameter's range", () => {
    const resolved = resolveControl(
      { type: "control_change", channel: 0, controller: 74, value: 127 },
      [{ id: "m1", controller: 74, target: cutoff }],
      range,
    );
    expect(resolved).toHaveLength(1);
    expect(resolved[0].value).toBe(20000);
  });

  it("puts the middle of the control in the middle of the range", () => {
    const resolved = resolveControl(
      { type: "control_change", channel: 0, controller: 74, value: 64 },
      [{ id: "m1", controller: 74, target: cutoff }],
      range,
    );
    expect(resolved[0].value).toBeCloseTo(20 + (64 / 127) * 19980, 6);
  });

  it("honours an explicit range over the parameter's own", () => {
    const resolved = resolveControl(
      { type: "control_change", channel: 0, controller: 74, value: 127 },
      [{ id: "m1", controller: 74, target: cutoff, min: 0, max: 1 }],
      range,
    );
    expect(resolved[0].value).toBe(1);
  });

  it("ignores a mapping whose target no longer exists", () => {
    // Deleting a node should not leave a knob silently writing a value into a
    // name nothing reads.
    const resolved = resolveControl(
      { type: "control_change", channel: 0, controller: 74, value: 64 },
      [{ id: "m1", controller: 74, target: cutoff }],
      () => null,
    );
    expect(resolved).toEqual([]);
  });

  it("respects a channel restriction", () => {
    const mappings: StudioMidiMapping[] = [
      { id: "m1", controller: 74, channel: 3, target: cutoff },
    ];
    expect(
      resolveControl(
        { type: "control_change", channel: 0, controller: 74, value: 64 },
        mappings,
        range,
      ),
    ).toEqual([]);
    expect(
      resolveControl(
        { type: "control_change", channel: 3, controller: 74, value: 64 },
        mappings,
        range,
      ),
    ).toHaveLength(1);
  });

  it("returns every match, since a document can arrive from elsewhere", () => {
    // learnFrom prevents creating a duplicate through the UI, but an agent or
    // another client can write whatever it likes.
    const resolved = resolveControl(
      { type: "control_change", channel: 0, controller: 74, value: 64 },
      [
        { id: "m1", controller: 74, target: cutoff },
        { id: "m2", controller: 74, target: cutoff },
      ],
      range,
    );
    expect(resolved).toHaveLength(2);
  });

  it("ignores anything that is not a control change", () => {
    expect(
      resolveControl(
        { type: "note_on", channel: 0, note: 60, velocity: 90 },
        [{ id: "m1", controller: 74, target: cutoff }],
        range,
      ),
    ).toEqual([]);
  });
});

describe("transport buttons", () => {
  it("fires on press and not on release", () => {
    // A button sends 127 on press and 0 on release; acting on both would start
    // and immediately stop the transport.
    expect(
      isTransportPress({
        type: "control_change",
        channel: 0,
        controller: 118,
        value: 127,
      }),
    ).toBe(true);
    expect(
      isTransportPress({
        type: "control_change",
        channel: 0,
        controller: 118,
        value: 0,
      }),
    ).toBe(false);
  });
});
