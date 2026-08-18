/**
 * WAV reading and writing.
 *
 * WAV rather than a compressed format for the render path: it is lossless, every
 * tool reads it, and the encoder is small enough to have no dependencies. MP3
 * and AAC arrive in Phase 7 through ffmpeg on the server, where the licensing
 * and the binary size belong.
 */

export type BitDepth = 16 | 24 | 32;

export interface WavData {
  /** One Float32Array per channel, planar. */
  channels: Float32Array[];
  sampleRate: number;
}

export interface EncodeOptions {
  /** 32 means 32-bit float; 16 and 24 are integer PCM. */
  bitDepth?: BitDepth;
}

/**
 * Encodes planar float channels as a WAV file.
 *
 * 32-bit float is the default because it is what the engine produces: writing
 * integers would quantise, and a render meant for further processing should not
 * lose anything on the way out. Integer depths exist because some tools still
 * refuse float WAVs.
 */
export function encodeWav(
  data: WavData,
  options: EncodeOptions = {},
): ArrayBuffer {
  const bitDepth = options.bitDepth ?? 32;
  const channels = data.channels;
  const channelCount = channels.length;
  const frames = channels[0]?.length ?? 0;

  const bytesPerSample = bitDepth / 8;
  const blockAlign = channelCount * bytesPerSample;
  const dataBytes = frames * blockAlign;

  // A float WAV uses format 3 and carries a fact chunk, which is what makes
  // other tools recognise it as float rather than reading it as garbage PCM.
  const isFloat = bitDepth === 32;
  const factBytes = isFloat ? 12 : 0;
  const headerBytes = 44 + factBytes;

  const buffer = new ArrayBuffer(headerBytes + dataBytes);
  const view = new DataView(buffer);
  let offset = 0;

  const writeString = (text: string) => {
    for (let i = 0; i < text.length; i++)
      view.setUint8(offset + i, text.charCodeAt(i));
    offset += text.length;
  };
  const writeUint32 = (value: number) => {
    view.setUint32(offset, value, true);
    offset += 4;
  };
  const writeUint16 = (value: number) => {
    view.setUint16(offset, value, true);
    offset += 2;
  };

  writeString("RIFF");
  writeUint32(headerBytes - 8 + dataBytes);
  writeString("WAVE");

  writeString("fmt ");
  writeUint32(16);
  writeUint16(isFloat ? 3 : 1);
  writeUint16(channelCount);
  writeUint32(data.sampleRate);
  writeUint32(data.sampleRate * blockAlign);
  writeUint16(blockAlign);
  writeUint16(bitDepth);

  if (isFloat) {
    writeString("fact");
    writeUint32(4);
    writeUint32(frames);
  }

  writeString("data");
  writeUint32(dataBytes);

  // Interleaved on the way out: WAV is an interleaved format even though every
  // DSP stage wants planar.
  for (let frame = 0; frame < frames; frame++) {
    for (let channel = 0; channel < channelCount; channel++) {
      const sample = channels[channel][frame] ?? 0;
      writeSample(view, offset, sample, bitDepth);
      offset += bytesPerSample;
    }
  }

  return buffer;
}

function writeSample(
  view: DataView,
  offset: number,
  sample: number,
  bitDepth: BitDepth,
): void {
  if (bitDepth === 32) {
    view.setFloat32(offset, sample, true);
    return;
  }

  // Clamp before quantising: a sample beyond full scale would otherwise wrap to
  // the opposite polarity, turning an over into a click far louder than the
  // signal that caused it.
  const clamped = Math.max(-1, Math.min(1, sample));

  if (bitDepth === 16) {
    // Asymmetric scaling: two's complement has one more negative value than
    // positive, and using 32768 for both would clip the positive peak.
    //
    // Rounded, not truncated. setInt16 would truncate toward zero, which costs
    // a full LSB instead of half and biases every sample toward silence — a DC
    // shift on anything asymmetric, and audible as a raised noise floor on
    // quiet material.
    view.setInt16(
      offset,
      Math.round(clamped < 0 ? clamped * 32768 : clamped * 32767),
      true,
    );
    return;
  }

  const value = Math.round(clamped < 0 ? clamped * 8388608 : clamped * 8388607);
  view.setUint8(offset, value & 0xff);
  view.setUint8(offset + 1, (value >> 8) & 0xff);
  view.setUint8(offset + 2, (value >> 16) & 0xff);
}

/**
 * Decodes a WAV file into planar float channels.
 *
 * Walks the chunk list rather than assuming `fmt ` sits at byte 12, for the same
 * reason the asset prober does: recorders routinely write LIST or bext chunks
 * first, and assuming the layout produces a confidently wrong sample rate.
 */
export function decodeWav(buffer: ArrayBuffer): WavData {
  const view = new DataView(buffer);
  if (readString(view, 0, 4) !== "RIFF" || readString(view, 8, 4) !== "WAVE") {
    throw new Error("not a WAV file");
  }

  let format = 1;
  let channelCount = 0;
  let sampleRate = 0;
  let bitDepth = 0;
  let dataOffset = -1;
  let dataBytes = 0;

  let offset = 12;
  while (offset + 8 <= view.byteLength) {
    const id = readString(view, offset, 4);
    const size = view.getUint32(offset + 4, true);
    const body = offset + 8;

    if (id === "fmt ") {
      format = view.getUint16(body, true);
      channelCount = view.getUint16(body + 2, true);
      sampleRate = view.getUint32(body + 4, true);
      bitDepth = view.getUint16(body + 14, true);
    } else if (id === "data") {
      dataOffset = body;
      dataBytes = size;
      break;
    }

    // Chunks are word-aligned: an odd size is followed by a pad byte.
    offset = body + size + (size % 2);
  }

  if (dataOffset < 0 || channelCount === 0 || bitDepth === 0) {
    throw new Error("WAV file has no readable format or data chunk");
  }

  const bytesPerSample = bitDepth / 8;
  const frames = Math.floor(dataBytes / (channelCount * bytesPerSample));
  const channels = Array.from(
    { length: channelCount },
    () => new Float32Array(frames),
  );

  for (let frame = 0; frame < frames; frame++) {
    for (let channel = 0; channel < channelCount; channel++) {
      const at = dataOffset + (frame * channelCount + channel) * bytesPerSample;
      channels[channel][frame] = readSample(view, at, bitDepth, format);
    }
  }

  return { channels, sampleRate };
}

function readSample(
  view: DataView,
  offset: number,
  bitDepth: number,
  format: number,
): number {
  if (format === 3 && bitDepth === 32) return view.getFloat32(offset, true);
  if (bitDepth === 16) return view.getInt16(offset, true) / 32768;
  if (bitDepth === 24) {
    const value =
      view.getUint8(offset) |
      (view.getUint8(offset + 1) << 8) |
      (view.getUint8(offset + 2) << 16);
    // Sign-extend from 24 bits.
    return (value & 0x800000 ? value - 0x1000000 : value) / 8388608;
  }
  if (bitDepth === 32) return view.getInt32(offset, true) / 2147483648;
  throw new Error(
    `unsupported WAV sample format: ${bitDepth}-bit, format ${format}`,
  );
}

function readString(view: DataView, offset: number, length: number): string {
  let text = "";
  for (let i = 0; i < length; i++)
    text += String.fromCharCode(view.getUint8(offset + i));
  return text;
}
