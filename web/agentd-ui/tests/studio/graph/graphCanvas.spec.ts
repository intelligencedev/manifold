import { enableAutoUnmount, mount } from "@vue/test-utils";
import { VueFlow } from "@vue-flow/core";
import NodeInspector from "@/components/studio/graph/NodeInspector.vue";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { ref } from "vue";

import GraphCanvas from "@/components/studio/graph/GraphCanvas.vue";
import GraphNode from "@/components/studio/graph/GraphNode.vue";
import NodePalette from "@/components/studio/graph/NodePalette.vue";
import { NODE_DRAG_TYPE } from "@/lib/studio/graph";
import { applyOps, type Op } from "@/lib/studio/model";
import { createStudioGraphView } from "@/stores/studio/studioGraphView";
import type { StudioProject } from "@/types/studio";

/**
 * Component coverage for the canvas.
 *
 * The store tests cover what an edit means; these cover that the component is
 * actually wired to it. Both matter, and the second is the one that catches a
 * handler bound to the wrong event or a prop that never reaches its child —
 * failures a store test cannot see because the store is being called directly.
 */

function doc(): StudioProject {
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
    graph: {
      nodes: [
        { id: "osc", type: "gen.oscillator", realm: "rt" },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      edges: [],
    },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: { osc: { x: 0, y: 0 }, master: { x: 300, y: 0 } } },
    meta: { version: 1 },
  };
}

function harness() {
  const current = ref<StudioProject | null>(doc());
  const batches: Array<{ ops: Op[]; label: string }> = [];
  const view = createStudioGraphView({
    doc: current,
    edit: (ops, meta) => {
      batches.push({ ops, label: meta.label });
      current.value = applyOps(current.value!, ...ops).doc;
    },
  });
  return { view, current, batches };
}

