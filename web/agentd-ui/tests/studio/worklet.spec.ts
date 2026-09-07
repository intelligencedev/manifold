import { describe, expect, it, vi } from "vitest";

import {
  AudioEngineHost,
  type EngineStatus,
} from "@/lib/studio/engine/host/AudioEngineHost";
import type {
  FromWorklet,
  ToWorklet,
} from "@/lib/studio/engine/worklet/protocol";
import { EngineRunner } from "@/lib/studio/engine/worklet/runner";
import type { StudioProject } from "@/types/studio";

const SR = 48000;
const BLOCK = 128;

function song(): StudioProject {
  return {
    schema: 1,
    id: "s",
    name: "s",
    manifold_project_id: "",
    settings: {
      sample_rate: SR,
      ppq: 960,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [],
    graph: {
      nodes: [
        {
          id: "osc",
          type: "gen.oscillator",
          realm: "rt",
          params: { frequency: 440, gain: 0.5 },
        },
        { id: "ch", type: "mix.channel", realm: "rt" },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      edges: [
        {
          id: "e1",
          from: { node: "osc", port: "out" },
          to: { node: "ch", port: "in" },
        },
        {
          id: "e2",
          from: { node: "ch", port: "out" },
          to: { node: "master", port: "in" },
        },
      ],
    },
    arrangement: { clips: [], markers: [], sections: [], automation: [] },
    assets: [],
    canvas: { nodes: {} },
    meta: { version: 1 },
  };
}

function newRunner() {
  const posted: FromWorklet[] = [];
  let clock = 0;
  const runner = new EngineRunner(
    SR,
    BLOCK,
    (message) => posted.push(message),
    () => (clock += 0.1),
  );
  return { runner, posted };
}

function channels(): Float32Array[] {
  return [new Float32Array(BLOCK), new Float32Array(BLOCK)];
}

function peakOf(data: Float32Array[]): number {
  let peak = 0;
  for (const channel of data) {
    for (const sample of channel) peak = Math.max(peak, Math.abs(sample));
  }
  return peak;
}

describe("engine runner", () => {
  it("builds a program from a document and reports what it found", () => {
    const { runner, posted } = newRunner();
    runner.handle({ type: "load", doc: song() });

    const loaded = posted.find((m) => m.type === "loaded");
    expect(loaded).toMatchObject({
      type: "loaded",
      nodeCount: 3,
      unknownTypes: [],
    });
  });

  it("renders audio into the host's channels", () => {
    const { runner } = newRunner();
    runner.handle({ type: "load", doc: song() });

    const output = channels();
    runner.render(output);
    expect(peakOf(output)).toBeGreaterThan(0.05);
  });

  it("renders silence before a document is loaded", () => {
    const { runner } = newRunner();
    const output = channels();
    // An engine with nothing loaded must not produce noise or fail.
    expect(runner.render(output)).toBe(true);
    expect(peakOf(output)).toBe(0);
  });

  // A compile failure must not take the audio thread down: the previous program
  // keeps playing and the user is told what is wrong.
  it("reports a bad document instead of throwing", () => {
    const { runner, posted } = newRunner();
    const broken = song();
    broken.graph.edges.push({
      id: "cycle",
      from: { node: "master", port: "out" },
      to: { node: "ch", port: "in" },
    });

    expect(() => runner.handle({ type: "load", doc: broken })).not.toThrow();
    expect(posted.some((m) => m.type === "error")).toBe(true);
  });

  it("keeps playing the previous program after a failed load", () => {
    const { runner } = newRunner();
    runner.handle({ type: "load", doc: song() });

    const broken = song();
    broken.graph.edges.push({
      id: "cycle",
      from: { node: "master", port: "out" },
      to: { node: "ch", port: "in" },
    });
    runner.handle({ type: "load", doc: broken });

    const output = channels();
    runner.render(output);
    // Losing the audio because an edit was invalid would be worse than
    // ignoring the edit.
    expect(peakOf(output)).toBeGreaterThan(0.05);
  });

  it("applies a parameter change", () => {
    const { runner } = newRunner();
    runner.handle({ type: "load", doc: song() });

    const before = channels();
    for (let i = 0; i < 40; i++) runner.render(before);
    const loudPeak = peakOf(before);

    runner.handle({
      type: "param",
      nodeId: "ch",
      param: "gain_db",
      value: -60,
    });
    const after = channels();
    // Smoothed, so several blocks are needed for the ramp to arrive.
    for (let i = 0; i < 60; i++) runner.render(after);

    expect(peakOf(after)).toBeLessThan(loudPeak / 4);
  });

  it("ignores a parameter for a node that does not exist", () => {
    const { runner } = newRunner();
    runner.handle({ type: "load", doc: song() });
    expect(() =>
      runner.handle({ type: "param", nodeId: "ghost", param: "x", value: 1 }),
    ).not.toThrow();
  });

  it("advances the transport only while playing", () => {
    const { runner } = newRunner();
    runner.handle({ type: "load", doc: song() });

    const output = channels();
    for (let i = 0; i < 10; i++) runner.render(output);
    expect(runner.transportTick).toBe(0);

    runner.handle({ type: "transport", action: "play" });
    for (let i = 0; i < 10; i++) runner.render(output);
    expect(runner.transportTick).toBeGreaterThan(0);
  });

  it("seeks and resets to the start", () => {
    const { runner } = newRunner();
    runner.handle({ type: "load", doc: song() });
    runner.handle({ type: "transport", action: "play" });

    const output = channels();
    for (let i = 0; i < 50; i++) runner.render(output);
    expect(runner.transportTick).toBeGreaterThan(0);

    runner.handle({ type: "transport", action: "seek", tick: 1920 });
    expect(runner.transportTick).toBe(1920);

    runner.handle({ type: "reset" });
    expect(runner.transportTick).toBe(0);
  });

  // Per-block reporting would post 375 messages a second and spend more time
  // serialising than rendering.
  it("reports meters at the configured interval, not every block", () => {
    const { runner, posted } = newRunner();
    runner.handle({ type: "load", doc: song() });
    runner.handle({ type: "transport", action: "play" });

    const output = channels();
    // One second of blocks.
    for (let i = 0; i < SR / BLOCK; i++) runner.render(output);

    const meterMessages = posted.filter((m) => m.type === "meters");
    // Roughly 30 a second, and certainly nothing like 375.
    expect(meterMessages.length).toBeGreaterThan(20);
    expect(meterMessages.length).toBeLessThan(50);
  });

  it("reports meter values that follow the signal", () => {
    const { runner, posted } = newRunner();
    runner.handle({ type: "load", doc: song() });

    const output = channels();
    for (let i = 0; i < 100; i++) runner.render(output);

    const meters = posted.filter(
      (m): m is Extract<FromWorklet, { type: "meters" }> => m.type === "meters",
    );
    expect(meters.length).toBeGreaterThan(0);
    const last = meters[meters.length - 1];
    expect(last.values.ch.peak[0]).toBeGreaterThan(0.05);
    expect(last.values.master.peak[0]).toBeGreaterThan(0.05);
  });

  it("reports render load alongside meters", () => {
    const { runner, posted } = newRunner();
    runner.handle({ type: "load", doc: song() });

    const output = channels();
    for (let i = 0; i < 100; i++) runner.render(output);

    const stats = posted.filter(
      (m): m is Extract<FromWorklet, { type: "stats" }> => m.type === "stats",
    );
    expect(stats.length).toBeGreaterThan(0);
    expect(stats[0].load).toBeGreaterThanOrEqual(0);
    expect(typeof stats[0].overruns).toBe("number");
  });

  it("honours a changed meter interval", () => {
    const { runner, posted } = newRunner();
    runner.handle({ type: "load", doc: song() });
    runner.handle({ type: "meter-interval", ms: 500 });

    const output = channels();
    for (let i = 0; i < SR / BLOCK; i++) runner.render(output);
    expect(posted.filter((m) => m.type === "meters").length).toBeLessThan(5);
  });

  it("applies a loop from the document", () => {
    const { runner } = newRunner();
    const looped = song();
    looped.settings.loop = { start_tick: 0, end_tick: 960, enabled: true };

    runner.handle({ type: "load", doc: looped });
    runner.handle({ type: "transport", action: "play" });

    const output = channels();
    // Well past the loop end; the playhead must have wrapped rather than run on.
    for (let i = 0; i < 400; i++) runner.render(output);
    expect(runner.transportTick).toBeLessThanOrEqual(960);
  });
});

// --- host --------------------------------------------------------------------

interface FakePort {
  postMessage: ReturnType<typeof vi.fn>;
  onmessage: ((event: MessageEvent<FromWorklet>) => void) | null;
}

function fakeContext(state: AudioContextState = "running") {
  const port: FakePort = { postMessage: vi.fn(), onmessage: null };
  const context = {
    state,
    sampleRate: SR,
    baseLatency: 0.00267,
    destination: {},
    audioWorklet: { addModule: vi.fn(async () => undefined) },
    resume: vi.fn(async () => {
      context.state = "running";
    }),
    close: vi.fn(async () => undefined),
  };

  // AudioWorkletNode is not in jsdom.
  vi.stubGlobal(
    "AudioWorkletNode",
    class {
      port = port;
      connect = vi.fn();
      disconnect = vi.fn();
    },
  );

  return { context: context as unknown as AudioContext, port };
}

describe("audio engine host", () => {
  it("forwards playlist updates and discards stale queued edits on a newer load", async () => {
    const { context, port } = fakeContext();
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
    });
    const latest = song();
    latest.name = "latest";
    host.load(song());
    host.setPlaylist(song());
    host.setParam("osc", "gain", 0.1);
    host.load(latest);
    await host.start();
    expect(port.postMessage.mock.calls.map((call) => call[0].type)).toEqual([
      "load",
    ]);
    host.setPlaylist(latest);
    expect(port.postMessage).toHaveBeenLastCalledWith({
      type: "playlist",
      doc: latest,
    });
    await host.stop();
  });

  it("starts, loads the worklet and reports running", async () => {
    const { context } = fakeContext();
    const statuses: EngineStatus[] = [];
    const host = new AudioEngineHost({
      workletUrl: "/studio-engine.worklet.js",
      createContext: () => context,
      onStatus: (status) => statuses.push(status),
    });

    await host.start();

    expect(context.audioWorklet.addModule).toHaveBeenCalledWith(
      "/studio-engine.worklet.js",
    );
    expect(host.currentStatus).toBe("running");
    expect(statuses).toEqual(["starting", "running"]);
  });

  // Browsers refuse to start audio outside a gesture, and a project that
  // appears to play while producing silence is worse than one asking for a click.
  it("resumes a suspended context", async () => {
    const { context } = fakeContext("suspended");
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
    });

    await host.start();
    expect(context.resume).toHaveBeenCalled();
    expect(host.currentStatus).toBe("running");
  });

  it("reports an error rather than throwing when the worklet fails to load", async () => {
    const { context } = fakeContext();
    (
      context.audioWorklet.addModule as ReturnType<typeof vi.fn>
    ).mockRejectedValue(new Error("module blocked"));

    const errors: string[] = [];
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
      onError: (message) => errors.push(message),
    });

    await host.start();
    expect(host.currentStatus).toBe("error");
    expect(errors[0]).toContain("module blocked");
  });

  // A caller should be able to open a song before the user has clicked
  // anything, and have it play as soon as they do.
  it("queues messages sent before the engine starts", async () => {
    const { context, port } = fakeContext();
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
    });

    host.load(song());
    host.play();
    expect(port.postMessage).not.toHaveBeenCalled();

    await host.start();

    const kinds = port.postMessage.mock.calls.map(
      (call) => (call[0] as ToWorklet).type,
    );
    expect(kinds).toEqual(["load", "transport"]);
  });

  it("keeps only the newest queued document", async () => {
    const { context, port } = fakeContext();
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
    });

    const first = song();
    first.name = "first";
    const second = song();
    second.name = "second";

    host.load(first);
    host.load(second);
    await host.start();

    const loads = port.postMessage.mock.calls
      .map((call) => call[0] as ToWorklet)
      .filter((message) => message.type === "load");
    expect(loads).toHaveLength(1);
    expect((loads[0] as { doc: StudioProject }).doc.name).toBe("second");
  });

  it("forwards meter and error messages from the worklet", async () => {
    const { context, port } = fakeContext();
    const meters: unknown[] = [];
    const errors: string[] = [];
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
      onMeters: (values) => meters.push(values),
      onError: (message) => errors.push(message),
    });

    await host.start();

    port.onmessage?.({
      data: {
        type: "meters",
        values: { ch: { peak: [0.5, 0.5], rms: [0.3, 0.3] } },
        tick: 480,
        playing: true,
      },
    } as MessageEvent<FromWorklet>);
    port.onmessage?.({
      data: { type: "error", message: "bad node" },
    } as MessageEvent<FromWorklet>);

    expect(meters).toHaveLength(1);
    expect(errors).toEqual(["bad node"]);
  });

  it("reports the device latency it can see", async () => {
    const { context } = fakeContext();
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
    });
    await host.start();

    // WebKit reports baseLatency but not outputLatency, so this is a lower
    // bound on desktop rather than the full round trip.
    expect(host.latencySeconds).toBeCloseTo(0.00267, 5);
    expect(host.sampleRate).toBe(SR);
  });

  it("releases the device on stop", async () => {
    const { context } = fakeContext();
    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
    });

    await host.start();
    await host.stop();

    expect(context.close).toHaveBeenCalled();
    expect(host.currentStatus).toBe("idle");
  });

  it("survives closing a context that is already gone", async () => {
    const { context } = fakeContext();
    (context.close as ReturnType<typeof vi.fn>).mockRejectedValue(
      new Error("already closed"),
    );

    const host = new AudioEngineHost({
      workletUrl: "/w.js",
      createContext: () => context,
    });
    await host.start();
    // A device change can close the context underneath us; the goal was to
    // release it, and it is released.
    await expect(host.stop()).resolves.toBeUndefined();
  });
});
