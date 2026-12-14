import { afterEach, describe, expect, it, vi } from "vitest";
import { serverEngine } from "@/lib/tts/supertonic/serverEngine";

function sseFrame(obj: unknown): string {
  return `data: ${JSON.stringify(obj)}\n\n`;
}

// Build a Response whose body streams the given SSE text in arbitrary byte
// slices, to exercise the frame-boundary buffering.
function streamingResponse(text: string, chunkSize = 7): Response {
  const bytes = new TextEncoder().encode(text);
  let pos = 0;
  const body = new ReadableStream<Uint8Array>({
    pull(controller) {
      if (pos >= bytes.length) {
        controller.close();
        return;
      }
      controller.enqueue(bytes.slice(pos, pos + chunkSize));
      pos += chunkSize;
    },
  });
  return new Response(body, { status: 200 });
}

function pcm16Base64(samples: number[]): string {
  const pcm = new Int16Array(samples);
  const bytes = new Uint8Array(pcm.buffer);
  let bin = "";
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin);
}

// The engine logs every failure it reports, so a test of a failure expects the
// log line as well as the state.
function captureWarnings() {
  return vi.spyOn(console, "warn").mockImplementation(() => {});
}

function expectFailureLogged(
  warned: ReturnType<typeof captureWarnings>,
  detail: string,
) {
  expect(warned).toHaveBeenCalledExactlyOnceWith(
    "Server TTS:",
    expect.stringContaining(detail),
  );
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("serverEngine.synthesize", () => {
  it("delivers the first PCM chunk before the SSE response finishes", async () => {
    const firstFrame = sseFrame({
      type: "tts_chunk",
      b64: pcm16Base64([0, 16384]),
      rate: 44100,
      bytes: 4,
    });
    let closeStream!: () => void;
    const response = new Response(
      new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(new TextEncoder().encode(firstFrame));
          closeStream = () => {
            controller.enqueue(
              new TextEncoder().encode(sseFrame({ type: "done", rate: 44100 })),
            );
            controller.close();
          };
        },
      }),
      { status: 200 },
    );
    vi.spyOn(globalThis, "fetch").mockResolvedValue(response);

    let requestFinished = false;
    let deliverFirst!: () => void;
    const firstDelivered = new Promise<void>((resolve) => {
      deliverFirst = resolve;
    });
    const received: number[][] = [];
    const request = serverEngine
      .synthesizeStream({ text: "Hello world." }, (samples) => {
        received.push(Array.from(samples));
        deliverFirst();
      })
      .finally(() => {
        requestFinished = true;
      });

    await firstDelivered;
    expect(requestFinished).toBe(false);
    expect(received).toHaveLength(1);
    expect(received[0].map((v) => Math.round(v * 10) / 10)).toEqual([0, 0.5]);

    closeStream();
    await request;
  });

  it("decodes streamed tts_chunk PCM16 frames into float32 samples", async () => {
    const b64a = pcm16Base64([0, 16384, -16384]); // -> 0, 0.5, -0.5
    const b64b = pcm16Base64([32767]); //           -> ~1.0
    const sse =
      sseFrame({ type: "tts_chunk", b64: b64a, rate: 44100, bytes: 6 }) +
      sseFrame({ type: "tts_chunk", b64: b64b, rate: 44100, bytes: 2 }) +
      sseFrame({ type: "done", rate: 44100 });

    const fetchMock = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(streamingResponse(sse));

    // The declared options are text and a signal. The engine still forwards
    // these four when a caller passes them, and this pins that it does.
    const options = {
      text: "Hello.",
      voiceId: "M1",
      lang: "en",
      totalSteps: 5,
      speed: 1.1,
    };
    const result = await serverEngine.synthesize(options);

    // Posted to /tts with the expected body.
    expect(fetchMock).toHaveBeenCalledOnce();
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe("/tts");
    expect(JSON.parse((init as RequestInit).body as string)).toEqual({
      text: "Hello.",
      voice: "M1",
      lang: "en",
      totalSteps: 5,
      speed: 1.1,
    });

    expect(result.sampleRate).toBe(44100);
    expect(
      Array.from(result.samples).map((v) => Math.round(v * 100) / 100),
    ).toEqual([0, 0.5, -0.5, 1]);
  });

  it("returns empty samples on a non-OK response without throwing", async () => {
    const warned = captureWarnings();
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response("nope", { status: 400 }),
    );
    const result = await serverEngine.synthesize({ text: "hi" });
    expect(result.samples.length).toBe(0);
    expectFailureLogged(warned, "400");
  });

  it("skips empty text", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch");
    const result = await serverEngine.synthesize({ text: "   " });
    expect(fetchMock).not.toHaveBeenCalled();
    expect(result.samples.length).toBe(0);
  });

  // The host renders on demand, so the engine needs no loading and isReady is
  // unconditionally true. getStatus is no longer part of that claim: it now
  // reports the last synthesis outcome so a misconfigured backend surfaces in
  // the UI instead of playing silence, and the preceding non-OK test leaves it
  // in "error" on purpose.
  it("reports as an always-ready server backend", () => {
    expect(serverEngine.isReady()).toBe(true);
    expect(serverEngine.getBackend()).toBe("server");
  });
});

