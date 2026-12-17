import { describe, expect, it } from "vitest";
import { readEventStream } from "@/api/chatFrames";
import { readFrames } from "@/api/eventFrames";
import type { ChatStreamEvent } from "@/api/chatEvents";

const encoder = new TextEncoder();

function streamOf(chunks: Uint8Array[]) {
  return new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(chunk);
      controller.close();
    },
  });
}

function splitAt(bytes: Uint8Array, ...cuts: number[]) {
  const parts: Uint8Array[] = [];
  let start = 0;
  for (const cut of [...cuts, bytes.length]) {
    parts.push(bytes.subarray(start, cut));
    start = cut;
  }
  return parts;
}

async function read(chunks: Uint8Array[]) {
  const events: ChatStreamEvent[] = [];
  await readEventStream(
    streamOf(chunks).getReader(),
    new TextDecoder(),
    (event) => events.push(event),
  );
  return events;
}

describe("chat frame decoding", () => {
  it("joins a code point split across chunks", async () => {
    const bytes = encoder.encode('data: {"type":"delta","data":"🌊東"}\n\n');
    const emoji = bytes.indexOf(0xf0);
    // Cut inside the 4-byte emoji and inside the 3-byte CJK character.
    const events = await read(splitAt(bytes, emoji + 1, emoji + 3, emoji + 5));
    expect(events).toEqual([{ type: "delta", data: "🌊東" }]);
  });

  it("assembles a frame from partial lines in any chunking", async () => {
    const text =
      'data: {"type":"delta",\ndata: "data":"a"}\n\n' +
      'data: {"type":"final","data":"a"}\n\n';
    const bytes = encoder.encode(text);
    for (let cut = 1; cut < bytes.length; cut += 7) {
      const events = await read(splitAt(bytes, cut));
      expect(events.map((event) => event.type)).toEqual(["delta", "final"]);
    }
  });

  it("skips empty frames, comments and blank data", async () => {
    const events = await read([
      encoder.encode(
        "\n\n: keepalive\n\ndata:\n\ndata:   \n\nevent: ping\n\n" +
          'data: {"type":"delta","data":"x"}\n\n',
      ),
    ]);
    expect(events).toEqual([{ type: "delta", data: "x" }]);
  });

  it("drops malformed payloads and keeps reading", async () => {
    const events = await read([
      encoder.encode(
        "data: {not json\n\n" +
          'data: ["delta"]\n\n' +
          'data: {"type":"delta","data":7}\n\n' +
          'data: {"type":"final","data":"ok"}\n\n',
      ),
    ]);
    expect(events).toEqual([{ type: "final", data: "ok" }]);
  });

  it("delivers an unterminated last frame when the stream ends", async () => {
    const events = await read([
      encoder.encode('data: {"type":"final","data":"tail"}'),
    ]);
    expect(events).toEqual([{ type: "final", data: "tail" }]);
  });

  it("delivers nothing for an empty stream", async () => {
    expect(await read([])).toEqual([]);
  });

  it("accepts CR, LF and CRLF frame endings split between chunks", async () => {
    const events = await read([
      encoder.encode('data: {"type":"delta","data":"a"}\r'),
      encoder.encode('\r\ndata: {"type":"delta","data":"b"}\r\n'),
      encoder.encode('\r\ndata: {"type":"delta","data":"c"}\n\n'),
    ]);
    expect(events.map((event) => (event as { data: string }).data)).toEqual([
      "a",
      "b",
      "c",
    ]);
  });

  it("rejects a malformed frame in strict mode", async () => {
    await expect(
      readFrames(
        streamOf([encoder.encode("data: nope\n\n")]).getReader(),
        new TextDecoder(),
        () => {},
        true,
      ),
    ).rejects.toThrow("Malformed stream event");
  });
});
