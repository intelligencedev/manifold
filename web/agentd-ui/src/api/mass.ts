import { apiClient } from "@/api/client";

/** One machine-checkable promise a workflow role must keep. */
export interface MassContractCheck {
  name: string;
  kind: "bool" | "json" | "file";
  description?: string;
  required: boolean;
}

/** One subagent role in a MASS team workflow. */
export interface MassRole {
  name: string;
  responsibility?: string;
  instruction: string;
  contracts?: MassContractCheck[];
}

/** One step of the (possibly cyclic) call schedule. */
export interface MassHop {
  from: string;
  to: string;
  note?: string;
}

export interface MassWorkflowSpec {
  id?: string;
  version?: number;
  roles: MassRole[];
  hops?: MassHop[];
  notes?: string;
}

/**
 * Model binding for one loop role. `specialist` reuses a configured Manifold
 * specialist; otherwise `model` names an explicit model on the default provider.
 */
export interface MassModelBinding {
  provider?: string;
  model?: string;
  specialist?: string;
}

export interface MassModelRoles {
  executor: MassModelBinding;
  optimizer: MassModelBinding;
  evaluator: MassModelBinding;
  externalJudge?: MassModelBinding;
}

export interface MassSearchConfig {
  maxIterations: number;
  comparisonsPerMatch: number;
  stepDecay: number;
  initialTemperature: number;
  fixedReferenceMode: boolean;
  hopPolicy: string;
  maxOptimizerRetries: number;
}

export interface MassCollectConfig {
  seedsPerTask: number;
  maxConcurrency: number;
  seedBase: number;
}

export interface MassSelectConfig {
  trainPerTask: number;
  valPerTask: number;
}

export interface MassBudget {
  maxRunTokens?: number;
  maxStudyCostUsd?: number;
  maxStudyTokens?: number;
  spentTokens: number;
  spentCostUsd: number;
}

export interface MassPipelineConfig {
  decision?: MassDecisionConfig;
  search: MassSearchConfig;
  collect: MassCollectConfig;
  select: MassSelectConfig;
  budget: MassBudget;
  requireExternalAudit: boolean;
  humanReviewOnRegression: boolean;
}

export interface MassTask {
  id: string;
  prompt: string;
}

export interface MassPreference {
  winner: "A" | "B" | "tie";
  confidence?: number;
  rationale?: string;
  failedContracts?: string[];
}

export interface MassFeedback {
  iteration: number;
  candidateHash: string;
  winner: "A" | "B" | "tie";
  rationale?: string;
  failedContracts?: string[];
  comparisons?: MassPreference[];
}

export interface MassJudgmentRecord {
  decision?: MassDecisionObservation;
  id: string;
  studyId: string;
  kind: string;
  leftRunId?: string;
  rightRunId?: string;
  preference: MassPreference;
  judge: string;
  createdAt: string;
}

export interface MassStudy {
  decision?: MassDecisionConfig;
  id: string;
  task: MassTask;
  generation: number;
  models: MassModelRoles;
  search: MassSearchConfig;
  collect: MassCollectConfig;
  select: MassSelectConfig;
  budget: MassBudget;
  champion?: MassWorkflowSpec;
  feedback?: MassFeedback[];
  iteration: number;
  regressionFlag: boolean;
  createdAt: string;
  updatedAt: string;
}

/** The observability summary (paper Fig. 4/7/8 views). */
export interface MassReport {
  studyId: string;
  iterations: number;
  championWins: number;
  collectedRuns: number;
  tokensPerRunAvg: number;
  judgeAgreement: number;
  regressionFlag: boolean;
  budgetSpentTokens: number;
}

export interface MassExportManifest {
  schemaVersion: string;
  studyId: string;
  taskId: string;
  generation: number;
  workflowHash: string;
  trainExamples: number;
  valExamples: number;
  trainTokens: number;
  exportedAt: string;
}

export interface MassStudyDetail {
  study: MassStudy;
  report: MassReport;
  running?: string;
  lastPhase?: string;
  lastError?: string;
  lastResult?: unknown;
  manifest?: MassExportManifest;
}

export interface MassDefaults {
  config: MassPipelineConfig;
  phases: string[];
}

export interface MassEvents {
  studyId: string;
  feedback: MassFeedback[];
  judgments: MassJudgmentRecord[];
}

export interface MassCreateStudyRequest {
  id: string;
  task: MassTask;
  config?: MassPipelineConfig;
  models?: {
    executor?: MassModelBinding;
    optimizer?: MassModelBinding;
    evaluator?: MassModelBinding;
    externalJudge?: MassModelBinding;
  };
}

export async function fetchMassDefaults(): Promise<MassDefaults> {
  const { data } = await apiClient.get<MassDefaults>("/mass/defaults");
  return data;
}

export async function listMassStudies(): Promise<MassStudy[]> {
  const { data } = await apiClient.get<{ studies: MassStudy[] }>(
    "/mass/studies",
  );
  return data.studies ?? [];
}

export async function createMassStudy(
  req: MassCreateStudyRequest,
): Promise<MassStudy> {
  const { data } = await apiClient.post<MassStudy>("/mass/studies", req);
  return data;
}

export async function fetchMassStudy(id: string): Promise<MassStudyDetail> {
  const { data } = await apiClient.get<MassStudyDetail>(
    `/mass/studies/${encodeURIComponent(id)}`,
  );
  return data;
}

/**
 * Run one pipeline stage. LLM-heavy stages (search/collect/rank) return 202
 * with `status: "running"` and complete in the background; fast stages return
 * their result inline.
 */
export async function advanceMassStudy(
  id: string,
  phase: string,
): Promise<{ phase: string; status?: string; result?: unknown }> {
  const { data } = await apiClient.post<{
    phase: string;
    status?: string;
    result?: unknown;
  }>(`/mass/studies/${encodeURIComponent(id)}/advance`, null, {
    params: { phase },
  });
  return data;
}

export async function fetchMassExport(id: string): Promise<MassExportManifest> {
  const { data } = await apiClient.get<MassExportManifest>(
    `/mass/studies/${encodeURIComponent(id)}/export`,
  );
  return data;
}

export async function fetchMassEvents(id: string): Promise<MassEvents> {
  const { data } = await apiClient.get<MassEvents>(
    `/mass/studies/${encodeURIComponent(id)}/events`,
  );
  return data;
}

export interface MassDecisionConfig {
  mode: "off" | "shadow";
  protocol: "systemone" | "openai";
  endpoint: string;
  model: string;
  apiKeySecret?: string;
  timeoutSeconds: number;
  maxComparisons: number;
  maxInputBytes: number;
}

export interface MassDecisionObservation {
  stage: string;
  config: MassDecisionConfig;
  status: "ok" | "error" | "skipped";
  error?: string;
  inputHash: string;
  inputBytes: number;
  request?: unknown;
  response?: unknown;
  winner?: MassPreference["winner"];
  probability?: number;
  primaryMs: number;
  elapsedMs: number;
}

export async function saveMassDecision(
  id: string,
  config: MassDecisionConfig,
): Promise<MassDecisionConfig> {
  return (
    await apiClient.post<MassDecisionConfig>(
      `/mass/studies/${encodeURIComponent(id)}/decision`,
      config,
    )
  ).data;
}
