import { afterEach, describe, expect, it, vi } from "vitest";

const engineMock = vi.hoisted(() => ({
  ensureReady: vi.fn(async () => {}),
  synthesize: vi.fn(async () => ({
    samples: new Float32Array(0),
    sampleRate: 44100,
    durationSec: 0,
  })),
  synthesizeStream: vi.fn(),
}));

vi.mock("@/lib/tts/supertonic/serverEngine", () => ({
  serverEngine: engineMock,
}));

import { SupertonicStreamer } from "@/lib/tts/supertonic/streamer";

class FakeAudioContext {
  currentTime = 1;
  state = "running";
  destination = {};
  source = {
    buffer: null,
    connect: vi.fn(),
    start: vi.fn(),
    stop: vi.fn(),
    onended: null as ((event: Event) => void) | null,
  };

  createBuffer = vi.fn(() => ({
    duration: 1 / 44100,
    copyToChannel: vi.fn(),
  }));

  createBufferSource = vi.fn(() => this.source);
  resume = vi.fn(async () => {});
}

afterEach(() => {
  vi.clearAllMocks();
  Reflect.deleteProperty(window, "AudioContext");
});

describe("SupertonicStreamer", () => {
  it("closes the playback context exactly once on disposal", async () => {
    const ctx = Object.assign(new FakeAudioContext(), {
      close: vi.fn(async () => {}),
    });
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return ctx;
        }
      },
    });
    const streamer = new SupertonicStreamer({
      getSettings: () => ({
        defaultEnabled: true,
        streamChunking: "sentence",
        sessionEnabled: {},
      }),
      isEnabledForSession: () => true,
    });
    await streamer.unlockAudio();
    streamer.dispose();
    streamer.dispose();
    expect(ctx.close).toHaveBeenCalledOnce();
  });

  it("schedules each streamed PCM chunk as soon as it arrives", async () => {
    const audioContext = new FakeAudioContext();
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return audioContext;
        }
      },
    });
    engineMock.synthesizeStream.mockImplementation(
      async (_options, onChunk) => {
        await onChunk(new Float32Array([0.25]), 44100);
        return {
          samples: new Float32Array(0),
          sampleRate: 44100,
          durationSec: 1 / 44100,
        };
      },
    );

    const streamer = new SupertonicStreamer({
      getSettings: () => ({
        defaultEnabled: true,
        streamChunking: "sentence",
        sessionEnabled: {},
      }),
      isEnabledForSession: () => true,
    });

    streamer.begin("session", "message");
    streamer.pushDelta("session", "message", "Hello streaming world.");

    await vi.waitFor(() => {
      expect(engineMock.synthesizeStream).toHaveBeenCalledOnce();
      expect(audioContext.source.start).toHaveBeenCalledOnce();
    });
    expect(engineMock.synthesize).not.toHaveBeenCalled();

    streamer.stop();
  });

  it("flushes short clauses quickly and reports realtime playback state", async () => {
    vi.useFakeTimers();
    const audioContext = new FakeAudioContext();
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return audioContext;
        }
      },
    });
    engineMock.synthesizeStream.mockImplementation(
      async (_options, onChunk) => {
        await onChunk(new Float32Array([0.25]), 44100);
        return {
          samples: new Float32Array(0),
          sampleRate: 44100,
          durationSec: 1 / 44100,
        };
      },
    );
    const states: boolean[] = [];
    const streamer = new SupertonicStreamer({
      getSettings: () => ({
        defaultEnabled: true,
        streamChunking: "sentence",
        sessionEnabled: {},
      }),
      isEnabledForSession: () => true,
      isRealtimeSession: () => true,
      onPlaybackStateChange: (_sessionId, speaking) => states.push(speaking),
    });

    streamer.begin("session", "message");
    streamer.pushDelta(
      "session",
      "message",
      "I can help you with that right now ",
    );
    await vi.advanceTimersByTimeAsync(150);
    await Promise.resolve();

    expect(engineMock.synthesizeStream).toHaveBeenCalledOnce();
    expect(states).toEqual([true]);
    audioContext.source.onended?.(new Event("ended"));
    expect(states).toEqual([true, false]);

    streamer.stop();
    vi.useRealTimers();
  });

  it("resets the playback cursor when barge-in cancels queued audio", async () => {
    const audioContext = new FakeAudioContext();
    audioContext.createBuffer.mockReturnValue({
      duration: 4,
      copyToChannel: vi.fn(),
    });
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return audioContext;
        }
      },
    });
    engineMock.synthesizeStream.mockImplementation(
      async (_options, onChunk) => {
        await onChunk(new Float32Array([0.25]), 44100);
        return {
          samples: new Float32Array(0),
          sampleRate: 44100,
          durationSec: 1 / 44100,
        };
      },
    );
    const streamer = new SupertonicStreamer({
      getSettings: () => ({
        defaultEnabled: true,
        streamChunking: "sentence",
        sessionEnabled: {},
      }),
      isEnabledForSession: () => true,
    });

    streamer.begin("session", "message-1");
    streamer.pushDelta("session", "message-1", "This audio is interrupted.");
    await vi.waitFor(() =>
      expect(audioContext.source.start).toHaveBeenCalled(),
    );
    streamer.stop("session");

    audioContext.currentTime = 1.1;
    streamer.begin("session", "message-2");
    streamer.pushDelta("session", "message-2", "The reply starts promptly.");
    await vi.waitFor(() =>
      expect(audioContext.source.start).toHaveBeenCalledTimes(2),
    );

    expect(audioContext.source.start.mock.calls[1][0]).toBeCloseTo(1.12, 5);
    streamer.stop();
  });

  it("lets the current sentence finish on graceful barge-in", async () => {
    vi.useFakeTimers();
    const audioContext = new FakeAudioContext();
    audioContext.createBuffer.mockReturnValue({
      duration: 1,
      copyToChannel: vi.fn(),
    });
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return audioContext;
        }
      },
    });
    engineMock.synthesizeStream.mockImplementation(
      async (_options, onChunk) => {
        await onChunk(new Float32Array([0.25]), 44100);
        return {
          samples: new Float32Array(0),
          sampleRate: 44100,
          durationSec: 1 / 44100,
        };
      },
    );
    const states: boolean[] = [];
    const streamer = new SupertonicStreamer({
      getSettings: () => ({
        defaultEnabled: true,
        streamChunking: "sentence",
        sessionEnabled: {},
      }),
      isEnabledForSession: () => true,
      onPlaybackStateChange: (_sessionId, speaking) => states.push(speaking),
    });

    streamer.begin("session", "message");
    streamer.pushDelta("session", "message", "Please finish this sentence.");
    await vi.waitFor(() =>
      expect(audioContext.source.start).toHaveBeenCalled(),
    );
    expect(states).toEqual([true]);

    const graceful = streamer.gracefulStop("session");
    // Already-scheduled audio must keep playing through barge-in.
    expect(audioContext.source.stop).not.toHaveBeenCalled();

    audioContext.currentTime = 2.1;
    audioContext.source.onended?.(new Event("ended"));
    await vi.advanceTimersByTimeAsync(50);
    await graceful;

    expect(states).toEqual([true, false]);
    streamer.stop();
    vi.useRealTimers();
  });
});

