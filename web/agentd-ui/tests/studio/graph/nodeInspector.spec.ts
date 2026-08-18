import { enableAutoUnmount, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";
import { ref } from "vue";

import NodeInspector from "@/components/studio/graph/NodeInspector.vue";
import ParamWidget from "@/components/studio/graph/ParamWidget.vue";
import { applyOps, type Op } from "@/lib/studio/model";
import { createStudioGraphView } from "@/stores/studio/studioGraphView";
import type { StudioProject } from "@/types/studio";

function doc(nodes: StudioProject["graph"]["nodes"]): StudioProject {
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
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [],
    graph: { nodes, edges: [] },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

function harness(
  nodes: StudioProject["graph"]["nodes"] = [
    { id: "osc", type: "gen.oscillator", realm: "rt", params: { gain: 0.25 } },
  ],
) {
  const current = ref<StudioProject | null>(doc(nodes));
  const batches: Array<{ ops: Op[]; label: string; key?: string }> = [];
  const view = createStudioGraphView({
    doc: current,
    edit: (ops, meta) => {
      batches.push({ ops, label: meta.label, key: meta.coalesceKey });
      current.value = applyOps(current.value!, ...ops).doc;
    },
  });
  return { view, current, batches };
}

function mountInspector(h: ReturnType<typeof harness>) {
  return mount(NodeInspector, {
    props: { view: h.view, doc: h.current.value },
  });
}

describe("NodeInspector", () => {
  enableAutoUnmount(afterEach);

  it("says nothing is selected", () => {
    const h = harness();
    expect(mountInspector(h).text()).toContain("Nothing selected");
  });

  it("shows a count rather than one node's controls on a multi-select", () => {
    const h = harness([
      { id: "osc", type: "gen.oscillator", realm: "rt" },
      { id: "master", type: "mix.master", realm: "rt" },
    ]);
    h.view.selection.value = ["osc", "master"];

    // Editing the first node's gain because it happened to be selected first is
    // a surprise; editing all of them is a different feature with its own rules.
    const wrapper = mountInspector(h);
    expect(wrapper.text()).toContain("2 nodes selected");
    expect(wrapper.findComponent(ParamWidget).exists()).toBe(false);
  });

  it("renders a control per declared parameter", () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    const wrapper = mountInspector(h);

    // Manifest-driven: gen.oscillator declares frequency and gain.
    const widgets = wrapper.findAllComponents(ParamWidget);
    expect(widgets).toHaveLength(2);
    expect(wrapper.text()).toContain("Oscillator");
  });

  it("renders a select for a declared option", () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    const wrapper = mountInspector(h);

    // The waveform the oscillator has always read, now declared so the panel
    // can offer it without a hardcoded exception.
    const select = wrapper.find("select");
    expect(select.exists()).toBe(true);
    expect(select.findAll("option").map((o) => o.attributes("value"))).toEqual([
      "sine",
      "saw",
      "square",
      "triangle",
    ]);
  });

  it("writes a parameter change through the operation path", async () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    const wrapper = mountInspector(h);

    await wrapper.findComponent(ParamWidget).vm.$emit("change", 0.75);

    expect(h.batches).toHaveLength(1);
    expect(h.batches[0].ops[0].op).toBe("graph.node.set_params");
    // Reaching the document is the assertion that matters: an inspector that
    // emits without landing looks correct in isolation and does nothing.
    expect(h.current.value!.graph.nodes[0].params).toMatchObject({
      frequency: 0.75,
    });
  });

  it("coalesces a drag per node and parameter", async () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    const wrapper = mountInspector(h);
    const widgets = wrapper.findAllComponents(ParamWidget);

    await widgets[0].vm.$emit("change", 0.6);
    await widgets[1].vm.$emit("change", 0.4);

    // Dragging one fader then another must be two undo steps, not one that
    // undoes both.
    expect(h.batches[0].key).not.toBe(h.batches[1].key);
    expect(h.batches[0].key).toContain("osc");
  });

  it("resets to the manifest default", async () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    const wrapper = mountInspector(h);

    await wrapper.findAllComponents(ParamWidget)[1].vm.$emit("reset");
    expect(h.current.value!.graph.nodes[0].params).toMatchObject({ gain: 0.5 });
  });

  it("writes an option change", async () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    const wrapper = mountInspector(h);

    const select = wrapper.find("select");
    await select.setValue("saw");

    expect(h.current.value!.graph.nodes[0].params).toMatchObject({
      waveform: "saw",
    });
  });

  it("explains an unknown node instead of showing an empty panel", () => {
    const h = harness([{ id: "x", type: "fx.timemachine", realm: "rt" }]);
    h.view.selection.value = ["x"];
    const wrapper = mountInspector(h);

    expect(wrapper.text()).toContain("cannot load");
    expect(wrapper.text()).toContain("fx.timemachine");
    // Nothing editable, and no bypass control for a node that does nothing.
    expect(wrapper.findComponent(ParamWidget).exists()).toBe(false);
    expect(wrapper.find('[aria-label="Bypass node"]').exists()).toBe(false);
  });

  it("toggles bypass", async () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    const wrapper = mountInspector(h);

    await wrapper.find('[aria-label="Bypass node"]').trigger("click");
    expect(h.current.value!.graph.nodes[0].bypass).toBe(true);
  });

  it("edits nothing while the canvas is locked", async () => {
    const h = harness();
    h.view.selection.value = ["osc"];
    h.view.locked.value = true;
    const wrapper = mountInspector(h);

    await wrapper.findComponent(ParamWidget).vm.$emit("change", 0.9);
    expect(h.batches).toEqual([]);
  });
});

