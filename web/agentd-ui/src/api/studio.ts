import { isAxiosError } from "axios";

import { apiClient, baseURL } from "@/api/clientCore";
import type { Op as StudioOp } from "@/lib/studio/model";
import type {
  StudioDocument,
  StudioProjectDetail,
  StudioProjectSummary,
  StudioStatus,
} from "@/types/studio";

/** A live event from a song's SSE stream. */
export interface StudioServerEvent {
  type: "snapshot" | "op_applied";
  version: number;
  ops?: StudioOp[];
  /** Echoes the writer's origin, so a client can skip its own edit. */
  origin?: string;
  at: string;
}

/** Reports host and configuration capabilities: formats, limits, GPU. */
export async function getStudioStatus(): Promise<StudioStatus> {
  const { data } = await apiClient.get<StudioStatus>("/studio/status");
  return data;
}

/** Lists the caller's projects, newest state first as the server orders them. */
export async function listStudioProjects(): Promise<StudioProjectSummary[]> {
  const { data } = await apiClient.get<{
    projects?: StudioProjectSummary[] | null;
  }>("/studio/projects");
  return data.projects ?? [];
}

/**
 * Creates an empty song. The server owns the id and the initial document, so
 * the only input is the display name.
 */
export async function createStudioProject(
  name: string,
): Promise<StudioProjectSummary> {
  const { data } = await apiClient.post<StudioProjectSummary>(
    "/studio/projects",
    { name },
  );
  return data;
}

export async function getStudioProject(
  id: string,
): Promise<StudioProjectDetail> {
  const { data } = await apiClient.get<StudioProjectDetail>(
    `/studio/projects/${encodeURIComponent(id)}`,
  );
  return data;
}

/**
 * Replaces the stored document. `baseVersion` is the version the caller read;
 * the server rejects the write with 409 if the stored version moved on, which
 * `isStudioVersionConflict` distinguishes from a genuine failure.
 */
export async function replaceStudioProject(
  id: string,
  document: StudioDocument,
  baseVersion: number,
): Promise<StudioProjectSummary> {
  const { data } = await apiClient.put<StudioProjectSummary>(
    `/studio/projects/${encodeURIComponent(id)}`,
    { document, base_version: baseVersion },
  );
  return data;
}

export async function deleteStudioProject(id: string): Promise<void> {
  await apiClient.delete(`/studio/projects/${encodeURIComponent(id)}`);
}

/**
 * True when the rejection is an optimistic-concurrency conflict rather than a
 * transport or server error. Callers reload and re-apply instead of retrying.
 */
export function isStudioVersionConflict(error: unknown): boolean {
  return isAxiosError(error) && error.response?.status === 409;
}

/**
 * True when the project does not exist. A shareable /studio/:projectId URL can
 * outlive its project, so views render that as its own state.
 */
export function isStudioNotFound(error: unknown): boolean {
  return isAxiosError(error) && error.response?.status === 404;
}

/** The result of applying an operation batch. */
export interface StudioApplyResult {
  version: number;
  name: string;
  /** The inverse batch, for the caller's undo stack. */
  inverse: StudioOp[];
  origin?: string;
}

/**
 * Applies an operation batch to a stored song.
 *
 * `baseVersion` is the version the caller last saw. A 409 means another writer
 * moved the document on and the caller must resynchronise; a 422 means the edit
 * was well-formed but inapplicable to this document.
 */
export async function applyStudioOps(
  id: string,
  baseVersion: number,
  ops: StudioOp[],
  origin: string,
): Promise<StudioApplyResult> {
  const { data } = await apiClient.post<StudioApplyResult>(
    `/studio/projects/${encodeURIComponent(id)}/ops`,
    { base_version: baseVersion, ops, origin },
  );
  return data;
}

/** True when the server refused an edit as inapplicable (HTTP 422). */
export function isStudioUnprocessable(error: unknown): boolean {
  return isAxiosError(error) && error.response?.status === 422;
}

/**
 * Opens the server-sent event stream for one song, returning a function that
 * closes it.
 *
 * EventSource rather than fetch streaming: this is a plain authenticated GET,
 * matching the pattern already used for workflow runs.
 */
export function streamStudioEvents(
  id: string,
  onEvent: (event: StudioServerEvent) => void,
  onError?: () => void,
): () => void {
  const source = new EventSource(
    `${baseURL}/studio/projects/${encodeURIComponent(id)}/events`,
    { withCredentials: true },
  );
  source.onmessage = (message) => {
    try {
      onEvent(JSON.parse(message.data) as StudioServerEvent);
    } catch {
      // A malformed frame is not worth tearing the stream down for; the next
      // event or a resync brings the client back into line.
    }
  };
  source.onerror = () => {
    source.close();
    onError?.();
  };
  return () => source.close();
}
