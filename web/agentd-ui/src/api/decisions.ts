import { apiClient } from "./clientCore";

export type DecisionProtocol = "systemone" | "openai";
export interface DecisionEndpoint {
  protocol: DecisionProtocol;
  label: string;
  endpoint: string;
  model: string;
  /** Name of the stored secret saved with this endpoint. */
  apiKeySecret?: string;
}
export interface DecisionRun {
  protocol: DecisionProtocol;
  endpoint: string;
  apiKeySecret?: string;
  payload: Record<string, unknown>;
}
export interface DecisionResponse {
  status: number;
  elapsedMs: number;
  body: unknown;
}
export async function getDecisionDefaults(): Promise<DecisionEndpoint[]> {
  return (await apiClient.get<DecisionEndpoint[]>("/decisions/defaults")).data;
}
export async function runDecision(
  request: DecisionRun,
  signal?: AbortSignal,
): Promise<DecisionResponse> {
  return (
    await apiClient.post<DecisionResponse>("/decisions/run", request, {
      timeout: 125_000,
      signal,
    })
  ).data;
}
