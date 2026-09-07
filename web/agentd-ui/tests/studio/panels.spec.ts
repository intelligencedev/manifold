import { enableAutoUnmount, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";
import { ref } from "vue";

import ArrangementPanel from "@/components/studio/ArrangementPanel.vue";
import TrackList from "@/components/studio/TrackList.vue";
import { applyOps, type Op } from "@/lib/studio/model";
import { createStudioGraphView } from "@/stores/studio/studioGraphView";
import type { StudioProject } from "@/types/studio";

function project(): StudioProject {
  return {
    schema: 1,
    id: "song",
    name: "Song",
    manifold_project_id: "",
    meta: { version: 1 },
    settings: {
      sample_rate: 48000,
      ppq: 960,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [
      {
        id: "lead",
        name: "Lead",
        kind: "instrument",
        nodes: { input: "in", instrument: "poly", channel: "channel" },
      },
    ],
    graph: {
      nodes: [
        { id: "in", type: "io.track_in", realm: "rt" },
        { id: "poly", type: "inst.polysynth", realm: "rt" },
        {
          id: "channel",
          type: "mix.channel",
          realm: "rt",
          params: { mute: 0 },
        },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      edges: [],
    },
    arrangement: {
      clips: [
        {
          id: "clip",
          track_id: "lead",
          kind: "midi",
          name: "Phrase",
          start_tick: 120,
          length_tick: 480,
          midi: {
            notes: [
              {
                id: "note",
                tick: 24,
                length_tick: 120,
                pitch: 60,
                velocity: 96,
              },
            ],
          },
        },
      ],
      markers: [],
      sections: [],
      automation: [],
    },
    assets: [],
    canvas: { nodes: {} },
  };
}

function graphHarness(edit = (ops: Op[]) => undefined) {
  const doc = ref<StudioProject | null>(project());
  const view = createStudioGraphView({ doc, edit });
  return { doc, view };
}

function applyingEdit(current: { value: StudioProject }) {
  return (ops: Op[]) => {
    current.value = applyOps(current.value, ...ops).doc;
  };
}

describe("TrackList", () => {
  enableAutoUnmount(afterEach);

  it("selects a track and focuses its instrument in the existing graph view", async () => {
    const h = graphHarness();
    const wrapper = mount(TrackList, {
      props: { doc: h.doc.value, view: h.view },
    });

    await wrapper.get("ul button").trigger("click");

    expect(wrapper.emitted("select-track")?.[0]).toEqual(["lead"]);
    expect(h.view.selection.value).toEqual(["poly"]);
  });

  it("updates mute through the graph view operation path", async () => {
    const h = graphHarness((ops) => {
      h.doc.value = applyOps(h.doc.value!, ...ops).doc;
    });
    const wrapper = mount(TrackList, {
      props: { doc: h.doc.value, view: h.view },
    });

    await wrapper.get('[aria-label="Mute Lead"]').trigger("click");

    expect(
      h.doc.value!.graph.nodes.find((node) => node.id === "channel")?.params
        ?.mute,
    ).toBe(1);
  });

  it("adds a polysynth with the existing stable graph-track helper", async () => {
    const h = graphHarness((ops) => {
      h.doc.value = applyOps(h.doc.value!, ...ops).doc;
    });
    const wrapper = mount(TrackList, {
      props: { doc: h.doc.value, view: h.view },
    });

    await wrapper.get("button").trigger("click");

    const added = h.doc.value!.tracks[1];
    expect(added).toMatchObject({ name: "Polysynth 2", kind: "instrument" });
    expect(
      h.doc.value!.graph.nodes.find(
        (node) => node.id === added.nodes.instrument,
      )?.type,
    ).toBe("inst.polysynth");
  });

  it("omits the misleading live-input arm control and reports operation failures", async () => {
    const h = graphHarness(() => {
      throw new Error("sync failed");
    });
    const wrapper = mount(TrackList, {
      props: { doc: h.doc.value, view: h.view },
    });

    expect(wrapper.find('[aria-label*="Arm"]').exists()).toBe(false);
    await wrapper.get('[aria-label="Mute Lead"]').trigger("click");

    expect(wrapper.get("[role=alert]").text()).toContain("sync failed");
  });
});

describe("ArrangementPanel", () => {
  it("renders clips and applies a validated MIDI note edit via notes.update", async () => {
    const current = ref(project());
    const edits: Op[][] = [];
    const edit = (ops: Op[]) => {
      edits.push(ops);
      current.value = applyOps(current.value, ...ops).doc;
    };
    const wrapper = mount(ArrangementPanel, {
      props: { doc: current.value, edit },
    });

    await wrapper.get("button[title*='Phrase']").trigger("click");
    await wrapper.get('[aria-label="Pitch for note note"]').setValue("72");
    await wrapper.get('[aria-label="Pitch for note note"]').trigger("change");

    expect(edits.at(-1)?.[0].op).toBe("notes.update");
    expect(current.value.arrangement.clips[0].midi?.notes[0].pitch).toBe(72);
  });

  it("adds a MIDI clip to the selected instrument track, then adds and deletes notes", async () => {
    const current = ref(project());
    current.value.arrangement.clips = [];
    const wrapper = mount(ArrangementPanel, {
      props: { doc: current.value, edit: applyingEdit(current) },
    });

    await wrapper.get("button").trigger("click");
    await wrapper.setProps({ doc: current.value });

    const clip = current.value.arrangement.clips[0];
    expect(clip).toMatchObject({
      track_id: "lead",
      kind: "midi",
      midi: { notes: [] },
    });
    expect(wrapper.find("button[title*='MIDI clip']").exists()).toBe(true);

    await wrapper.get("button[title*='MIDI clip']").trigger("click");
    const addNote = wrapper
      .findAll("button")
      .find((button) => button.text() === "Add note");
    expect(addNote).toBeDefined();
    await addNote!.trigger("click");
    await wrapper.setProps({ doc: current.value });

    const note = current.value.arrangement.clips[0].midi!.notes[0];
    expect(note).toMatchObject({
      tick: 0,
      length_tick: 240,
      pitch: 60,
      velocity: 96,
    });

    await wrapper.get(`[aria-label="Delete note ${note.id}"]`).trigger("click");
    expect(current.value.arrangement.clips[0].midi!.notes).toEqual([]);
  });

  it("rejects empty and invalid numeric inputs without issuing an operation", async () => {
    const edit = (ops: Op[]) => {
      throw new Error(`unexpected edit: ${ops.length}`);
    };
    const wrapper = mount(ArrangementPanel, {
      props: { doc: project(), edit },
    });

    await wrapper.get("button[title*='Phrase']").trigger("click");
    const velocity = wrapper.get('[aria-label="Velocity for note note"]');
    (velocity.element as HTMLInputElement).value = "";
    await velocity.trigger("change");
    expect(wrapper.get("[role=alert]").text()).toContain(
      "Note velocity is required",
    );

    (velocity.element as HTMLInputElement).value = "0";
    await velocity.trigger("change");
    expect(wrapper.get("[role=alert]").text()).toContain(
      "Note velocity must be a whole number from 1 to 127",
    );
  });

  it("catches operation errors instead of letting edits throw from the panel", async () => {
    const wrapper = mount(ArrangementPanel, {
      props: {
        doc: project(),
        edit: () => {
          throw new Error("offline");
        },
      },
    });

    await wrapper.get("button[title*='Phrase']").trigger("click");
    await wrapper.get('[aria-label="Pitch for note note"]').setValue("72");

    expect(wrapper.get("[role=alert]").text()).toContain("offline");
  });
});
