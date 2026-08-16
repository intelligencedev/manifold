import { isAxiosError } from "axios";

import { apiClient } from "@/api/clientCore";
import type {
  StudioDocument,
  StudioProjectDetail,
  StudioProjectSummary,
  StudioStatus,
} from "@/types/studio";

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
