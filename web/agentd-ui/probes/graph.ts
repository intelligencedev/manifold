// Entry point for the graph end-to-end probe, driven by e2e/studio-graph.spec.ts.
//
// It builds a patch through the *canvas's* code path — the same store the
// pointer drives — and then renders that document through the offline renderer,
// which is the same engine the worklet runs. That is the whole point: it proves
// the canvas and the engine agree about what the user drew. A test that
// hand-writes a document and renders it proves only that the engine works.
import { renderOffline } from "../src/lib/studio/engine/offline/OfflineRenderer";
import { applyOps, type Op } from "../src/lib/studio/model";
import { createStudioGraphView } from "../src/stores/studio/studioGraphView";
import type { StudioProject } from "../src/types/studio";
import { ref } from "vue";

function emptySong(): StudioProject {
  return {
    schema: 1,
    id: "probe",
    name: "probe",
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
    graph: { nodes: [], edges: [] },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  } as StudioProject;
}

export interface GraphProbeResult {
  /** Nodes and edges the canvas produced. */
  nodes: number;
  edges: number;
  /** Root-mean-square of the render. Above zero means it made a sound. */
  rms: number;
  peak: number;
  frames: number;
  /** Node types the engine could not build. Must be empty. */
  unknownTypes: string[];
  /** Errors the engine reported while rendering. Must be empty. */
  errors: string[];
  /** Problems the validator sees in the finished patch. */
  diagnostics: string[];
  /** The reason an intentionally invalid wire was refused. */
  refusal: string;
  /** RMS after bypassing the gain node, to prove the graph is really driving. */
  rmsBypassed: number;
  error?: string;
}

async function probe(): Promise<GraphProbeResult> {
  const doc = ref<StudioProject | null>(emptySong());
  const applied: Op[][] = [];

  const view = createStudioGraphView({
    doc,
    edit: (ops) => {
      applied.push(ops);
      doc.value = applyOps(doc.value!, ...ops).doc;
    },
  });

  // Build the chain the way a user would: drop nodes, then wire them.
  const osc = view.addNode("gen.oscillator", { x: 0, y: 0 })!;
  const gain = view.addNode("util.gain", { x: 240, y: 0 })!;
  const master = view.addNode("mix.master", { x: 480, y: 0 })!;

  view.setParams(osc, { frequency: 440, gain: 0.8, waveform: "saw" });
  // gain_db, not gain: util.gain declares its parameter in decibels, and
  // setting a name the manifest does not declare writes dead data that the
  // node never reads.
  view.setParams(gain, { gain_db: -12 });

  view.connect({
    source: osc,
    target: gain,
    sourceHandle: "out",
    targetHandle: "in",
  });
  view.connect({
    source: gain,
    target: master,
    sourceHandle: "out",
    targetHandle: "in",
  });

  // An intentionally invalid wire, to prove the refusal path reaches the user
  // with something they can act on rather than springing back in silence.
  const refused = view.connect({
    source: master,
    target: osc,
    sourceHandle: "out",
    targetHandle: "param:frequency",
  });

  const measure = () => {
    const rendered = renderOffline(doc.value!, {
      sampleRate: 48000,
      endTick: 960,
    });
    const channel = rendered.channels[0];
    let sum = 0;
    let peak = 0;
    for (const sample of channel) {
      sum += sample * sample;
      const magnitude = Math.abs(sample);
      if (magnitude > peak) peak = magnitude;
    }
    return {
      rms: Math.sqrt(sum / Math.max(1, channel.length)),
      peak,
      frames: rendered.frames,
      unknownTypes: rendered.unknownTypes,
      errors: rendered.errors,
    };
  };

  const audible = measure();

  // Bypassing the gain node must change the sound. Without this, a render that
  // happened to be loud for some unrelated reason would pass.
  view.setBypass(gain, true);
  const bypassed = measure();

  return {
    nodes: doc.value!.graph.nodes.length,
    edges: doc.value!.graph.edges.length,
    rms: audible.rms,
    peak: audible.peak,
    frames: audible.frames,
    unknownTypes: audible.unknownTypes,
    errors: audible.errors,
    diagnostics: view.diagnostics.value.map((d) => d.message),
    refusal: refused.reason ?? "",
    rmsBypassed: bypassed.rms,
  };
}

(globalThis as unknown as { studioGraphProbe: typeof probe }).studioGraphProbe =
  probe;
