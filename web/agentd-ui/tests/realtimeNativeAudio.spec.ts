import { describe, expect, it } from "vitest";
import {
  decodeAudioChunk,
  decodeFloat32LEBase64,
  decodePCM16Base64,
  encodeAudioChunk,
  encodeFloat32LEBase64,
  encodePCM16Base64,
} from "@/lib/realtime/nativeAudio";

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
