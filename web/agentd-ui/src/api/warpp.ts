import { isAxiosError } from "axios";
import { apiClient, baseURL } from "./clientCore";
import type {
  WarppCanvas,
  WarppCatalog,
  WarppDiagnostic,
  WarppDocument,
  WarppGetResponse,
  WarppRunEvent,
  WarppWorkflowSummary,
} from "@/types/warpp";

const warppBase = `${baseURL.replace(/\/$/, "")}/warpp`;

export class WarppValidationError extends Error {
  diagnostics: WarppDiagnostic[];
  constructor(diagnostics: WarppDiagnostic[]) {
    super("workflow validation failed");
    this.name = "WarppValidationError";
    this.diagnostics = diagnostics;
  }
}

const workflowPath = (id: string) =>
  "/warpp/workflows/" + encodeURIComponent(id);
export async function fetchCatalog(): Promise<WarppCatalog> {
  return (await apiClient.get<WarppCatalog>("/warpp/catalog")).data;
}
export async function listWorkflows() {
  return (
    await apiClient.get<{ workflows: WarppWorkflowSummary[] }>(
      "/warpp/workflows",
    )
  ).data;
}
export async function getWorkflow(id: string): Promise<WarppGetResponse> {
  return (await apiClient.get<WarppGetResponse>(workflowPath(id))).data;
}
export async function saveWorkflow(
  id: string,
  payload: { document: WarppDocument; canvas: WarppCanvas },
): Promise<WarppGetResponse> {
  try {
    return (await apiClient.put<WarppGetResponse>(workflowPath(id), payload))
      .data;
  } catch (error) {
    if (
      isAxiosError<{ diagnostics?: WarppDiagnostic[] }>(error) &&
      error.response?.status === 400 &&
      Array.isArray(error.response.data?.diagnostics)
    )
      throw new WarppValidationError(error.response.data.diagnostics);
    throw error;
  }
}
export async function deleteWorkflow(id: string): Promise<void> {
  await apiClient.delete(workflowPath(id));
}
export async function validateWorkflow(document: WarppDocument) {
  return (
    await apiClient.post<{ valid: boolean; diagnostics?: WarppDiagnostic[] }>(
      "/warpp/validate",
      { document },
    )
  ).data;
}
export async function startRun(
  workflowId: string,
  input: Record<string, unknown>,
) {
  return (
    await apiClient.post<{ run_id: string; status: string }>("/warpp/runs", {
      workflow_id: workflowId,
      input,
    })
  ).data;
}
const TERMINAL = new Set(["run_completed", "run_failed", "run_cancelled"]);

// streamRunEvents subscribes to a run's SSE stream and returns a cancel fn.
export function streamRunEvents(
  runId: string,
  onEvent: (ev: WarppRunEvent) => void,
  onDone: () => void,
): () => void {
  const url = `${warppBase}/runs/${encodeURIComponent(runId)}/events`;
  const source = new EventSource(url);
  let closed = false;
  function close() {
    if (closed) return;
    closed = true;
    source.close();
  }
  source.onmessage = (message) => {
    if (closed) return;
    let event: WarppRunEvent;
    try {
      event = JSON.parse(message.data) as WarppRunEvent;
    } catch {
      return;
    }
    if (!event || typeof event.type !== "string") return;
    const terminal = TERMINAL.has(event.type);
    if (terminal) close();
    onEvent(event);
    if (terminal) onDone();
  };
  source.onerror = () => {
    if (closed) return;
    close();
    onDone();
  };
  return close;
}
