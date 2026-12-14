import { apiClient } from "./client";

export type PulseRunStatus =
  | "queued"
  | "running"
  | "waiting"
  | "completed"
  | "failed"
  | "cancelled";

export type PulseScheduleType = "interval" | "daily_time" | "once_at";

/** A scheduled agent run. */
export interface PulseTask {
  id: string;
  routeTarget?: string;
  title: string;
  prompt: string;
  scheduleType: PulseScheduleType;
  scheduleLabel: string;
  intervalSeconds: number;
  intervalHuman: string;
  specificTime?: string;
  specificAt?: string;
  enabled: boolean;
  due: boolean;
  lastRunAt?: string;
  lastRunHuman?: string;
  nextRunAt?: string;
  nextRunHuman?: string;
  lastResultSummary?: string;
  activeRunId?: string;
  activeRunStatus?: PulseRunStatus;
  activeRunQueuedAt?: string;
  lastRunId?: string;
  lastRunStatus?: PulseRunStatus;
  reviewRunId?: string;
  createdAt: string;
  updatedAt: string;
}

export interface PulseTaskUpsertInput {
  routeTarget?: string;
  title: string;
  prompt: string;
  scheduleType?: PulseScheduleType;
  intervalSeconds?: number;
  specificTime?: string;
  specificAt?: string;
  enabled?: boolean;
}

export interface PulseTaskPatchInput {
  routeTarget?: string;
  title?: string;
  prompt?: string;
  scheduleType?: PulseScheduleType;
  intervalSeconds?: number;
  specificTime?: string;
  specificAt?: string;
  enabled?: boolean;
}

export async function listPulseTasks(): Promise<PulseTask[]> {
  const { data } = await apiClient.get<{ tasks: PulseTask[] }>("/pulse/tasks");
  return data.tasks ?? [];
}

export async function createPulseTask(
  payload: PulseTaskUpsertInput,
): Promise<PulseTask> {
  const { data } = await apiClient.post<PulseTask>("/pulse/tasks", payload);
  return data;
}

export async function updatePulseTask(
  taskId: string,
  payload: PulseTaskPatchInput,
): Promise<PulseTask> {
  const { data } = await apiClient.patch<PulseTask>(
    `/pulse/tasks/${encodeURIComponent(taskId)}`,
    payload,
  );
  return data;
}

export async function runPulseTaskNow(
  taskId: string,
  reviewedRun?: string,
): Promise<PulseTask> {
  const { data } = await apiClient.post<PulseTask>(
    `/pulse/tasks/${encodeURIComponent(taskId)}/run-now`,
    undefined,
    reviewedRun
      ? { headers: { "X-Pulse-Reviewed-Run": reviewedRun } }
      : undefined,
  );
  return data;
}

export async function setPulseTaskEnabled(
  taskId: string,
  enabled: boolean,
): Promise<PulseTask> {
  const action = enabled ? "enable" : "disable";
  const { data } = await apiClient.post<PulseTask>(
    `/pulse/tasks/${encodeURIComponent(taskId)}/${action}`,
  );
  return data;
}

export async function deletePulseTask(taskId: string): Promise<void> {
  await apiClient.delete(`/pulse/tasks/${encodeURIComponent(taskId)}`);
}
