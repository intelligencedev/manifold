import { apiClient } from "./clientCore";
export type RunOrigin = "chat" | "schedule" | "flow" | "experiment" | "agent";

/** What the backend knows about one run, whatever started it. */
export interface Run {
  id: string;
  origin: RunOrigin;
  title: string;
  state: "queued" | "running" | "waiting" | "done" | "failed" | "stopped";
  /** Its answer, its error, its question, or what it is doing now. */
  detail?: string;
  startedAt: string;
  endedAt?: string;
  sessionId?: string;
  scheduleId?: string;
  flowId?: string;
  experimentId?: string;
  projectId?: string;
  request?: RunRequest;
  trace: RunTrace;
}

export interface RunRequest {
  id: string;
  agent?: string;
  question: string;
  reason?: string;
  choices?: { id: string; label: string; description?: string }[];
  multiple?: boolean;
}

export interface RunTrace {
  lanes: string[];
  spans: RunSpan[];
  /** Seconds. */
  length: number;
}

export interface RunSpan {
  lane: number;
  start: number;
  end: number;
  wait?: boolean;
  from?: number;
  to?: number;
  model?: string;
  asked?: string;
  error?: string;
  steps?: RunStep[];
}

export interface RunStep {
  tool: string;
  title?: string;
  args?: string;
  at: number;
  seconds: number;
  failed?: boolean;
}

export interface RunFilter {
  state?: Run["state"];
  origin?: RunOrigin;
  session?: string;
  schedule?: string;
  limit?: number;
}

export interface RunPage {
  runs: Run[];
  hasMore: boolean;
}

export async function listRuns(params: RunFilter = {}): Promise<RunPage> {
  const { data } = await apiClient.get<Partial<RunPage>>("/runs/index", {
    params,
  });
  return { runs: data.runs ?? [], hasMore: Boolean(data.hasMore) };
}

export async function getRun(id: string): Promise<Run> {
  const { data } = await apiClient.get<Run>(
    `/runs/index/${encodeURIComponent(id)}`,
  );
  return data;
}

/** What one tool call did to one file of a project. */
export interface FileChange {
  path: string;
  did: "added" | "wrote" | "changed" | "moved" | "deleted";
  agent?: string;
  runId: string;
  run: string;
  at: string;
  edits?: FileEdit[];
  /** The edits are enough to put the file back. */
  undo?: boolean;
}

export interface FileEdit {
  before: string;
  after: string;
}

export async function listFileChanges(project: string): Promise<FileChange[]> {
  const { data } = await apiClient.get<{ changes?: FileChange[] }>(
    "/runs/changes",
    { params: { project } },
  );
  return data.changes ?? [];
}
