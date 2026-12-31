import { CameraPermissions, isDesktop } from "@/lib/native";
import { resampleLinear } from "@/lib/realtime/audio";

export type NativeAudioEncoding = "f32le" | "pcm16";

function bytesToBase64(bytes: Uint8Array): string {
  let binary = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(binary);
}

function base64ToBytes(b64: string): Uint8Array {
  const binary = atob(b64);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes;
}

export function encodeFloat32LEBase64(samples: Float32Array): string {
  const buffer = new ArrayBuffer(samples.length * 4);
  const view = new DataView(buffer);
  for (let i = 0; i < samples.length; i += 1) {
    const clamped = Math.max(-1, Math.min(1, samples[i] || 0));
    view.setFloat32(i * 4, clamped, true);
  }
  return bytesToBase64(new Uint8Array(buffer));
}

export function decodeFloat32LEBase64(b64: string): Float32Array {
  const bytes = base64ToBytes(b64);
  const count = Math.floor(bytes.byteLength / 4);
  const view = new DataView(bytes.buffer, bytes.byteOffset, count * 4);
  const out = new Float32Array(count);
  for (let i = 0; i < count; i += 1) {
    out[i] = view.getFloat32(i * 4, true);
  }
  return out;
}

export function encodePCM16Base64(samples: Float32Array): string {
  const buffer = new ArrayBuffer(samples.length * 2);
  const view = new DataView(buffer);
  for (let i = 0; i < samples.length; i += 1) {
    const clamped = Math.max(-1, Math.min(1, samples[i] || 0));
    const value = clamped < 0 ? Math.round(clamped * 32768) : Math.round(clamped * 32767);
    view.setInt16(i * 2, value, true);
  }
  return bytesToBase64(new Uint8Array(buffer));
}

export function decodePCM16Base64(b64: string): Float32Array {
  const bytes = base64ToBytes(b64);
  const count = Math.floor(bytes.byteLength / 2);
  const view = new DataView(bytes.buffer, bytes.byteOffset, count * 2);
  const out = new Float32Array(count);
  for (let i = 0; i < count; i += 1) {
    out[i] = view.getInt16(i * 2, true) / 32768;
  }
  return out;
}

export function encodeAudioChunk(
  samples: Float32Array,
  encoding: NativeAudioEncoding,
): string {
  return encoding === "pcm16"
    ? encodePCM16Base64(samples)
    : encodeFloat32LEBase64(samples);
}

export function decodeAudioChunk(
  b64: string,
  encoding: NativeAudioEncoding,
): Float32Array {
  return encoding === "pcm16"
    ? decodePCM16Base64(b64)
    : decodeFloat32LEBase64(b64);
}

export interface NativePlaybackCallbacks {
  onStateChange?: (speaking: boolean, level: number) => void;
}

export class NativeAudioPlayer {
  private context: AudioContext | null = null;
  private workletNode: AudioWorkletNode | null = null;
  private fallbackNextTime = 0;
  private fallbackSources = new Set<AudioBufferSourceNode>();
  private callbacks: NativePlaybackCallbacks;

  constructor(callbacks: NativePlaybackCallbacks = {}) {
    this.callbacks = callbacks;
  }

  async init(context: AudioContext): Promise<void> {
    this.context = context;
    this.fallbackNextTime = context.currentTime;
    if (context.audioWorklet && typeof AudioWorkletNode !== "undefined") {
      try {
        await context.audioWorklet.addModule("/realtime-playback-worklet.js");
        const node = new AudioWorkletNode(context, "manifold-realtime-playback", {
          numberOfInputs: 0,
          numberOfOutputs: 1,
          outputChannelCount: [1],
        });
        node.port.onmessage = (event: MessageEvent<unknown>) => {
          const data = event.data as
            | { type?: string; speaking?: boolean; level?: number }
            | undefined;
          if (data?.type === "status") {
            this.callbacks.onStateChange?.(
              Boolean(data.speaking),
              typeof data.level === "number" ? data.level : 0,
            );
          }
        };
        node.connect(context.destination);
        this.workletNode = node;
      } catch (err) {
        console.warn("Realtime playback worklet unavailable; using buffer queue fallback", err);
        this.workletNode = null;
      }
    }
  }