describe("GraphCanvas", () => {
  enableAutoUnmount(afterEach);
  let pinia: ReturnType<typeof createPinia>;

  beforeEach(() => {
    pinia = createPinia();
    setActivePinia(pinia);
  });

  it("mounts with a document open", () => {
    const { view } = harness();
    const wrapper = mount(GraphCanvas, {
      props: { view },
      global: { plugins: [pinia] },
    });
    // Vue Flow renders into jsdom without measuring, which is enough to prove
    // the component tree builds and the props reach it.
    expect(wrapper.findComponent(NodePalette).exists()).toBe(true);
  });

  it("offers the palette the store built", () => {
    const { view } = harness();
    const wrapper = mount(GraphCanvas, {
      props: { view },
      global: { plugins: [pinia] },
    });
    const palette = wrapper.findComponent(NodePalette);
    expect(palette.props("palette")).toBe(view.palette.value);
    expect(wrapper.find('[data-node-type="gen.oscillator"]').exists()).toBe(
      true,
    );
  });

  it("shows parameters when Vue Flow selects a node", async () => {
    const { view, current, batches } = harness();
    const canvas = mount(GraphCanvas, {
      props: { view },
      global: { plugins: [pinia] },
    });
    const inspector = mount(NodeInspector, {
      props: { view, doc: current.value },
    });
    const flow = canvas.findComponent(VueFlow);

    // Vue Flow emits select changes, not a selection-change event.
    flow.vm.$emit("nodesChange", [
      { id: "osc", type: "select", selected: true },
    ]);
    await canvas.vm.$nextTick();
    expect(view.selection.value).toEqual(["osc"]);
    expect(inspector.text()).toContain("Oscillator");
    expect(inspector.findAll('input[type="range"]')).toHaveLength(2);

    await inspector.find('input[type="range"]').setValue("0.5");
    expect(batches[0].ops[0].op).toBe("graph.node.set_params");

    flow.vm.$emit("nodesChange", [
      { id: "osc", type: "select", selected: false },
      { id: "master", type: "select", selected: true },
      { id: "track:lead", type: "select", selected: true },
    ]);
    await canvas.vm.$nextTick();
    expect(view.selection.value).toEqual(["master"]);
    expect(inspector.text()).toContain("Master");

    flow.vm.$emit("nodesChange", [
      { id: "master", type: "select", selected: false },
    ]);
    await canvas.vm.$nextTick();
    expect(inspector.text()).toContain("Nothing selected");
  });

  it("tracks edge selection without treating geometry changes as selection", async () => {
    const { view } = harness();
    const canvas = mount(GraphCanvas, {
      props: { view },
      global: { plugins: [pinia] },
    });
    const flow = canvas.findComponent(VueFlow);
    view.selection.value = ["osc"];
    flow.vm.$emit("nodesChange", [
      { id: "osc", type: "position", position: { x: 10, y: 20 } },
    ]);
    flow.vm.$emit("edgesChange", [
      { id: "e1", type: "select", selected: true },
    ]);
    await canvas.vm.$nextTick();
    expect(view.selection.value).toEqual(["osc"]);
    expect(view.selectedEdges.value).toEqual(["e1"]);

    flow.vm.$emit("edgesChange", [
      { id: "e1", type: "select", selected: false },
    ]);
    await canvas.vm.$nextTick();
    expect(view.selectedEdges.value).toEqual([]);
  });

  it("adds a node when a palette entry is clicked", async () => {
    const { view, current, batches } = harness();
    const wrapper = mount(GraphCanvas, {
      props: { view },
      global: { plugins: [pinia] },
    });

    await wrapper.find('[data-node-type="util.gain"]').trigger("click");

    expect(batches).toHaveLength(1);
    expect(current.value!.graph.nodes).toHaveLength(3);
  });

  it("shows a refusal reason on the canvas", async () => {
    const { view } = harness();
    const wrapper = mount(GraphCanvas, {
      props: { view },
      global: { plugins: [pinia] },
    });

    view.connect({
      source: "osc",
      target: "osc",
      sourceHandle: "out",
      targetHandle: "in",
    });
    await wrapper.vm.$nextTick();

    // A wire that springs back silently is the worst thing a node editor does.
    expect(wrapper.text()).toContain("itself");
  });

  it("deletes the selection on the Delete key", async () => {
    const { view, current } = harness();
    mount(GraphCanvas, { props: { view }, global: { plugins: [pinia] } });

    view.selection.value = ["osc"];
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Delete" }));

    expect(current.value!.graph.nodes.map((n) => n.id)).toEqual(["master"]);
  });

  it("ignores keys aimed at a text field", async () => {
    const { view, current } = harness();
    mount(GraphCanvas, { props: { view }, global: { plugins: [pinia] } });
    view.selection.value = ["osc"];

    const input = document.createElement("input");
    document.body.appendChild(input);
    input.dispatchEvent(
      new KeyboardEvent("keydown", { key: "Delete", bubbles: true }),
    );

    // Otherwise typing a node's name would delete it.
    expect(current.value!.graph.nodes).toHaveLength(2);
    input.remove();
  });

  it("stops listening to the keyboard once unmounted", () => {
    const { view, current } = harness();
    const wrapper = mount(GraphCanvas, {
      props: { view },
      global: { plugins: [pinia] },
    });
    view.selection.value = ["osc"];
    wrapper.unmount();

    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Delete" }));
    // A listener outliving its component deletes nodes on a screen the user
    // has already navigated away from.
    expect(current.value!.graph.nodes).toHaveLength(2);
  });
});

describe("NodePalette", () => {
  it("puts the node type on the drag", async () => {
    const wrapper = mount(NodePalette, {
      props: {
        palette: [
          { category: "gen", items: [{ type: "gen.noise", title: "Noise" }] },
        ],
      },
    });

    const carried: Record<string, string> = {};
    await wrapper.find("button").trigger("dragstart", {
      dataTransfer: {
        setData: (type: string, value: string) => {
          carried[type] = value;
        },
        effectAllowed: "",
      },
    });

    // The canvas reads exactly this key, and ignores drags without it so a file
    // dropped on the window still reaches whatever handles files.
    expect(carried[NODE_DRAG_TYPE]).toBe("gen.noise");
  });
});

