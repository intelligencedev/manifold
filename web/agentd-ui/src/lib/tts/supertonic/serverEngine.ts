// The host sends mono PCM16 through the authenticated desktop stream.
import { fetchDesktopStream } from "@/api/desktopStream";
import { readFrames } from "@/api/eventFrames";
import { isDesktop } from "@/lib/native";
import type {
  EngineStatus,
  SynthesizeOptions,
  SynthesizeResult,
} from "./constants";

const TTS_ENDPOINT = "/tts";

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

  onStatus(listener: (status: EngineStatus) => void): () => void {
    this.statusListeners.add(listener);
    listener(this.status);
    return () => this.statusListeners.delete(listener);
  }

  async synthesize(options: SynthesizeOptions): Promise<SynthesizeResult> {
    const chunks: Float32Array[] = [];
    let total = 0;
    const result = await this.synthesizeStream(options, (samples) => {
      chunks.push(samples);
      total += samples.length;
    });

    if (!result.durationSec) return result;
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
      response = await fetchDesktopStream(TTS_ENDPOINT, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal: options.signal,
        credentials: "same-origin",
      });
    } catch {
      if (options.signal?.aborted)
        throw new DOMException("Aborted", "AbortError");
      this.fail("Speech request failed. Check the speech settings.");
      return emptyAudio();
    }
    if (!response.ok) {
      await response.body?.cancel().catch(() => undefined);
      this.fail(
        `Speech request failed (${response.status}). Check the engine, voice and credential.`,
      );
      return emptyAudio();
    }
    let rate = 0;
    let total = 0;
    let seq = 0;
    let done = false;
    try {
      // WebView2 streams directly over loopback. The macOS custom scheme may
      // provide only text, which goes through the same bounded frame decoder.
      const source =
        response.body && (!isDesktop() || response.type === "cors")
          ? response.body
          : new Response(await response.text()).body;
      if (!source) throw new Error();
      const reader = source.getReader();
      const cancel = () => {
        void reader.cancel().catch(() => undefined);
      };
      options.signal?.addEventListener("abort", cancel, { once: true });
      try {
        options.signal?.throwIfAborted();
        await readFrames(
          reader,
          new TextDecoder(),
          async (value) => {
            options.signal?.throwIfAborted();
            if (done || !value || typeof value !== "object") throw new Error();
            const event = value as Record<string, unknown>;
            if (event.type === "done") {
              if (total > 0 && event.rate !== rate) throw new Error();
              done = true;
              return;
            }
            if (
              event.type !== "tts_chunk" ||
              typeof event.b64 !== "string" ||
              event.b64.length > 65536 ||
              typeof event.rate !== "number" ||
              !Number.isInteger(event.rate) ||
              event.rate < 8000 ||
              event.rate > 192000 ||
              (rate && rate !== event.rate) ||
              (event.seq !== undefined && event.seq !== seq)
            )
              throw new Error();
            const pcm = decodePcm16Base64(event.b64);
            if (
              !pcm.length ||
              (event.bytes !== undefined && event.bytes !== pcm.byteLength)
            )
              throw new Error();
            rate = event.rate;
            seq++;
            total += pcm.length;
            await onChunk(pcm16ToFloat32(pcm), rate);
          },
          true,
        );
      } finally {
        options.signal?.removeEventListener("abort", cancel);
      }
      options.signal?.throwIfAborted();
      if (!done) throw new Error();
    } catch {
      if (options.signal?.aborted)
        throw new DOMException("Aborted", "AbortError");
      this.fail("Speech playback failed. Check the engine and voice.");
      return emptyAudio();
    }
    if (!total) {
      this.fail("Speech backend returned no audio frames");
      return emptyAudio();
    }
    this.clearError();
    return {
      samples: new Float32Array(0),
      sampleRate: rate,
      durationSec: total / rate,
    };
  }
}

function emptyAudio(): SynthesizeResult {
  return { samples: new Float32Array(0), sampleRate: 44100, durationSec: 0 };
}
export const serverEngine = new ServerTtsEngine();
