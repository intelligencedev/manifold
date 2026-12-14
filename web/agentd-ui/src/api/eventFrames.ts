// Media can be inline. Limit a single unterminated frame independently of
// the duration of the stream. Decode split code points only after assembly.
const frameLimit = 32 * 1024 * 1024;
export function frameData(raw: string): unknown {
  const data = raw
    .split(/\r\n|\r|\n/)
    .filter((line) => line.startsWith("data:"))
    .map((line) => line.slice(5).replace(/^ /, ""))
    .join("\n");
  if (!data.trim()) return null;
  try {
    return JSON.parse(data);
  } catch {
    // Parser errors can contain fragments of prompts or binary content.
    return null;
  }
}

export async function readFrames(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  decoder: TextDecoder,
  onEvent: (value: unknown) => void | Promise<void>,
  strict = false,
) {
  let bytes = new Uint8Array(4096);
  let used = 0;
  let prevCR = false;
  let empty = true;
  function flush() {
    if (!used) return;
    const payload = frameData(decoder.decode(bytes.subarray(0, used)));
    used = 0;
    if (payload) return onEvent(payload);
    if (strict) throw new Error("Malformed stream event");
  }
  function append(byte: number) {
    if (used === frameLimit)
      throw new RangeError("Stream event exceeds the frame size limit");
    if (used === bytes.length) {
      const bigger = new Uint8Array(bytes.length * 2);
      bigger.set(bytes);
      bytes = bigger;
    }
    bytes[used++] = byte;
  }
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      for (const byte of value) {
        if (prevCR && byte === 10) {
          prevCR = false;
          continue;
        }
        prevCR = byte === 13;
        if (prevCR || byte === 10) {
          if (empty) await flush();
          else append(10);
          empty = true;
        } else {
          empty = false;
          append(byte);
        }
      }
    }
    await flush();
  } catch (error) {
    void reader.cancel().catch(() => undefined);
    throw error;
  } finally {
    reader.releaseLock();
  }
}