describe("SupertonicStreamer chunking modes", () => {
  function mountStreamer(streamChunking: "sentence" | "message") {
    const audioContext = new FakeAudioContext();
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return audioContext;
        }
      },
    });
    engineMock.synthesizeStream.mockImplementation(
      async (_options, onChunk) => {
        await onChunk(new Float32Array([0.25]), 24000);
        return {
          samples: new Float32Array(0),
          sampleRate: 24000,
          durationSec: 1 / 24000,
        };
      },
    );
    return new SupertonicStreamer({
      getSettings: () => ({
        defaultEnabled: true,
        streamChunking,
        sessionEnabled: {},
      }),
      isEnabledForSession: () => true,
    });
  }

  it("withdraws rejected speech even when synthesis is already in flight", async () => {
    const streamer = mountStreamer("sentence");
    const rejected = "This response is rejected.";
    streamer.pushDelta("s", "m", rejected);
    const { signal } = engineMock.synthesizeStream.mock.calls[0][0];
    streamer.rollback("s", "m", rejected.length);
    expect(signal.aborted).toBe(true);
    streamer.finalize("s", "m", "Corrected.");
    await vi.waitFor(() =>
      expect(engineMock.synthesizeStream).toHaveBeenCalledTimes(2),
    );
    expect(engineMock.synthesizeStream.mock.calls[1][0].text).toBe(
      "Corrected.",
    );
    streamer.stop();
  });

  it("holds back synthesis when playback stalls and frees the reader on stop", async () => {
    vi.useFakeTimers();
    const ctx = new FakeAudioContext();
    const streamer = mountStreamer("sentence");
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return ctx;
        }
      },
    });
    ctx.createBuffer.mockReturnValue({ duration: 1, copyToChannel: vi.fn() });
    const done = vi.fn();
    engineMock.synthesizeStream.mockImplementation(
      async ({ signal }, onChunk) => {
        for (let i = 0; i < 500 && !signal.aborted; ++i)
          await onChunk(new Float32Array([0.5]), 8000);
        done();
      },
    );
    try {
      streamer.finalize("s", "m", "Speak this.");
      await vi.advanceTimersByTimeAsync(100);
      expect(ctx.source.start).toHaveBeenCalledTimes(3);
      expect(done).not.toHaveBeenCalled();
      ctx.currentTime += 1;
      await vi.advanceTimersByTimeAsync(100);
      expect(ctx.source.start).toHaveBeenCalledTimes(4);
      streamer.stop();
      await vi.advanceTimersByTimeAsync(100);
      expect(done).toHaveBeenCalledOnce();
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      streamer.stop();
      vi.useRealTimers();
    }
  });

  it("never lets an old barge-in timer stop a newer response", async () => {
    vi.useFakeTimers();
    const ctx = new FakeAudioContext();
    const streamer = mountStreamer("sentence");
    Object.defineProperty(window, "AudioContext", {
      configurable: true,
      value: class {
        constructor() {
          return ctx;
        }
      },
    });
    try {
      streamer.finalize("s", "first", "First");
      await vi.advanceTimersByTimeAsync(1);
      const draining = streamer.gracefulStop("s");
      streamer.finalize("s", "second", "Next");
      await vi.advanceTimersByTimeAsync(1);
      ctx.currentTime += 1;
      await vi.advanceTimersByTimeAsync(200);
      await draining;
      expect(ctx.source.start).toHaveBeenCalledTimes(2);
      expect(ctx.source.stop).toHaveBeenCalledTimes(1);
    } finally {
      streamer.stop();
      vi.useRealTimers();
    }
  });

  it("drops oversized speech once without resurrecting it on final", async () => {
    const streamer = mountStreamer("message");
    const large = "word ".repeat(20000);
    streamer.pushDelta("s", "m", large);
    streamer.pushDelta("s", "m", "small");
    streamer.finalize("s", "m", large);
    expect(engineMock.synthesizeStream).not.toHaveBeenCalled();
    streamer.finalize("s", "next", "Small");
    expect(engineMock.synthesizeStream).toHaveBeenCalledOnce();
    streamer.stop();
  });
  const reply = "First sentence here. Second sentence here. Third one here.";

  it("sends one request per sentence by default", async () => {
    const streamer = mountStreamer("sentence");

    streamer.begin("s", "m");
    streamer.pushDelta("s", "m", reply);
    streamer.finalize("s", "m", reply);

    await vi.waitFor(() => {
      expect(engineMock.synthesizeStream).toHaveBeenCalledTimes(3);
    });
  });

  // The reported symptom: an LM+codec backend re-derives the voice on every
  // request, so three requests meant three subtly different voices in one
  // reply. One request per message is the only thing that removes the seam.
  it("sends the whole reply as one request in message mode", async () => {
    const streamer = mountStreamer("message");

    streamer.begin("s", "m");
    streamer.pushDelta("s", "m", reply);

    // Nothing may be spoken while the reply is still streaming in.
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(engineMock.synthesizeStream).not.toHaveBeenCalled();

    streamer.finalize("s", "m", reply);

    await vi.waitFor(() => {
      expect(engineMock.synthesizeStream).toHaveBeenCalledOnce();
    });
    expect(engineMock.synthesizeStream.mock.calls[0][0].text).toBe(reply);
  });
});
