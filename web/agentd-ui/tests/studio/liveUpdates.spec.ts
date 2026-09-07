import { execFileSync } from "node:child_process";
import { describe, expect, it, vi } from "vitest";
import { effectScope, nextTick, shallowRef } from "vue";

import { AudioEngineHost } from "@/lib/studio/engine/host/AudioEngineHost";
import { EngineRunner } from "@/lib/studio/engine/worklet/runner";
import { createStudioEngine } from "@/stores/studio/studioEngine";
import type { StudioProject } from "@/types/studio";

const template: StudioProject = JSON.parse(
  execFileSync("go", ["run", "./cmd/studiotemplate"], {
    cwd: "../..",
    encoding: "utf8",
  }),
);

function harness() {
  const scope = effectScope();
  const doc = shallowRef<StudioProject>(structuredClone(template));
  // A long held note makes stuck voices and mid-note graph rebuilds observable.
  doc.value.settings.loop.enabled = false;
  doc.value.arrangement.clips[0].midi!.notes = [
    { id: "held", tick: 0, length_tick: 7000, pitch: 60, velocity: 100 },
  ];
  const runner = new EngineRunner(48000, 128, () => {});
  class Host extends AudioEngineHost {
    load = vi.fn((value: StudioProject) =>
      runner.handle({ type: "load", doc: value }),
    );
    setParam = vi.fn((nodeId: string, param: string, value: number) =>
      runner.handle({ type: "param", nodeId, param, value }),
    );
    setPlaylist = vi.fn((value: StudioProject) =>
      runner.handle({ type: "playlist", doc: value }),
    );
    setSolo = vi.fn((silent: string[]) =>
      runner.handle({ type: "solo", silent }),
    );
  }
  const host = new Host({ workletUrl: "unused" });
  scope.run(() => createStudioEngine({ doc, createHost: () => host }));
  runner.handle({ type: "transport", action: "play" });
  const output = [new Float32Array(128), new Float32Array(128)];
  function render(blocks = 1) {
    for (let i = 0; i < blocks; i++) runner.render(output);
    return Math.max(...output[0].map(Math.abs));
  }
  async function edit(change: (value: StudioProject) => void) {
    const next = structuredClone(doc.value);
    change(next);
    doc.value = next;
    await nextTick();
  }
  return { scope, doc, runner, host, render, edit, output };
}

describe("document edits reach live playback", () => {
  it("rebuilds waveform options, including undo, while keeping held notes audible", async () => {
    const h = harness();
    try {
      h.render(100);
      const tick = h.runner.transportTick;
      await h.edit((doc) => {
        doc.graph.nodes.find((n) => n.id === "synth-lead")!.params!.waveform =
          "sine";
      });
      expect(h.host.load).toHaveBeenCalledTimes(2);
      expect(h.runner.transportTick).toBe(tick);
      expect(h.render(30)).toBeGreaterThan(0.001);
      await h.edit((doc) => {
        doc.graph.nodes.find((n) => n.id === "synth-lead")!.params!.waveform =
          "saw";
      });
      expect(h.host.load).toHaveBeenCalledTimes(3);
    } finally {
      h.scope.stop();
    }
  });

  it("rebuilds modulation depth including zero, but not numeric faders or layout", async () => {
    const h = harness();
    try {
      await h.edit((doc) => {
        doc.graph.edges.find((e) => e.id === "e-lfo-cutoff")!.amount = 0;
      });
      expect(h.host.load).toHaveBeenCalledTimes(2);
      await h.edit((doc) => {
        doc.graph.nodes.find((n) => n.id === "synth-lead")!.params!.gain = 0.1;
      });
      expect(h.host.setParam).toHaveBeenCalledWith("synth-lead", "gain", 0.1);
      await h.edit((doc) => {
        doc.canvas.nodes["synth-lead"].x += 10;
      });
      expect(h.host.load).toHaveBeenCalledTimes(2);
      expect(h.host.setPlaylist).not.toHaveBeenCalled();
      await h.edit((doc) => {
        delete doc.graph.nodes.find((n) => n.id === "synth-lead")!.params!.gain;
      });
      expect(h.host.setParam).toHaveBeenLastCalledWith(
        "synth-lead",
        "gain",
        0.25,
      );
    } finally {
      h.scope.stop();
    }
  });

  it.each(["delete", "mute", "shorten"])(
    "%s edits release held notes without rebuilding or seeking",
    async (kind) => {
      const h = harness();
      try {
        expect(h.render(100)).toBeGreaterThan(0.001);
        const tick = h.runner.transportTick;
        await h.edit((doc) => {
          const clip = doc.arrangement.clips[0];
          if (kind === "delete") clip.midi!.notes = [];
          else if (kind === "mute") clip.muted = true;
          else clip.midi!.notes[0].length_tick = 1;
        });
        expect(h.host.setPlaylist).toHaveBeenCalledTimes(1);
        expect(h.host.load).toHaveBeenCalledTimes(1);
        expect(h.runner.transportTick).toBe(tick);
        expect(h.render(500)).toBe(0);
      } finally {
        h.scope.stop();
      }
    },
  );

  it("chases a changed pitch at the current position and sends clip timing edits", async () => {
    const h = harness();
    try {
      h.render(100);
      await h.edit((doc) => {
        doc.arrangement.clips[0].midi!.notes[0].pitch = 72;
      });
      expect(h.host.setPlaylist).toHaveBeenCalledTimes(1);
      expect(h.render(30)).toBeGreaterThan(0.001);
      await h.edit((doc) => {
        doc.arrangement.clips[0].start_tick = 5000;
      });
      expect(h.host.setPlaylist).toHaveBeenCalledTimes(2);
      expect(h.render(300)).toBe(0);
    } finally {
      h.scope.stop();
    }
  });

  it("does not retrigger unchanged held notes on unrelated clip edits", async () => {
    const h = harness();
    const reference = harness();
    try {
      h.render(100);
      reference.render(100);
      await h.edit((doc) => {
        doc.arrangement.clips[0].name = "renamed";
      });
      h.render(1);
      reference.render(1);
      expect(h.output[0]).toEqual(reference.output[0]);
    } finally {
      h.scope.stop();
      reference.scope.stop();
    }
  });
});