describe("GraphNode", () => {
  /**
   * Handles are stubbed.
   *
   * `Handle` reads Vue Flow's injected store for node dimensions, so it cannot
   * render outside a `<VueFlow>` provider. Stubbing keeps these tests about the
   * card's own behaviour; that handles exist and carry the right port names is
   * covered by the projection tests, and how they look is not something jsdom
   * could tell us anyway.
   */
  const base = {
    manifest: null,
    title: "Gain",
    category: "util",
    inputs: [{ name: "in", kind: "audio" as const, channels: 2 }],
    outputs: [{ name: "out", kind: "audio" as const, channels: 2 }],
    params: [{ name: "gain", handle: "param:gain" }],
    bypass: false,
    realm: "rt",
    unknown: false,
  };

  const mountCard = (data: typeof base) =>
    mount(GraphNode, { props: { data }, global: { stubs: { Handle: true } } });

  it("emits a bypass toggle rather than mutating", async () => {
    const wrapper = mountCard(base);
    await wrapper.find('[aria-label="Bypass node"]').trigger("click");
    expect(wrapper.emitted("bypass")).toEqual([[true]]);
  });

  it("says so when a node type is missing, instead of hiding it", () => {
    const wrapper = mountCard({ ...base, unknown: true });
    expect(wrapper.text()).toContain("Not available");
    // No bypass control: there is nothing to bypass.
    expect(wrapper.find('[aria-label="Bypass node"]').exists()).toBe(false);
  });

  it("marks a job-realm node as offline work", () => {
    const wrapper = mountCard({ ...base, realm: "job" });
    expect(wrapper.text()).toContain("Runs offline");
  });

  it("draws a labelled socket for every port and every parameter", () => {
    const wrapper = mountCard(base);
    const inputs = wrapper.find('[aria-label="Inputs"]');
    const outputs = wrapper.find('[aria-label="Outputs"]');

    // A parameter is an input: it is where a modulation wire lands, and a
    // socket that only appears once wired cannot be wired in the first place.
    expect(inputs.text()).toContain("in");
    expect(inputs.text()).toContain("gain");
    expect(outputs.text()).toContain("out");

    // Handle ids are what an edge's port names resolve against, so the
    // parameter's socket must carry the `param:` form the document uses.
    const ids = wrapper
      .findAll("handle-stub")
      .map((handle) => handle.attributes("id"));
    expect(ids).toEqual(["in", "param:gain", "out"]);
  });
});

describe("GraphCanvas keyboard and menu", () => {
  it("walks the graph on Tab", () => {
    const h = harness();
    mount(GraphCanvas, {
      props: { view: h.view },
      global: { plugins: [createPinia()] },
    });
    h.view.selection.value = ["osc"];

    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab" }));
    // The canvas has to be reachable without a pointer.
    expect(h.view.selection.value).toEqual(["master"]);
  });

  it("clears the selection on Escape", () => {
    const h = harness();
    mount(GraphCanvas, {
      props: { view: h.view },
      global: { plugins: [createPinia()] },
    });
    h.view.selection.value = ["osc"];
    h.view.selectedEdges.value = ["e1"];

    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    expect(h.view.selection.value).toEqual([]);
    expect(h.view.selectedEdges.value).toEqual([]);
  });

  it("selects everything on the accelerator", () => {
    const h = harness();
    mount(GraphCanvas, {
      props: { view: h.view },
      global: { plugins: [createPinia()] },
    });

    window.dispatchEvent(
      new KeyboardEvent("keydown", { key: "a", metaKey: true }),
    );
    expect(h.view.selection.value).toHaveLength(2);
  });

  it("shows the diagnostics strip", () => {
    const h = harness();
    const wrapper = mount(GraphCanvas, {
      props: { view: h.view },
      global: { plugins: [createPinia()] },
    });
    expect(wrapper.text()).toContain("No problems");
  });

  it("surfaces engine problems passed in from the view", () => {
    const h = harness();
    const wrapper = mount(GraphCanvas, {
      props: { view: h.view, runtime: { engineError: "no output device" } },
      global: { plugins: [createPinia()] },
    });
    // The canvas has no business reaching into the audio engine itself, so
    // these arrive as a prop.
    expect(wrapper.text()).toContain("no output device");
  });
});
