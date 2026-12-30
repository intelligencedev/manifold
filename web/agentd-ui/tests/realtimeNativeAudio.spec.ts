import { afterEach, describe, expect, it, vi } from "vitest";
import {
  CameraFrameSampler,
  decodeAudioChunk,
  decodeFloat32LEBase64,
  decodePCM16Base64,
  encodeAudioChunk,
  encodeFloat32LEBase64,
  encodePCM16Base64,
} from "@/lib/realtime/nativeAudio";
import { CameraPermissions, resetNative } from "./support/native";

describe("nativeAudio codecs", () => {
  it("round-trips little-endian float32 PCM samples", () => {
    const input = new Float32Array([-1, -0.5, 0, 0.25, 0.75, 1]);
    const b64 = encodeFloat32LEBase64(input);
    const decoded = decodeFloat32LEBase64(b64);

    expect(decoded.length).toBe(input.length);
    for (let i = 0; i < input.length; i += 1) {
      expect(decoded[i]).toBeCloseTo(input[i], 5);
    }
  });

  it("clamps out-of-range samples when encoding float32 and pcm16", () => {
    const input = new Float32Array([-2.5, 2.5]);
    const f32 = decodeFloat32LEBase64(encodeFloat32LEBase64(input));
    expect(f32[0]).toBeCloseTo(-1, 5);
    expect(f32[1]).toBeCloseTo(1, 5);

    const pcm = decodePCM16Base64(encodePCM16Base64(input));
    expect(pcm[0]).toBeCloseTo(-1, 3);
    expect(pcm[1]).toBeCloseTo(1, 3);
  });

  it("dispatches by encoding name", () => {
    const input = new Float32Array([0.1, -0.2, 0.5]);
    const b64 = encodeAudioChunk(input, "pcm16");
    const out = decodeAudioChunk(b64, "pcm16");
    expect(out.length).toBe(3);
    expect(out[2]).toBeCloseTo(0.5, 3);
  });
});

describe("CameraFrameSampler", () => {
  const originalMediaDevices = navigator.mediaDevices;

  afterEach(() => {
    resetNative("web");
    Object.defineProperty(navigator, "mediaDevices", {
      value: originalMediaDevices,
      configurable: true,
    });
    vi.restoreAllMocks();
  });

  function stubVideoElement() {
    const originalCreate = document.createElement.bind(document);
    vi.spyOn(document, "createElement").mockImplementation(((tag: string) => {
      const el = originalCreate(tag);
      if (tag === "video") {
        Object.defineProperty(el, "play", { value: vi.fn().mockResolvedValue(undefined) });
        Object.defineProperty(el, "readyState", { value: 2, configurable: true });
        Object.defineProperty(el, "videoWidth", { value: 640, configurable: true });
        Object.defineProperty(el, "videoHeight", { value: 480, configurable: true });
      }
      return el;
    }) as typeof document.createElement);
  }

  it("avoids restrictive frameRate constraints and falls back on OverconstrainedError", async () => {
    stubVideoElement();
    const fakeStream = { getTracks: () => [{ stop: vi.fn() }] } as unknown as MediaStream;
    const getUserMedia = vi
      .fn()
      .mockRejectedValueOnce(new DOMException("Invalid constraint", "OverconstrainedError"))
      .mockResolvedValueOnce(fakeStream);
    Object.defineProperty(navigator, "mediaDevices", {
      value: { getUserMedia },
      configurable: true,
    });

    const sampler = new CameraFrameSampler();
    const stream = await sampler.start();
    expect(stream).toBe(fakeStream);
    expect(getUserMedia).toHaveBeenCalledTimes(2);
    expect(getUserMedia).toHaveBeenNthCalledWith(1, {
      video: { width: { ideal: 640 }, height: { ideal: 480 } },
      audio: false,
    });
    expect(getUserMedia).toHaveBeenNthCalledWith(2, {
      video: true,
      audio: false,
    });
    sampler.stop();
  });

  it("preflights native CameraPermissions on desktop", async () => {
    resetNative("desktop");
    CameraPermissions.RequestAccess.mockResolvedValueOnce(false);
    const getUserMedia = vi.fn();
    Object.defineProperty(navigator, "mediaDevices", {
      value: { getUserMedia },
      configurable: true,
    });

    const sampler = new CameraFrameSampler();
    await expect(sampler.start()).rejects.toThrow("Camera access was denied.");
    expect(CameraPermissions.RequestAccess).toHaveBeenCalledTimes(1);
    expect(getUserMedia).not.toHaveBeenCalled();
  });
});