describe("server TTS failure reporting", () => {
  // serverEngine is a module singleton and its error state is deliberately
  // sticky until the next success, so each failure test must hand it back in a
  // clean state or it leaks into unrelated specs.
  afterEach(async () => {
    vi.restoreAllMocks();
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      streamingResponse(
        sseFrame({ type: "tts_chunk", b64: pcm16Base64([1, 2]), rate: 24000 }) +
          sseFrame({ type: "done", rate: 24000 }),
      ),
    );
    await serverEngine.synthesize({ text: "reset" });
    vi.restoreAllMocks();
  });

  // A misconfigured backend used to be a console.warn returning silent audio,
  // which looked exactly like an assistant with nothing to say.
  it("reports status without displaying or logging the backend body", async () => {
    const warned = captureWarnings();
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response("tts not configured: set tts.baseURL or tts.engine", {
        status: 503,
      }),
    );

    const result = await serverEngine.synthesize({ text: "hello" });

    expect(result.samples.length).toBe(0);
    expect(serverEngine.getStatus()).toBe("error");
    expect(serverEngine.getError()).toContain("503");
    expect(serverEngine.getError()).not.toContain("tts not configured");
    expectFailureLogged(warned, "503");
  });

  it.each(["truncated", "error", "sequence", "rate"])(
    "keeps a %s failure after partial playback",
    async (kind) => {
      captureWarnings();
      const audio = {
        type: "tts_chunk",
        rate: 24000,
        b64: pcm16Base64([1, 2]),
        seq: 0,
      };
      const extra =
        kind === "error"
          ? { type: "error", error: "private-marker" }
          : kind === "rate"
            ? { ...audio, rate: 16000, seq: 1 }
            : { ...audio, seq: 3 };
      vi.spyOn(globalThis, "fetch").mockResolvedValue(
        streamingResponse(
          sseFrame(audio) +
            (kind === "truncated"
              ? ""
              : sseFrame(extra) + sseFrame({ type: "done", rate: 24000 })),
        ),
      );
      const result = await serverEngine.synthesize({ text: "test" });
      expect(serverEngine.getStatus()).toBe("error");
      expect(serverEngine.getError()).not.toContain("private-marker");
      expect(result.samples).toHaveLength(0);
    },
  );

  it("reports a transport failure", async () => {
    const warned = captureWarnings();
    vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("boom"));

    await serverEngine.synthesize({ text: "hello" });

    expect(serverEngine.getStatus()).toBe("error");
    expect(serverEngine.getError()).not.toContain("boom");
    expectFailureLogged(warned, "Speech request failed");
  });

  it("notifies status listeners so the store can surface the error", async () => {
    const seen: string[] = [];
    const unsubscribe = serverEngine.onStatus((status) => seen.push(status));
    const warned = captureWarnings();
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response("nope", { status: 502 }),
    );

    await serverEngine.synthesize({ text: "hello" });
    unsubscribe();

    expect(seen).toContain("error");
    expectFailureLogged(warned, "502");
  });
});

describe("desktop host buffered fallback", () => {
  afterEach(() => {
    document.documentElement.removeAttribute("data-host");
    vi.restoreAllMocks();
  });

  // WKWebView exposes no readable stream body for custom-scheme responses, so
  // the desktop app read zero frames and played silence. The buffered path must
  // decode the identical SSE payload.
  it("decodes audio when the response body cannot be streamed", async () => {
    document.documentElement.dataset.host = "desktop";
    const payload =
      sseFrame({
        type: "tts_chunk",
        b64: pcm16Base64([100, -100]),
        rate: 24000,
      }) +
      sseFrame({
        type: "tts_chunk",
        b64: pcm16Base64([200, -200]),
        rate: 24000,
      }) +
      sseFrame({ type: "done", rate: 24000 });

    // No body property at all, mirroring the webview.
    const response = new Response(payload, { status: 200 });
    Object.defineProperty(response, "body", { value: null });
    vi.spyOn(globalThis, "fetch").mockResolvedValue(response);

    const chunks: Float32Array[] = [];
    let rate = 0;
    const result = await serverEngine.synthesizeStream(
      { text: "hello" },
      (samples, sampleRate) => {
        chunks.push(samples);
        rate = sampleRate;
      },
    );

    expect(chunks.length).toBe(2);
    expect(chunks[0].length).toBe(2);
    expect(rate).toBe(24000);
    expect(result.sampleRate).toBe(24000);
    expect(serverEngine.getError()).toBe("");
  });

  it("reports when the stream carried no audio frames", async () => {
    document.documentElement.dataset.host = "desktop";
    const response = new Response(sseFrame({ type: "done", rate: 24000 }), {
      status: 200,
    });
    Object.defineProperty(response, "body", { value: null });
    vi.spyOn(globalThis, "fetch").mockResolvedValue(response);
    const warned = captureWarnings();

    await serverEngine.synthesize({ text: "hello" });

    expect(serverEngine.getStatus()).toBe("error");
    expect(serverEngine.getError()).toContain("no audio frames");
    expectFailureLogged(warned, "no audio frames");
  });
});
