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
  signal?: AbortSignal,
) {
  const response = await apiClient.request<BrowserStatus>({
    url: chrome ? "/browser/chrome/session" : "/browser/session",
    params: { session_id: chat },
    signal,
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

export async function browserPreview(
  chat: string,
  preview: string,
  signal?: AbortSignal,
) {
  return (
    await apiClient.get<Blob>("/browser/session", {
      params: { session_id: chat, preview },
      responseType: "blob",
      signal,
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
  chrome: boolean;
  managed: boolean;
  managedUnavailable?: boolean;
  sites: string[];
  drafts: boolean;
  preferences: BrowserPreferences;
}
export async function browserSettings(
  data?: BrowserPreferences,
  signal?: AbortSignal,
) {
  const response = await apiClient.request<
    BrowserSettings | { unavailable: true }
  >({
    url: "/browser/settings",
    signal,
    method: data ? "PATCH" : "GET",
    data,
    headers: { "X-Manifold-Browser": "1" },
  });
  return response.status === 204 ? undefined : response.data;
}

export async function checkSafariHealth(signal?: AbortSignal): Promise<string> {
  const { data } = await apiClient.post<{ status: string }>(
    "/browser/safari/health",
    undefined,
    {
      signal,
      headers: { "X-Manifold-Browser": "1" },
    },
  );
  return data.status;
}

export type ChromeConnectionStatus = {
  extensionVersion?: string;
  connected?: boolean;
  pending?: boolean;
  origin?: string;
  invitation?: string;
  issue?: string;
};

export function chromeConnection(
  method: "GET" | "POST" | "DELETE",
  signal: AbortSignal,
) {
  return apiClient.request<ChromeConnectionStatus>({
    method,
    url: "/browser/chrome/connection",
    headers: { "X-Manifold-Browser": "1" },
    signal,
  });
}

export function safariSession(
  chat: string,
  method: "GET" | "POST" | "DELETE",
  data: { project?: string; code: string } | undefined,
  signal: AbortSignal,
) {
  return apiClient.request<{ active: boolean; project: string }>({
    method,
    url: "/browser/safari/session",
    params: { session_id: chat },
    data,
    headers: { "X-Manifold-Browser": "1" },
    signal,
  });
}
