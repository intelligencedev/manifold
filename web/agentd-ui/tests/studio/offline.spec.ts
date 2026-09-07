import { describe, expect, it, vi } from "vitest";
import { ref } from "vue";

import { decodeWav, encodeWav } from "@/lib/studio/engine/codec/wav";
import {
  documentEndTick,
  OFFLINE_BLOCK_SIZE,
  renderOffline,
} from "@/lib/studio/engine/offline/OfflineRenderer";
import {
  RenderCancelled,
  startRenderJob,
} from "@/lib/studio/engine/offline/renderJob";
import {
  handleRenderMessage,
  type FromRenderWorker,
} from "@/lib/studio/engine/offline/renderWorker";
import { EngineRunner } from "@/lib/studio/engine/worklet/runner";
import { createStudioRender } from "@/stores/studio/studioRender";
import type { StudioProject } from "@/types/studio";

const SR = 48000;
const BLOCK = 128;
const PPQ = 960;

/**
 * A song that actually plays notes.
 *
 * The determinism test is worthless on a document that renders silence or a
 * free-running tone: both paths would agree trivially. This one has an
 * arrangement, so the sequencer, the transport and the envelope all take part,
 * which is where realtime and offline would drift apart if they were separate
 * implementations.
 *
 * The instrument is `gen.click` because it is currently the only node that
 * consumes MIDI — `gen.oscillator` runs free and ignores note events entirely.
 * An earlier draft of this file used the oscillator, and every test below still
 * passed with the offline renderer's transport seek deleted, because the notes
 * were never reaching anything. `respondsToNotes` below is the guard against
 * that returning silently.
 */
