import { describe, expect, it } from "vitest";
import { audioUploadPayload, encodeAudioForUpload } from "@/lib/audioUpload";

function bytesToBlob(bytes: Uint8Array<ArrayBuffer>, type = "audio/wav") {
  return new Blob([bytes], { type });
}

describe("audioUpload", () => {
  it("round-trips binary audio through base64", async () => {
    const bytes = new Uint8Array([
      0x52, 0x49, 0x46, 0x46, 0x00, 0xff, 0xfe, 0x7f,
    ]);
    const encoded = await encodeAudioForUpload(bytesToBlob(bytes));

    const decoded = Uint8Array.from(atob(encoded), (c) => c.charCodeAt(0));
    expect(Array.from(decoded)).toEqual(Array.from(bytes));
  });

  // String.fromCharCode is applied in chunks; a recording longer than one chunk
  // must not lose or reorder bytes at the seams.
  it("encodes payloads larger than one chunk without corruption", async () => {
    const size = 0x8000 * 2 + 1234;
    const bytes = new Uint8Array(size);
    for (let i = 0; i < size; i++) bytes[i] = i % 256;

    const encoded = await encodeAudioForUpload(bytesToBlob(bytes));
    const decoded = Uint8Array.from(atob(encoded), (c) => c.charCodeAt(0));

    expect(decoded.length).toBe(size);
    expect(Array.from(decoded.slice(0, 8))).toEqual(
      Array.from(bytes.slice(0, 8)),
    );
    expect(Array.from(decoded.slice(-8))).toEqual(Array.from(bytes.slice(-8)));
    expect(decoded.every((value, index) => value === bytes[index])).toBe(true);
  });

  it("carries the blob mime type, defaulting to wav", async () => {
    const bytes = new Uint8Array([1, 2, 3]);
    expect(
      (await audioUploadPayload(bytesToBlob(bytes, "audio/webm"))).mimeType,
    ).toBe("audio/webm");
    expect((await audioUploadPayload(bytesToBlob(bytes, ""))).mimeType).toBe(
      "audio/wav",
    );
  });
});
