// The desktop webview hands requests to the asset server through a custom URL
// scheme, and WebKit only forwards a request's HTTPBody there. Binary bodies —
// Blob, FormData, ArrayBuffer — travel as a body stream that a custom scheme
// handler never receives, so they reach the backend empty and every recording
// was rejected with "empty audio". Base64 in a JSON body is an ordinary text
// body, the same shape as the JSON API calls that already work.
async function readBlobBytes(blob: Blob): Promise<Uint8Array> {
  if (typeof blob.arrayBuffer === "function") {
    return new Uint8Array(await blob.arrayBuffer());
  }
  // Older WebKit builds expose only FileReader.
  return new Promise<Uint8Array>((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(reader.error ?? new Error("read failed"));
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer));
    reader.readAsArrayBuffer(blob);
  });
}

export async function encodeAudioForUpload(blob: Blob): Promise<string> {
  const bytes = await readBlobBytes(blob);
  // Chunked to avoid blowing the argument limit on String.fromCharCode for
  // longer recordings.
  const chunkSize = 0x8000;
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += chunkSize) {
    binary += String.fromCharCode(
      ...bytes.subarray(offset, offset + chunkSize),
    );
  }
  return btoa(binary);
}

export interface AudioUploadPayload {
  audio: string;
  mimeType: string;
}

export async function audioUploadPayload(
  blob: Blob,
): Promise<AudioUploadPayload> {
  return {
    audio: await encodeAudioForUpload(blob),
    mimeType: blob.type || "audio/wav",
  };
}