  push(b64: string, encoding: NativeAudioEncoding, sourceSampleRate: number): void {
    if (!this.context || !b64) return;
    const decoded = decodeAudioChunk(b64, encoding);
    if (!decoded.length) return;

    const targetRate = this.context.sampleRate || 48_000;
    const resampled = resampleLinear(decoded, sourceSampleRate || 24_000, targetRate);

    if (this.workletNode) {
      const copy = new Float32Array(resampled);
      this.workletNode.port.postMessage(
        { type: "chunk", samples: copy },
        [copy.buffer],
      );
      return;
    }

    // Fallback scheduled buffer playback.
    const buffer = this.context.createBuffer(1, resampled.length, targetRate);
    buffer.copyToChannel(new Float32Array(resampled), 0);
    const source = this.context.createBufferSource();
    source.buffer = buffer;
    source.connect(this.context.destination);
    const now = this.context.currentTime;
    const startAt = Math.max(now, this.fallbackNextTime);
    this.fallbackNextTime = startAt + buffer.duration;
    this.fallbackSources.add(source);
    this.callbacks.onStateChange?.(true, 0.45);
    source.onended = () => {
      this.fallbackSources.delete(source);
      if (this.fallbackSources.size === 0) {
        this.callbacks.onStateChange?.(false, 0);
      }
    };
    source.start(startAt);
  }

  flush(): void {
    if (this.workletNode) {
      this.workletNode.port.postMessage({ type: "flush" });
    }
    for (const source of this.fallbackSources) {
      try {
        source.stop();
      } catch {
        // ignore
      }
    }
    this.fallbackSources.clear();
    if (this.context) {
      this.fallbackNextTime = this.context.currentTime;
    }
    this.callbacks.onStateChange?.(false, 0);
  }

  close(): void {
    this.flush();
    if (this.workletNode) {
      try {
        this.workletNode.disconnect();
      } catch {
        // ignore
      }
      this.workletNode = null;
    }
    this.context = null;
  }
}

export class CameraFrameSampler {
  private stream: MediaStream | null = null;
  private video: HTMLVideoElement | null = null;
  private canvas: HTMLCanvasElement | null = null;

  async start(): Promise<MediaStream> {
    if (this.stream) return this.stream;
    if (isDesktop() && !(await CameraPermissions.RequestAccess())) {
      throw new DOMException("Camera access was denied.", "NotAllowedError");
    }
    if (!navigator.mediaDevices?.getUserMedia) {
      throw new Error("Camera capture is unavailable in this environment.");
    }
    let stream: MediaStream;
    try {
      // Avoid max frameRate constraints: macOS WKWebView / AVFoundation rejects
      // sub-24fps max frameRate on built-in cameras with OverconstrainedError.
      stream = await navigator.mediaDevices.getUserMedia({
        video: { width: { ideal: 640 }, height: { ideal: 480 } },
        audio: false,
      });
    } catch (err) {
      const rec = err && typeof err === "object" ? (err as { name?: unknown; message?: unknown }) : null;
      const name = typeof rec?.name === "string" ? rec.name : "";
      const msg = typeof rec?.message === "string" ? rec.message.toLowerCase() : "";
      if (
        name === "OverconstrainedError" ||
        name === "ConstraintNotSatisfiedError" ||
        msg.includes("constraint")
      ) {
        stream = await navigator.mediaDevices.getUserMedia({
          video: true,
          audio: false,
        });
      } else {
        throw err;
      }
    }
    this.stream = stream;
    const video = document.createElement("video");
    video.muted = true;
    video.playsInline = true;
    video.srcObject = stream;
    await video.play().catch(() => undefined);
    if (video.readyState < 2 || !video.videoWidth || !video.videoHeight) {
      await new Promise<void>((resolve) => {
        let settled = false;
        const finish = () => {
          if (settled) return;
          settled = true;
          video.removeEventListener("loadeddata", finish);
          video.removeEventListener("loadedmetadata", finish);
          clearTimeout(timer);
          resolve();
        };
        const timer = setTimeout(finish, 1500);
        video.addEventListener("loadeddata", finish, { once: true });
        video.addEventListener("loadedmetadata", finish, { once: true });
      });
    }
    this.video = video;
    this.canvas = document.createElement("canvas");
    return stream;
  }

  captureJPEG(maxDim = 640, quality = 0.7): { base64: string; mime: string } | null {
    if (!this.video || !this.canvas) return null;
    const vw = this.video.videoWidth;
    const vh = this.video.videoHeight;
    if (!vw || !vh) return null;

    const scale = Math.min(1, maxDim / Math.max(vw, vh));
    const width = Math.max(1, Math.round(vw * scale));
    const height = Math.max(1, Math.round(vh * scale));
    this.canvas.width = width;
    this.canvas.height = height;
    const ctx = this.canvas.getContext("2d");
    if (!ctx) return null;
    ctx.drawImage(this.video, 0, 0, width, height);
    const dataUrl = this.canvas.toDataURL("image/jpeg", quality);
    const prefix = "data:image/jpeg;base64,";
    if (!dataUrl.startsWith(prefix)) return null;
    return { base64: dataUrl.slice(prefix.length), mime: "image/jpeg" };
  }

  stop(): void {
    if (this.stream) {
      for (const track of this.stream.getTracks()) track.stop();
      this.stream = null;
    }
    if (this.video) {
      this.video.srcObject = null;
      this.video = null;
    }
    this.canvas = null;
  }
}
