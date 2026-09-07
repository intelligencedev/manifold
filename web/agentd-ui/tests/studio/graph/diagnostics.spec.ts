import { enableAutoUnmount, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";
import { ref } from "vue";

import DiagnosticsStrip from "@/components/studio/graph/DiagnosticsStrip.vue";
import {
  collectDiagnostics,
  worstSeverity,
  LOAD_WARNING,
} from "@/lib/studio/graph";
import { applyOps, type Op } from "@/lib/studio/model";
import { createStudioGraphView } from "@/stores/studio/studioGraphView";
import type { StudioProject } from "@/types/studio";

describe("collecting diagnostics", () => {
  it("says nothing when nothing is wrong", () => {
    expect(collectDiagnostics({ graph: [] })).toEqual([]);
    expect(worstSeverity([])).toBeNull();
  });

  it("puts errors before warnings, whatever order they arrived in", () => {
    const entries = collectDiagnostics({
      graph: [
        { severity: "warning", message: "cosmetic" },
        { severity: "error", message: "broken" },
      ],
      overruns: 3,
      engineError: "compile failed",
    });

    // A user scanning the strip must hit the thing preventing playback before
    // the thing that is merely untidy.
    expect(entries.map((e) => e.severity)).toEqual([
      "error",
      "error",
      "warning",
      "warning",
    ]);
  });

  it("merges all four sources", () => {
    const entries = collectDiagnostics({
      graph: [{ severity: "error", message: "bad wire", edgeId: "e1" }],
      engineError: "no device",
      syncError: "offline",
      unsupported: ["fx.nope"],
      overruns: 2,
      load: 0.95,
    });

    // Four places to check is a user who checks none.
    const messages = entries.map((e) => e.message).join(" | ");
    expect(messages).toContain("bad wire");
    expect(messages).toContain("no device");
    expect(messages).toContain("Not saved");
    expect(messages).toContain("fx.nope");
    expect(messages).toContain("dropout");
    expect(messages).toContain("95%");
  });

  it("keeps what a diagnostic points at, so it can be clicked", () => {
    const entries = collectDiagnostics({
      graph: [
        { severity: "error", message: "loop", nodeId: "n1" },
        { severity: "error", message: "bad wire", edgeId: "e1" },
      ],
    });
    expect(entries[0].nodeId).toBe("n1");
    expect(entries[1].edgeId).toBe("e1");
  });

  it("warns before the dropout, not after", () => {
    // At 100% the dropout has already happened; the point of showing load is to
    // say "about to run out" while something can still be done.
    expect(collectDiagnostics({ graph: [], load: LOAD_WARNING })).toHaveLength(
      1,
    );
    expect(
      collectDiagnostics({ graph: [], load: LOAD_WARNING - 0.01 }),
    ).toEqual([]);
  });

  it("says dropout in the singular for one", () => {
    const one = collectDiagnostics({ graph: [], overruns: 1 })[0].message;
    const many = collectDiagnostics({ graph: [], overruns: 4 })[0].message;
    expect(one).toContain("1 audio dropout —");
    expect(many).toContain("4 audio dropouts");
  });

  it("does not let a changing load figure reorder the errors above it", () => {
    const at = (load: number) =>
      collectDiagnostics({
        graph: [{ severity: "error", message: "broken", nodeId: "n1" }],
        load,
      }).map((entry) => entry.id);

    // The load figure changes every frame; a list that reshuffles while being
    // read is one people stop reading.
    expect(at(0.5)[0]).toBe(at(0.99)[0]);
  });

  it("gives entries ids that survive the list changing", () => {
    const before = collectDiagnostics({
      graph: [{ severity: "error", message: "b", nodeId: "n2" }],
    });
    const after = collectDiagnostics({
      graph: [
        { severity: "error", message: "a", nodeId: "n1" },
        { severity: "error", message: "b", nodeId: "n2" },
      ],
    });
    // Keyed by what it points at, so gaining an entry above does not remount
    // every row below.
    expect(after[1].id).toContain("n2");
    expect(before[0].id).toContain("n2");
  });

  it("reports the worst severity present", () => {
    expect(worstSeverity(collectDiagnostics({ graph: [], overruns: 1 }))).toBe(
      "warning",
    );
    expect(
      worstSeverity(collectDiagnostics({ graph: [], engineError: "x" })),
    ).toBe("error");
  });
});

describe("DiagnosticsStrip", () => {
  enableAutoUnmount(afterEach);

  it("says so when there is nothing wrong", () => {
    const wrapper = mount(DiagnosticsStrip, {
      props: { sources: { graph: [] } },
    });
    expect(wrapper.text()).toContain("No problems");
    expect(wrapper.text()).toContain("OK");
  });

  it("shows the first problem without being opened", () => {
    const wrapper = mount(DiagnosticsStrip, {
      props: {
        sources: {
          graph: [{ severity: "error", message: "a loop", nodeId: "n1" }],
        },
      },
    });
    expect(wrapper.text()).toContain("a loop");
    expect(wrapper.text()).toContain("ERR");
  });

  it("keeps the rest behind a toggle", async () => {
    const wrapper = mount(DiagnosticsStrip, {
      props: {
        sources: {
          graph: [
            { severity: "error", message: "first" },
            { severity: "error", message: "second" },
          ],
        },
      },
    });

    // The strip is one line of a workstation window; a list that grows to fill
    // it pushes away the canvas the user is trying to fix.
    expect(wrapper.text()).not.toContain("second");
    await wrapper.find("[aria-expanded]").trigger("click");
    expect(wrapper.text()).toContain("second");
  });

  it("emits what a clicked problem points at", async () => {
    const wrapper = mount(DiagnosticsStrip, {
      props: {
        sources: {
          graph: [{ severity: "error", message: "a loop", nodeId: "n1" }],
        },
      },
    });

    await wrapper.findAll("button")[0].trigger("click");
    expect(wrapper.emitted("select")![0][0]).toMatchObject({ nodeId: "n1" });
  });
});

describe("keyboard navigation", () => {
  function harness() {
    const current = ref<StudioProject | null>({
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
          { id: "gain", type: "util.gain", realm: "rt" },
          { id: "master", type: "mix.master", realm: "rt" },
          { id: "loose", type: "mod.lfo", realm: "rt" },
        ],
        edges: [
          {
            id: "e1",
            from: { node: "osc", port: "out" },
            to: { node: "gain", port: "in" },
          },
          {
            id: "e2",
            from: { node: "gain", port: "out" },
            to: { node: "master", port: "in" },
          },
        ],
      },
      arrangement: { clips: [], markers: [], sections: [], automation: [] },
      assets: [],
      canvas: { nodes: {} },
      meta: { version: 1 },
    });
    const batches: Op[][] = [];
    const view = createStudioGraphView({
      doc: current,
      edit: (ops) => {
        batches.push(ops);
        current.value = applyOps(current.value!, ...ops).doc;
      },
    });
    return { view, current };
  }

  it("starts at the first node when nothing is selected", () => {
    const { view } = harness();
    view.selectRelative("next");
    expect(view.selection.value).toEqual(["osc"]);
  });

  it("walks the signal chain rather than the position list", () => {
    const { view } = harness();
    view.selection.value = ["osc"];
    view.selectRelative("next");
    expect(view.selection.value).toEqual(["gain"]);
    view.selectRelative("next");
    expect(view.selection.value).toEqual(["master"]);
  });

  it("walks back upstream", () => {
    const { view } = harness();
    view.selection.value = ["master"];
    view.selectRelative("previous");
    expect(view.selection.value).toEqual(["gain"]);
  });

  it("still reaches a node nothing connects to", () => {
    const { view } = harness();
    view.selection.value = ["master"];
    // Nothing downstream of the master, so it falls back to document order —
    // otherwise an unconnected node would be unreachable by keyboard.
    view.selectRelative("next");
    expect(view.selection.value).toEqual(["loose"]);
  });

  it("wraps rather than getting stuck at the end", () => {
    const { view } = harness();
    view.selection.value = ["loose"];
    view.selectRelative("next");
    expect(view.selection.value).toEqual(["osc"]);
  });

  it("selects everything", () => {
    const { view } = harness();
    view.selectAll();
    expect(view.selection.value).toHaveLength(4);
  });

  it("reveals what a diagnostic points at", () => {
    const { view } = harness();
    view.selection.value = ["loose"];
    view.reveal({ edgeId: "e1" });

    expect(view.selectedEdges.value).toEqual(["e1"]);
    // The old node selection has to clear, or the strip's click appears to
    // select two unrelated things.
    expect(view.selection.value).toEqual([]);
  });

  it("does nothing on an empty graph", () => {
    const { view, current } = harness();
    current.value!.graph.nodes = [];
    view.selectRelative("next");
    expect(view.selection.value).toEqual([]);
  });
});
