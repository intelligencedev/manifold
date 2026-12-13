import { apiClient } from "./clientCore";

export interface BrowserStatus {
  disconnected?: boolean;
  group?: string;
  origins: string[];
  origin: string;
  project: string;
  last: string;
  preview?: string;
  history?: string[];
  edits?: boolean;
  textOnly?: boolean;
  review?: { id: string; label: string; value: string; action: string };
}
export async function browserSession(
  chat: string,
  method: "GET" | "POST" | "DELETE",
  data?:
    | { origin: string; project: string }
    | { project: string; review: string; accept: boolean },
  chrome = false,
) {
  const response = await apiClient.request<BrowserStatus>({
    url: chrome ? "/browser/chrome/session" : "/browser/session",
    params: { session_id: chat },
    method,
    data,
    headers: { "X-Manifold-Browser": "1" },
  });
  if (response.status === 204) return undefined;
  if (chrome && response.data.disconnected)
    return {
      origins: [],
      project: "",
      origin: "",
      last: "",
      disconnected: true,
    } satisfies BrowserStatus;
  return response.data;
}

export async function browserPreview(chat: string, preview: string) {
  return (
    await apiClient.get<Blob>("/browser/session", {
      params: { session_id: chat, preview },
      responseType: "blob",
      headers: { "X-Manifold-Browser": "1" },
    })
  ).data;
}

export interface BrowserPreferences {
  revision: number;
  paused: boolean;
  textOnly: boolean;
  noEdits: boolean;
}
export interface BrowserSettings {
  sites: string[];
  drafts: boolean;
  preferences: BrowserPreferences;
}
export async function browserSettings(data?: BrowserPreferences) {
  const response = await apiClient.request<BrowserSettings>({
    url: "/browser/settings",
    method: data ? "PATCH" : "GET",
    data,
    headers: { "X-Manifold-Browser": "1" },
  });
  return response.status === 204 ? undefined : response.data;
}

export async function checkSafariHealth(): Promise<string> {
  const { data } = await apiClient.post<{ status: string }>(
    "/browser/safari/health",
    undefined,
    {
      headers: { "X-Manifold-Browser": "1" },
    },
  );
  return data.status;
}