describe("ParamWidget", () => {
  const row = {
    spec: { name: "gain", default: 0.5, min: 0, max: 1 },
    value: 0.25,
    explicit: true,
    modulation: [],
  };

  it("shows the formatted value, not the raw number", () => {
    const wrapper = mount(ParamWidget, { props: { row } });
    expect(wrapper.text()).toContain("0.250");
  });

  it("positions the control by the parameter's curve", () => {
    const wrapper = mount(ParamWidget, {
      props: {
        row: {
          ...row,
          spec: {
            name: "frequency",
            default: 440,
            min: 0,
            max: 20000,
            curve: "exponential" as const,
          },
          value: 440,
        },
      },
    });
    // Linear would put 440 Hz at 2% of the travel, which is unusable.
    const position = Number(
      wrapper.find("input[type=range]").attributes("value"),
    );
    expect(position).toBeGreaterThan(0.4);
  });

  it("says when a parameter is modulated", () => {
    const wrapper = mount(ParamWidget, {
      props: {
        row: {
          ...row,
          modulation: [
            {
              id: "m1",
              from: { node: "lfo", port: "out" },
              to: { node: "osc", port: "param:gain" },
            },
          ],
        },
      },
    });
    // A value that moves on its own with no visible cause is a bug report, so
    // the source is named at the parameter it drives.
    expect(wrapper.text()).toContain("lfo");
    expect(
      wrapper.find('input[aria-label="Modulation amount from lfo"]').exists(),
    ).toBe(true);
  });

  it("emits a reset on double click rather than writing", async () => {
    const wrapper = mount(ParamWidget, { props: { row } });
    await wrapper.find("input[type=range]").trigger("dblclick");
    expect(wrapper.emitted("reset")).toHaveLength(1);
  });
});

describe("modulation in the inspector", () => {
  // enableAutoUnmount is already installed by the first describe; calling it
  // twice throws.
  function modulated() {
    const h = harness([
      { id: "osc", type: "gen.oscillator", realm: "rt" },
      { id: "lfo", type: "mod.lfo", realm: "rt" },
    ]);
    h.current.value = applyOps(h.current.value!, {
      op: "graph.edge.add",
      args: {
        edge: {
          id: "m1",
          from: { node: "lfo", port: "out" },
          to: { node: "osc", port: "param:gain" },
          amount: 0.5,
        },
      },
    }).doc;
    h.view.selection.value = ["osc"];
    return h;
  }

  it("shows the modulation source at the parameter it drives", () => {
    const h = modulated();
    const wrapper = mountInspector(h);
    expect(wrapper.text()).toContain("lfo");
  });

  it("changes the depth through the operation path", async () => {
    const h = modulated();
    const wrapper = mountInspector(h);

    const slider = wrapper.find(
      'input[aria-label="Modulation amount from lfo"]',
    );
    expect(slider.exists()).toBe(true);
    await slider.setValue("-0.25");

    const edge = h.current.value!.graph.edges.find((e) => e.id === "m1")!;
    // Negative inverts the modulator, which is the conventional way to get a
    // falling sweep out of a rising one.
    expect(edge.amount).toBe(-0.25);
  });

  it("coalesces an amount drag per edge", async () => {
    const h = modulated();
    const wrapper = mountInspector(h);
    const slider = wrapper.find(
      'input[aria-label="Modulation amount from lfo"]',
    );

    await slider.setValue("0.2");
    await slider.setValue("0.3");
    expect(h.batches[0].key).toBe(h.batches[1].key);
    expect(h.batches[0].key).toContain("m1");
  });

  it("removes the modulation edge", async () => {
    const h = modulated();
    const wrapper = mountInspector(h);

    await wrapper
      .find('[aria-label="Remove modulation from lfo"]')
      .trigger("click");

    expect(h.current.value!.graph.edges).toHaveLength(0);
  });
});