function song(over: Partial<StudioProject> = {}): StudioProject {
  return {
    schema: 1,
    id: "s",
    name: "s",
    manifold_project_id: "",
    settings: {
      sample_rate: SR,
      ppq: PPQ,
      key: { root: 0, scale: "major" },
      loop: { start_tick: 0, end_tick: 0, enabled: false },
    },
    tempo_map: [{ tick: 0, bpm: 120, curve: "step" }],
    time_signatures: [{ bar: 1, numerator: 4, denominator: 4 }],
    tracks: [
      {
        id: "t1",
        name: "Lead",
        kind: "instrument",
        nodes: { instrument: "syn", channel: "ch" },
      },
    ],
    graph: {
      nodes: [
        {
          id: "syn",
          type: "gen.click",
          realm: "rt",
          params: { gain: 0.4, frequency: 1000 },
        },
        { id: "ch", type: "mix.channel", realm: "rt", params: { gain: 0.8 } },
        { id: "master", type: "mix.master", realm: "rt" },
      ],
      edges: [
        {
          id: "e1",
          from: { node: "syn", port: "out" },
          to: { node: "ch", port: "in" },
        },
        {
          id: "e2",
          from: { node: "ch", port: "out" },
          to: { node: "master", port: "in" },
        },
      ],
    },
    arrangement: {
      clips: [
        {
          id: "c1",
          track_id: "t1",
          kind: "midi",
          start_tick: 0,
          length_tick: PPQ * 2,
          midi: {
            notes: [
              // Different pitches so the two halves of the range sound
              // different: gen.click reads pitch >= 72 as an accent and plays a
              // fifth higher. A range test needs the ranges to be
              // distinguishable.
              { id: "n1", tick: 0, length_tick: PPQ, pitch: 72, velocity: 100 },
              {
                id: "n2",
                tick: PPQ,
                length_tick: PPQ,
                pitch: 60,
                velocity: 90,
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
    meta: { version: 1 },
    ...over,
  };
}

/**
 * Plays the document the way the audio device does: one `EngineRunner`, blocks
 * pulled one at a time, output captured.
 *
 * Deliberately written out here rather than sharing a helper with the renderer.
 * If both sides called the same capture function the test would only prove that
 * function is deterministic; the point is that *the worklet's own sequence of
 * calls* and the offline renderer's produce the same samples.
 */
function captureRealtime(
  doc: StudioProject,
  frames: number,
  options: { startTick?: number } = {},
): Float32Array[] {
  const blocks = Math.ceil(frames / BLOCK);
  const runner = new EngineRunner(
    SR,
    BLOCK,
    () => {},
    () => 0,
  );

  runner.handle({ type: "load", doc });
  runner.handle({ type: "meter-interval", ms: Number.MAX_SAFE_INTEGER });
  runner.handle({
    type: "transport",
    action: "seek",
    tick: options.startTick ?? 0,
  });
  runner.handle({ type: "transport", action: "play" });

  const out = [
    new Float32Array(blocks * BLOCK),
    new Float32Array(blocks * BLOCK),
  ];
  const scratch = [new Float32Array(BLOCK), new Float32Array(BLOCK)];

  for (let block = 0; block < blocks; block++) {
    runner.render(scratch);
    out[0].set(scratch[0], block * BLOCK);
    out[1].set(scratch[1], block * BLOCK);
  }
  return out.map((channel) => channel.slice(0, frames));
}

/**
 * Peak magnitude.
 *
 * A loop rather than `Math.max(...samples)`: spreading a render's worth of
 * samples into an argument list overflows the stack somewhere in the tens of
 * thousands, which fails as a RangeError that looks nothing like the assertion
 * it came from.
 */
function peakOf(samples: Float32Array): number {
  let peak = 0;
  for (const sample of samples) {
    const magnitude = Math.abs(sample);
    if (magnitude > peak) peak = magnitude;
  }
  return peak;
}

describe("offline renderer", () => {
  /*
   * These two run first on purpose. Every identity assertion below is only
   * meaningful if the document's notes reach an instrument and if the render
   * position actually depends on the transport. Both were false in an earlier
   * draft, and every test still passed.
   */

  it("has an instrument that responds to notes", () => {
    const silent = song();
    silent.arrangement.clips = [];

    const withNotes = renderOffline(song(), { sampleRate: SR, endTick: PPQ });
    const withoutNotes = renderOffline(silent, {
      sampleRate: SR,
      endTick: PPQ,
    });

    expect(peakOf(withNotes.channels[0])).toBeGreaterThan(0.01);
    // If this is not silent the instrument is free-running and the arrangement
    // is decorative, which makes the determinism test below prove nothing.
    expect(peakOf(withoutNotes.channels[0])).toBe(0);
  });

  it("renders different audio from a different start position", () => {
    const doc = song();
    const fromStart = renderOffline(doc, {
      sampleRate: SR,
      startTick: 0,
      endTick: PPQ,
    });
    const fromBeatTwo = renderOffline(doc, {
      sampleRate: SR,
      startTick: PPQ,
      endTick: PPQ * 2,
    });

    expect(fromBeatTwo.frames).toBe(fromStart.frames);
    // Deleting the renderer's transport seek must break something. This is the
    // test that notices.
    expect(Array.from(fromBeatTwo.channels[0])).not.toEqual(
      Array.from(fromStart.channels[0]),
    );
  });

  it("renders at the realtime block size by default", () => {
    // The engine is block-size invariant to about six decimal places, which is
    // inaudible but is not bit-identity. Matching the worklet's block exactly is
    // what turns "sounds the same" into "is the same bytes", so it is asserted
    // directly rather than left as an implication of the test below.
    expect(OFFLINE_BLOCK_SIZE).toBe(BLOCK);
  });

  // The test this whole task exists for.
  it("renders bit-identically to realtime playback", () => {
    const doc = song();
    // No blockSize: the default is the thing that ships, so the default is what
    // has to match realtime. Pinning it here would leave the default untested
    // and let someone raise it for throughput without a single test noticing.
    const offline = renderOffline(doc, { sampleRate: SR });

    expect(offline.frames).toBeGreaterThan(0);
    expect(offline.errors).toEqual([]);
    expect(offline.cancelled).toBe(false);

    const realtime = captureRealtime(doc, offline.frames);

    for (let channel = 0; channel < 2; channel++) {
      // Not toBeCloseTo. A bounce that merely rounds to what was heard is a
      // bounce nobody can verify: the whole determinism contract is that the
      // same document and the same seed give the same bytes.
      expect(Array.from(offline.channels[channel])).toEqual(
        Array.from(realtime[channel]),
      );
    }
  });

  it("produces audible audio, so the identity above is not silence", () => {
    const { channels } = renderOffline(song(), { sampleRate: SR });
    expect(peakOf(channels[0])).toBeGreaterThan(0.01);
  });

  it("renders the same bytes every time", () => {
    const doc = song();
    const first = renderOffline(doc, { sampleRate: SR });
    for (let i = 0; i < 3; i++) {
      const again = renderOffline(doc, { sampleRate: SR });
      expect(Array.from(again.channels[0])).toEqual(
        Array.from(first.channels[0]),
      );
    }
  });

  it("renders a requested range rather than the whole song", () => {
    const doc = song();
    const full = renderOffline(doc, { sampleRate: SR });
    const half = renderOffline(doc, { sampleRate: SR, endTick: PPQ });

    expect(half.frames).toBeLessThan(full.frames);
    // 120 BPM, one quarter note: half a second.
    expect(half.frames).toBe(SR / 2);
  });

  it("starts a range where it was asked to", () => {
    const doc = song();
    const fromSecond = renderOffline(doc, {
      sampleRate: SR,
      startTick: PPQ,
      endTick: PPQ * 2,
    });
    const realtime = captureRealtime(doc, fromSecond.frames, {
      startTick: PPQ,
    });

    expect(Array.from(fromSecond.channels[0])).toEqual(Array.from(realtime[0]));
  });

  it("lengthens the render when the song slows down", () => {
    const flat = renderOffline(song(), { sampleRate: SR, endTick: PPQ * 2 });
    const slowing = renderOffline(
      song({
        tempo_map: [
          { tick: 0, bpm: 120, curve: "step" },
          { tick: PPQ, bpm: 60, curve: "step" },
        ],
      }),
      { sampleRate: SR, endTick: PPQ * 2 },
    );

    // Two quarter notes: 0.5 s each at 120 BPM, so 1 s flat. Halving the tempo
    // at the second stretches it to 1 s, for 1.5 s total. Sizing the render
    // from the first tempo event alone would truncate that second beat by a
    // third, and the rest of this file is at 120 BPM throughout, so nothing
    // else here would notice.
    expect(flat.frames).toBe(SR);
    expect(slowing.frames).toBe(SR * 1.5);
  });

  it("renders a tail past the end so releases are not cut off", () => {
    const doc = song();
    const dry = renderOffline(doc, { sampleRate: SR });
    const withTail = renderOffline(doc, { sampleRate: SR, tailSeconds: 1 });

    expect(withTail.frames).toBe(dry.frames + SR);
    // The tail is appended, not blended: the shared span must be untouched.
    expect(Array.from(withTail.channels[0].subarray(0, dry.frames))).toEqual(
      Array.from(dry.channels[0]),
    );
  });

  it("reports progress that reaches completion", () => {
    const seen: number[] = [];
    renderOffline(song(), {
      sampleRate: SR,
      progressInterval: 8,
      onProgress: (progress) => seen.push(progress.fraction),
    });

    expect(seen.length).toBeGreaterThan(1);
    expect(seen.at(-1)).toBe(1);
    // Monotonic, so a progress bar never runs backwards.
    for (let i = 1; i < seen.length; i++) {
      expect(seen[i]).toBeGreaterThanOrEqual(seen[i - 1]);
    }
  });

  it("stops early when cancelled and returns the partial render", () => {
    let calls = 0;
    const result = renderOffline(song(), {
      sampleRate: SR,
      progressInterval: 4,
      shouldCancel: () => ++calls >= 2,
    });

    expect(result.cancelled).toBe(true);
    expect(result.frames).toBeGreaterThan(0);
    expect(result.frames).toBeLessThan(SR);
    expect(result.channels[0].length).toBe(result.frames);
  });

  it("bounds an empty song by the playlist rather than rendering nothing", () => {
    const empty = song({
      arrangement: {
        clips: [],
        markers: [],
        sections: [],
        automation: [],
      },
    });
    expect(documentEndTick(empty)).toBe(3840);
    expect(renderOffline(empty, { sampleRate: SR }).frames).toBeGreaterThan(0);
  });

  it("reports node types it could not build", () => {
    const doc = song();
    doc.graph.nodes.push({
      id: "mystery",
      type: "not.a.real.node",
      realm: "rt",
      params: {},
    });
    expect(renderOffline(doc, { sampleRate: SR }).unknownTypes).toContain(
      "not.a.real.node",
    );
  });
});

describe("WAV codec", () => {
  const channels = [
    Float32Array.from({ length: 64 }, (_, i) => Math.sin(i / 4) * 0.5),
    Float32Array.from({ length: 64 }, (_, i) => Math.cos(i / 4) * 0.5),
  ];

  it("round-trips 32-bit float exactly", () => {
    const decoded = decodeWav(
      encodeWav({ channels, sampleRate: SR }, { bitDepth: 32 }),
    );
    expect(decoded.sampleRate).toBe(SR);
    expect(decoded.channels).toHaveLength(2);
    // Float is the default because it is the only depth that loses nothing.
    expect(Array.from(decoded.channels[0])).toEqual(Array.from(channels[0]));
    expect(Array.from(decoded.channels[1])).toEqual(Array.from(channels[1]));
  });

  for (const bitDepth of [16, 24] as const) {
    it(`round-trips ${bitDepth}-bit within its quantisation step`, () => {
      const decoded = decodeWav(
        encodeWav({ channels, sampleRate: SR }, { bitDepth }),
      );
      const step = 2 / 2 ** bitDepth;
      for (let i = 0; i < channels[0].length; i++) {
        expect(Math.abs(decoded.channels[0][i] - channels[0][i])).toBeLessThan(
          step,
        );
      }
    });
  }

  it("clamps rather than wrapping on integer overs", () => {
    const hot = [Float32Array.from([2, -2]), Float32Array.from([2, -2])];
    const decoded = decodeWav(
      encodeWav({ channels: hot, sampleRate: SR }, { bitDepth: 16 }),
    );
    // Wrapping would flip the polarity and turn an over into a loud click.
    expect(decoded.channels[0][0]).toBeGreaterThan(0.99);
    expect(decoded.channels[0][1]).toBeLessThan(-0.99);
  });

  it("rejects a buffer that is not a WAV file", () => {
    expect(() => decodeWav(new ArrayBuffer(64))).toThrow(/not a WAV/);
  });

  it("finds the format past chunks it does not recognise", () => {
    const real = encodeWav({ channels, sampleRate: SR }, { bitDepth: 16 });
    // Splice a LIST chunk between WAVE and fmt , which is what real recorders
    // write and what a fixed-offset parser reads straight past.
    const listBytes = 8 + 10;
    const padded = new Uint8Array(real.byteLength + listBytes);
    const source = new Uint8Array(real);
    padded.set(source.subarray(0, 12), 0);
    padded.set(new TextEncoder().encode("LIST"), 12);
    new DataView(padded.buffer).setUint32(16, 10, true);
    padded.set(source.subarray(12), 12 + listBytes);

    const decoded = decodeWav(padded.buffer);
    expect(decoded.sampleRate).toBe(SR);
    expect(decoded.channels).toHaveLength(2);
  });

  it("encodes a render that decodes back to the same audio", () => {
    const rendered = renderOffline(song(), { sampleRate: SR, endTick: PPQ });
    const decoded = decodeWav(
      encodeWav(
        { channels: rendered.channels, sampleRate: rendered.sampleRate },
        { bitDepth: 32 },
      ),
    );
    expect(decoded.channels[0].length).toBe(rendered.frames);
    expect(Array.from(decoded.channels[0])).toEqual(
      Array.from(rendered.channels[0]),
    );
  });
});

describe("render worker", () => {
  function collect(message: Parameters<typeof handleRenderMessage>[0]) {
    const messages: FromRenderWorker[] = [];
    handleRenderMessage(message, (out) => messages.push(out));
    return messages;
  }

  it("replies with an encoded WAV when a bit depth is asked for", () => {
    const messages = collect({
      type: "render",
      doc: song(),
      sampleRate: SR,
      endTick: PPQ,
      bitDepth: 24,
    });

    const done = messages.at(-1);
    expect(done?.type).toBe("done");
    if (done?.type !== "done") return;
    expect(done.wav).toBeInstanceOf(ArrayBuffer);
    expect(done.channels).toBeUndefined();
    expect(decodeWav(done.wav!).sampleRate).toBe(SR);
  });

  it("replies with planar floats when no bit depth is given", () => {
    const messages = collect({
      type: "render",
      doc: song(),
      sampleRate: SR,
      endTick: PPQ,
    });

    const done = messages.at(-1);
    expect(done?.type).toBe("done");
    if (done?.type !== "done") return;
    expect(done.wav).toBeUndefined();
    expect(done.channels).toHaveLength(2);
    expect(done.frames).toBe(SR / 2);
  });

  it("reports a failure rather than throwing across the boundary", () => {
    // A worker that throws leaves the host's promise pending forever, so the
    // error has to come back as a message.
    const messages = collect({
      type: "render",
      doc: null as unknown as StudioProject,
      sampleRate: SR,
    });
    expect(messages.at(-1)?.type).toBe("error");
  });
});

describe("render job", () => {
  /** A Worker stand-in: vitest has no real one, and the point here is wiring. */
  function fakeWorker() {
    const worker = {
      onmessage: null as ((event: MessageEvent) => void) | null,
      onerror: null as ((event: ErrorEvent) => void) | null,
      postMessage: vi.fn(),
      terminate: vi.fn(),
    };
    return worker;
  }

  it("sends the request and resolves with the worker's result", async () => {
    const worker = fakeWorker();
    const progress: number[] = [];
    const job = startRenderJob({
      doc: song(),
      bitDepth: 16,
      onProgress: (p) => progress.push(p.fraction),
      createWorker: () => worker as unknown as Worker,
    });

    // The request must actually carry the render parameters; a job that posts
    // an empty message would still resolve and would render the wrong thing.
    expect(worker.postMessage).toHaveBeenCalledTimes(1);
    const request = worker.postMessage.mock.calls[0][0];
    expect(request.type).toBe("render");
    expect(request.bitDepth).toBe(16);
    expect(request.doc.id).toBe("s");

    worker.onmessage?.({
      data: { type: "progress", frames: 50, totalFrames: 100, fraction: 0.5 },
    } as MessageEvent);
    worker.onmessage?.({
      data: {
        type: "done",
        wav: new ArrayBuffer(8),
        sampleRate: SR,
        frames: 100,
        unknownTypes: [],
        errors: [],
      },
    } as MessageEvent);

    const result = await job.result;
    expect(result.frames).toBe(100);
    expect(progress).toEqual([0.5]);
    // Terminated on completion: a worker per render, never pooled.
    expect(worker.terminate).toHaveBeenCalled();
  });

  it("cancels by terminating the worker", async () => {
    const worker = fakeWorker();
    const job = startRenderJob({
      doc: song(),
      createWorker: () => worker as unknown as Worker,
    });

    job.cancel();

    await expect(job.result).rejects.toBeInstanceOf(RenderCancelled);
    expect(worker.terminate).toHaveBeenCalled();
  });

  it("rejects when the worker fails to start", async () => {
    const worker = fakeWorker();
    const job = startRenderJob({
      doc: song(),
      createWorker: () => worker as unknown as Worker,
    });

    worker.onerror?.({ message: "module not found" } as ErrorEvent);

    await expect(job.result).rejects.toThrow(/module not found/);
  });

  it("ignores messages arriving after it has settled", async () => {
    const worker = fakeWorker();
    const job = startRenderJob({
      doc: song(),
      createWorker: () => worker as unknown as Worker,
    });

    const done = {
      data: {
        type: "done",
        sampleRate: SR,
        frames: 1,
        unknownTypes: [],
        errors: [],
      },
    } as MessageEvent;
    worker.onmessage?.(done);
    // A second reply must not reject an already-resolved promise.
    worker.onmessage?.({
      data: { type: "error", message: "late" },
    } as MessageEvent);

    await expect(job.result).resolves.toMatchObject({ frames: 1 });
  });
});

describe("studio render store", () => {
  /**
   * A worker stand-in that replies on demand.
   *
   * The store's job is sequencing — one render at a time, progress forwarded,
   * cancellation distinguished from failure — so the worker is scripted rather
   * than real. The real worker is covered above through `handleRenderMessage`,
   * and its bundling is covered by the build.
   */
  function scriptedWorker() {
    const worker = {
      onmessage: null as ((event: MessageEvent) => void) | null,
      onerror: null as ((event: ErrorEvent) => void) | null,
      postMessage: vi.fn(),
      terminate: vi.fn(),
    };
    const send = (data: FromRenderWorker) =>
      worker.onmessage?.({ data } as MessageEvent);
    return { worker, send };
  }

  const finished = (frames = 100): FromRenderWorker => ({
    type: "done",
    wav: new ArrayBuffer(64),
    sampleRate: SR,
    frames,
    unknownTypes: [],
    errors: [],
  });

  it("renders to a downloadable blob and reports progress", async () => {
    const { worker, send } = scriptedWorker();
    const store = createStudioRender({
      doc: ref(song()),
      createWorker: () => worker as unknown as Worker,
    });

    const pending = store.render();
    expect(store.rendering.value).toBe(true);

    send({ type: "progress", frames: 25, totalFrames: 100, fraction: 0.25 });
    expect(store.progress.value).toBe(0.25);

    send(finished());
    expect(await pending).toBe(true);

    expect(store.rendering.value).toBe(false);
    expect(store.result.value?.frames).toBe(100);
    expect(store.result.value?.blob.type).toBe("audio/wav");
    // Named from the song, so a folder of renders is readable.
    expect(store.result.value?.name).toBe("s.wav");
    expect(store.lastError.value).toBe("");
  });

  it("treats cancellation as a user action, not an error", async () => {
    const { worker } = scriptedWorker();
    const store = createStudioRender({
      doc: ref(song()),
      createWorker: () => worker as unknown as Worker,
    });

    const pending = store.render();
    store.cancel();

    expect(await pending).toBe(false);
    // A cancel message in the error banner would be noise: the user did it.
    expect(store.lastError.value).toBe("");
    expect(store.rendering.value).toBe(false);
    expect(worker.terminate).toHaveBeenCalled();
  });

  it("reports a genuine failure", async () => {
    const { worker, send } = scriptedWorker();
    const store = createStudioRender({
      doc: ref(song()),
      createWorker: () => worker as unknown as Worker,
    });

    const pending = store.render();
    send({ type: "error", message: "compile failed" });

    expect(await pending).toBe(false);
    expect(store.lastError.value).toBe("compile failed");
  });

  it("surfaces nodes that could not be rendered", async () => {
    const { worker, send } = scriptedWorker();
    const store = createStudioRender({
      doc: ref(song()),
      createWorker: () => worker as unknown as Worker,
    });

    const pending = store.render();
    send({ ...finished(), unknownTypes: ["ai.stem"] });

    expect(await pending).toBe(true);
    // The file is usable, so this is a warning beside a result rather than a
    // failure — but silently dropping an instrument would be worse.
    expect(store.lastError.value).toContain("ai.stem");
    expect(store.result.value).not.toBeNull();
  });

  it("cancels a render in flight when a new one starts", async () => {
    const workers: ReturnType<typeof scriptedWorker>[] = [];
    const store = createStudioRender({
      doc: ref(song()),
      createWorker: () => {
        const next = scriptedWorker();
        workers.push(next);
        return next.worker as unknown as Worker;
      },
    });

    const first = store.render();
    const second = store.render();

    // Two renders competing for cores would starve the audio thread, and the
    // loser would finish into a UI that has moved on.
    expect(workers).toHaveLength(2);
    expect(workers[0].worker.terminate).toHaveBeenCalled();

    workers[1].send(finished(42));
    expect(await second).toBe(true);
    expect(await first).toBe(false);
    expect(store.result.value?.frames).toBe(42);
  });

  it("does nothing without an open document", async () => {
    const store = createStudioRender({
      doc: ref(null),
      createWorker: () => {
        throw new Error("should not start a worker");
      },
    });
    expect(await store.render()).toBe(false);
  });
});
