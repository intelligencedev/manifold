// @ts-nocheck
// Server-backed TTS engine: instead of running Supertonic in-browser via
// onnxruntime-web (WebGPU/WASM), stream audio from Manifold's host-side /tts
// endpoint (tts.engine = born | supertonic). Mirrors the public surface of
// ./engine's supertonicEngine so the store and streamer use it unchanged.
//
// Why host-side for THIS workload: ~380 MB of weights per client download, and
// born runs the same graphs on the GPU in pure Go (gogpu/wgpu). It is not a
// precedent against browser WebGPU — Manifold uses GPU compute on both sides and
// chooses per workload. See wiki/architecture/compute-placement.md.
import type {
  EngineStatus,
  SynthesizeOptions,
  SynthesizeResult,
} from "./constants";

const TTS_ENDPOINT = "/tts";

// The desktop shell marks its root document; the browser build never does.
function isDesktopHost(): boolean {
  return (
    typeof document !== "undefined" &&
    document.documentElement.dataset.host === "desktop"
  );
}

function decodePcm16Base64(b64: string): Int16Array {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  // Copy into an aligned buffer so Int16Array is always valid.
  return new Int16Array(
    bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength),
  );
}

function pcm16ToFloat32(pcm: Int16Array): Float32Array {
  const samples = new Float32Array(pcm.length);
  for (let i = 0; i < pcm.length; i++) samples[i] = pcm[i] / 32768;
  return samples;
}

type StreamChunkHandler = (
  samples: Float32Array,
  sampleRate: number,
) => void | Promise<void>;

class ServerTtsEngine {
  private status: EngineStatus = "ready";
  private statusListeners = new Set<(status: EngineStatus) => void>();
  // Every failure below used to be a console.warn returning silent audio, so a
  // misconfigured backend was indistinguishable from an assistant with nothing
  // to say. Record it so the store and Settings can show what went wrong.
  private lastError = "";

  private fail(message: string): void {
    this.lastError = message;
    console.warn("Server TTS:", message);
    this.setStatus("error");
  }

  private clearError(): void {
    this.lastError = "";
    if (this.status !== "ready") this.setStatus("ready");
  }

  private setStatus(status: EngineStatus): void {
    this.status = status;
    for (const listener of this.statusListeners) listener(status);
  }

  getStatus(): EngineStatus {
    return this.status;
  }

  getBackend(): string {
    return "server";
  }

  getError(): string {
    return this.lastError;
  }

  isReady(): boolean {
    return true;
  }

  onProgress(): () => void {
    return () => {};
  }

  onStatus(listener: (status: EngineStatus) => void): () => void {
    this.statusListeners.add(listener);
    listener(this.status);
    return () => this.statusListeners.delete(listener);
  }

  setCustomVoices(): void {
    // Custom voices are a client-side (WebGPU) feature; the host engine uses
    // preset voices only. No-op here.
  }

  // Parses SSE frames out of `text`, emitting each PCM chunk. Shared by the
  // streaming reader and the buffered fallback so both hosts decode audio
  // identically. Returns any trailing partial frame when more text may follow.
  private async consumeFrames(
    text: string,
    sampleRate: number,
    onChunk: StreamChunkHandler,
    flushTail: boolean,
  ): Promise<{
    sampleRate: number;
    total: number;
    failed: boolean;
    rest: string;
  }> {
    let rest = text;
    let total = 0;
    let failed = false;

    for (;;) {
      const sep = rest.indexOf("\n\n");
      let frame: string;
      if (sep !== -1) {
        frame = rest.slice(0, sep);
        rest = rest.slice(sep + 2);
      } else if (flushTail && rest.trim()) {
        frame = rest;
        rest = "";
      } else {
        break;
      }

      const line = frame.trim();
      if (!line.startsWith("data:")) continue;
      const payload = line.slice(5).trim();
      if (!payload) continue;
      let evt: Record<string, unknown>;
      try {
        evt = JSON.parse(payload);
      } catch {
        continue;
      }
      if (evt.type === "tts_chunk" && typeof evt.b64 === "string") {
        if (typeof evt.rate === "number" && evt.rate > 0) sampleRate = evt.rate;
        const pcm = decodePcm16Base64(evt.b64 as string);
        total += pcm.length;
        await onChunk(pcm16ToFloat32(pcm), sampleRate);
      } else if (evt.type === "error") {
        this.fail(`speech backend error: ${String(evt.error ?? "unknown")}`);
        failed = true;
        break;
      }
    }
    return { sampleRate, total, failed, rest };
  }

