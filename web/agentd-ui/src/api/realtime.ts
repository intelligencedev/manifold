import { apiClient } from "@/api/clientCore";
import { audioUploadPayload } from "@/lib/audioUpload";

export async function transcribeRealtimeAudio(
  audio: Blob,
  signal?: AbortSignal,
): Promise<string> {
  // Base64 JSON rather than a Blob or FormData: the desktop webview drops
  // binary request bodies, so /stt received nothing. See audioUpload.ts.
  const { data } = await apiClient.post<{ text?: string }>(
    "/stt",
    await audioUploadPayload(audio),
    {
      // /stt is intentionally outside the /api namespace, but still uses the
      // application's shared authenticated Axios client.
      baseURL: "",
      timeout: 120_000,
      signal,
    },
  );
  return String(data?.text || "").trim();
}