  async ensureReady(): Promise<void> {
    // Host renders on demand; nothing to load in the browser.
  }

  async synthesize(options: SynthesizeOptions): Promise<SynthesizeResult> {
    const chunks: Float32Array[] = [];
    let total = 0;
    const result = await this.synthesizeStream(options, (samples) => {
      chunks.push(samples);
      total += samples.length;
    });

    const samples = new Float32Array(total);
    let offset = 0;
    for (const chunk of chunks) {
      samples.set(chunk, offset);
      offset += chunk.length;
    }
    return { ...result, samples };
  }

  async synthesizeStream(
    options: SynthesizeOptions,
    onChunk: StreamChunkHandler,
  ): Promise<SynthesizeResult> {
    const text = (options.text || "").trim();
    if (!text)
      return {
        samples: new Float32Array(0),
        sampleRate: 44100,
        durationSec: 0,
      };

    const body: Record<string, unknown> = { text };
    if (options.voiceId) body.voice = options.voiceId;
    if (options.lang) body.lang = options.lang;
    if (
      typeof options.totalSteps === "number" &&
      Number.isFinite(options.totalSteps)
    )
      body.totalSteps = Math.round(options.totalSteps);
    if (typeof options.speed === "number" && Number.isFinite(options.speed))
      body.speed = options.speed;

    let response: Response;
    try {
      response = await fetch(TTS_ENDPOINT, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal: options.signal,
        credentials: "same-origin",
      });
    } catch (error) {
      if (options.signal?.aborted)
        throw new DOMException("Aborted", "AbortError");
      this.fail(
        error instanceof Error
          ? `speech request failed: ${error.message}`
          : "speech request failed",
      );
      return {
        samples: new Float32Array(0),
        sampleRate: 44100,
        durationSec: 0,
      };
    }

    if (!response.ok) {
      const detail = (await response.text().catch(() => "")).trim();
      this.fail(
        `speech backend returned ${response.status}${detail ? `: ${detail}` : ""}`,
      );
      return {
        samples: new Float32Array(0),
        sampleRate: 44100,
        durationSec: 0,
      };
    }
    let sampleRate = 44100;
    let total = 0;
    let serverFailed = false;

    // WKWebView does not expose a readable stream body for responses served
    // through a custom URL scheme, so the desktop app read zero frames and
    // played silence while the identical code streamed fine in a browser.
    // Buffering the whole SSE payload costs incremental playback but is the
    // only shape that works in both hosts.
    if (!response.body || isDesktopHost()) {
      const whole = await response.text().catch(() => "");
      const parsed = await this.consumeFrames(
        whole,
        sampleRate,
        onChunk,
        /* flushTail */ true,
      );
      sampleRate = parsed.sampleRate;
      total = parsed.total;
      if (parsed.failed) serverFailed = true;
      if (!serverFailed && total > 0) this.clearError();
      else if (!serverFailed && total === 0) {
        this.fail("speech backend returned no audio frames");
      }
      return {
        samples: new Float32Array(0),
        sampleRate,
        durationSec: total / sampleRate,
      };
    }

    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffered = "";

    try {
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        buffered += decoder.decode(value, { stream: true });
        // flushTail is false: a partial frame at the end of a network chunk
        // must wait for the rest rather than being parsed as truncated JSON.
        const parsed = await this.consumeFrames(
          buffered,
          sampleRate,
          onChunk,
          /* flushTail */ false,
        );
        buffered = parsed.rest;
        sampleRate = parsed.sampleRate;
        total += parsed.total;
        if (parsed.failed) serverFailed = true;
        if (serverFailed) {
          await reader.cancel();
          break;
        }
      }
    } catch (error) {
      if (options.signal?.aborted)
        throw new DOMException("Aborted", "AbortError");
      this.fail(
        error instanceof Error
          ? `speech stream failed: ${error.message}`
          : "speech stream failed",
      );
    }

    if (!serverFailed && total > 0) this.clearError();

    return {
      samples: new Float32Array(0),
      sampleRate,
      durationSec: total / sampleRate,
    };
  }
}

export const serverEngine = new ServerTtsEngine();
