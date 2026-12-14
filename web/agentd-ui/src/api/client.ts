import { isDesktop } from "@/lib/native";
import { invalidateSetup } from "./setupReadiness";
export { apiClient, baseURL } from "./clientCore";
import { apiClient } from "./clientCore";
export * from "./clientMetrics";
export * from "./clientProjects";

export interface AgentStatus {
  id: string;
  name: string;
  state: "online" | "offline" | "degraded";
  model: string;
  updatedAt: string;
}

export async function fetchAgentStatus(): Promise<AgentStatus[]> {
  const response = await apiClient.get<AgentStatus[]>("/status");
  return response.data;
}

export interface AgentRun {
  id: string;
  prompt: string;
  createdAt: string;
  status: "running" | "failed" | "completed";
  tokens?: number;
}

export interface AgentRunsParams {
  window?: string;
  windowSeconds?: number;
  limit?: number;
}

export async function fetchAgentRuns(
  params?: AgentRunsParams,
): Promise<AgentRun[]> {
  const response = await apiClient.get<AgentRun[]>("/runs", { params });
  return response.data;
}

export interface UserPreferences {
  activeProjectId?: string;
}

export async function getUserPreferences(): Promise<UserPreferences | null> {
  if (isDesktop()) {
    const { data } = await apiClient.get<UserPreferences>("/settings/active-project");
    return data;
  }
  try {
    const { data } = await apiClient.get<UserPreferences>("/me/preferences");
    return data;
  } catch (e: any) {
    if (e?.response?.status === 404) return null;
    throw e;
  }
}

export async function setActiveProject(projectId: string): Promise<void> {
  if (isDesktop()) {
    await apiClient.put("/settings/active-project", { activeProjectId: projectId });
    return;
  }
  await apiClient.post("/me/preferences/project", { projectId });
}

export interface Specialist {
  id?: number;
  name: string;
  description?: string;
  provider?: string;
  baseURL: string;
  apiKey?: string;
  apiKeySecret?: string;
  model: string;
  summaryContextWindowTokens?: number;
  enableTools: boolean;
  requestInfoEnabled?: boolean | null;
  imageGeneration?: boolean;
  videoGeneration?: boolean;
  autoDiscover?: boolean | null;
  paused: boolean;
  allowTools?: string[];
  system?: string;
  promptId?: string;
  promptVersionId?: string;
  extraHeaders?: Record<string, string>;
  extraParams?: Record<string, any>;
  teams?: string[];
  credentialsUnavailable?: boolean;
  harness?: SpecialistHarness | null;
}

export interface SpecialistHarness {
  enabled: boolean;
  mode: "legacy" | "guarded_chat" | "workflow" | string;
  rescueEnabled: boolean;
  maxRetriesPerStep: number;
  maxToolErrors: number;
  terminalTools: string[];
  requiredSteps: string[];
  toolPrerequisites: Record<string, SpecialistHarnessPrerequisite[]>;
  compact: SpecialistHarnessCompact;
}

export interface SpecialistHarnessPrerequisite {
  tool: string;
  matchArg?: string;
}

export interface SpecialistHarnessCompact {
  enabled: boolean;
  keepRecentSteps: number;
  phaseThresholds: number[];
}

export interface SpecialistTeam {
  id?: number;
  userId?: number;
  name: string;
  description?: string;
  orchestratorName?: string;
  orchestrator?: Specialist;
  members: string[];
  createdAt?: string;
  updatedAt?: string;
}

export interface SpecialistProviderDefaults {
  provider: string;
  baseURL: string;
  apiKey?: string;
  model: string;
  extraHeaders?: Record<string, string>;
  extraParams?: Record<string, any>;
}

export async function listSpecialists(): Promise<Specialist[]> {
  const { data } = await apiClient.get<Specialist[]>("/specialists");
  return data;
}

export async function getSpecialist(name: string): Promise<Specialist> {
  const { data } = await apiClient.get<Specialist>(
    `/specialists/${encodeURIComponent(name)}`,
  );
  return data;
}

export async function upsertSpecialist(sp: Specialist): Promise<Specialist> {
  if (sp.name && sp.id == null) {
    const { data } = await apiClient.post<Specialist>("/specialists", sp);
    return data;
  }
  const { data } = await apiClient.put<Specialist>(
    `/specialists/${encodeURIComponent(sp.name)}`,
    sp,
  );
  return data;
}

export async function setSpecialistPaused(
  name: string,
  id: number,
  paused: boolean,
): Promise<void> {
  await apiClient.patch(`/specialists/${encodeURIComponent(name)}`, { id, paused });
}

export async function deleteSpecialist(name: string): Promise<void> {
  await apiClient.delete(`/specialists/${encodeURIComponent(name)}`);
}

export async function listSpecialistDefaults(): Promise<
  Record<string, SpecialistProviderDefaults>
> {
  const { data } = await apiClient.get<
    Record<string, SpecialistProviderDefaults>
  >("/specialists/defaults");
  return data;
}

export async function listTeams(): Promise<SpecialistTeam[]> {
  const { data } = await apiClient.get<SpecialistTeam[]>("/teams");
  return data;
}

export async function getTeam(name: string): Promise<SpecialistTeam> {
  const { data } = await apiClient.get<SpecialistTeam>(
    `/teams/${encodeURIComponent(name)}`,
  );
  return data;
}

export async function upsertTeam(
  team: SpecialistTeam,
): Promise<SpecialistTeam> {
  if (team.name && (!Number.isFinite(team.id) || (team.id ?? 0) <= 0)) {
    const { data } = await apiClient.post<SpecialistTeam>("/teams", team);
    return data;
  }
  const { data } = await apiClient.put<SpecialistTeam>(
    `/teams/${encodeURIComponent(team.name)}`,
    team,
  );
  return data;
}

export async function deleteTeam(name: string): Promise<void> {
  await apiClient.delete(`/teams/${encodeURIComponent(name)}`);
}

export async function addTeamMember(
  teamName: string,
  specialistName: string,
): Promise<void> {
  await apiClient.put(
    `/teams/${encodeURIComponent(teamName)}/members/${encodeURIComponent(
      specialistName,
    )}`,
  );
}

export async function removeTeamMember(
  teamName: string,
  specialistName: string,
): Promise<void> {
  await apiClient.delete(
    `/teams/${encodeURIComponent(teamName)}/members/${encodeURIComponent(
      specialistName,
    )}`,
  );
}

export interface User {
  id: number;
  email: string;
  name: string;
  picture?: string;
  provider?: string;
  subject?: string;
  roles: string[];
}

export async function listUsers(): Promise<User[]> {
  const { data } = await apiClient.get<User[]>("/users");
  return data;
}

export async function createUser(u: Partial<User>): Promise<User> {
  const { data } = await apiClient.post<User>("/users", u);
  return data;
}

export async function updateUser(id: number, u: Partial<User>): Promise<User> {
  const { data } = await apiClient.put<User>(`/users/${id}`, u);
  return data;
}

export async function deleteUser(id: number): Promise<void> {
  await apiClient.delete(`/users/${id}`);
}

export interface PromptDefaults {
  summaryInstructions: string;
  baseSystem: string;
  memoryInstructions: string;
  toolDiscoveryInstructions: string;
  toolDiscoveryDirective: string;
  skillDiscoveryInstructions: string;
}

/** Built-in system prompt behind each memory job. Server-supplied, read-only. */
export interface MemoryPromptDefaults {
  evolving: string;
  beliefDistillation: string;
  magmaConsolidation: string;
  magmaIntentClassification: string;
}

export interface AgentdSettings {
  settingsRevision?: number;
  providerRevision?: number;
  disconnectPending?: boolean;
  providerOptions?: Record<string, unknown>;
  serverConfig: Record<string, unknown>;
  configSource: string;
  configPatch: Record<string, unknown>;
  llmProvider: string;
  llmApiKey: string;
  llmModel: string;
  llmBaseUrl: string;
  memoryEnabled: boolean;

  lexMinifyEnabled: boolean;
  lexMinifyLevel: number;
  lexMinifyZones: number;
  lexMinifyCurrentRequestMaxLevel: number;

  openaiSummaryModel: string;
  openaiSummaryUrl: string;
  summaryProvider: string;
  summaryModel: string;
  summaryUrl: string;
  summaryApiKeySecret: string;
  summaryEnabled: boolean;
  summaryContextWindowTokens: number;
  summaryPlainTextContextWindowTokens: number;
  summaryReserveBufferTokens: number;
  summaryMinKeepLastMessages: number;
  summaryMaxKeepLastMessages: number;
  summaryMaxSummaryChunkTokens: number;
  summaryCallTimeoutSeconds: number;
  summaryTokenBudget: number;
  summaryInputTokenCeiling: number;
  summaryPostCompactionPercent: number;
  requestInfoEnabled: boolean;

  promptBaseSystem: string;
  summaryInstructions: string;
  promptMemoryInstructions: string;
  promptToolDiscoveryInstructions: string;
  promptToolDiscoveryDirective: string;
  promptSkillDiscoveryInstructions: string;
  /** Built-in text behind each overridable prompt block. Server-supplied and read-only. */
  promptDefaults: PromptDefaults;
  /** Built-in system prompt behind each memory job. Server-supplied and read-only. */
  memoryPromptDefaults: MemoryPromptDefaults;

  embedBaseUrl: string;
  embedModel: string;
  embedApiKey: string;
  /** Name of the NamedSecret holding the embedding key; preferred over embedApiKey. */
  embedApiKeySecret: string;
  embedApiHeader: string;
  embedApiHeaders: Record<string, string>;
  embedPath: string;
  embedInstructionMode: string;
  embedInstructionFormat: string;
  embedDefaultQueryInstruction: string;
  embedRagQueryInstruction: string;
  embedEvolvingMemoryQueryInstruction: string;
  embedTransitQueryInstruction: string;

  rerankEnabled: boolean;
  rerankBaseUrl: string;
  rerankModel: string;
  rerankInstruction: string;
  rerankApiKey: string;
  rerankApiKeySecret?: string;
  rerankApiHeader: string;
  rerankApiHeaders: Record<string, string>;
  rerankPath: string;

  agentRunTimeoutSeconds: number;
  streamRunTimeoutSeconds: number;
  workflowTimeoutSeconds: number;

  blockBinaries: string;
  /** Resolved launch sandbox mode (enforced | permissive | off) for the running
   * process. Read-only: send sandboxModePending to select a different mode for
   * the next launch. */
  sandboxMode?: string;
  /** Next-start sandbox mode selection. Sending this persists
   * exec.sandbox.mode to config.yaml; it applies after restart, and launch
   * inputs (--sandbox, MANIFOLD_SANDBOX_MODE) still take precedence. */
  sandboxModePending?: string;
  /** Resolved running-mode source (default | config | env | flag). Read-only. */
  sandboxModeEffective?: string;
  sandboxModeSource?: string;
  /** Deprecated alias for sandboxMode, derived for compatibility. */
  sandboxEnabled: boolean | null;
  sandboxFailIfUnavailable: boolean | null;
  sandboxReadPaths: string[];
  sandboxNetworkEnabled: boolean | null;
  sandboxNetworkAllowedDomains: string[];
  outputTruncateBytes: number;
  toolOutputTokenLimit: number;
  maxCommandSeconds: number;
  maxTerminalSessions: number;
  maxTerminalRuntimeSeconds: number;
  terminalIdleTTLSeconds: number;
  terminalOutputBufferBytes: number;

  otelServiceName: string;
  serviceVersion: string;
  environment: string;
  otelExporterOtlpEndpoint: string;

  logPath: string;
  logLevel: string;

  webSearxngUrl: string;

  databaseUrl: string;

  searchBackend: string;
  searchDsn: string;
  searchIndex: string;

  vectorBackend: string;
  vectorDsn: string;
  vectorIndex: string;
  vectorDimensions: number;
  vectorMetric: string;

  graphBackend: string;
  graphDsn: string;
}

export interface PromptPreviewBlock {
  id: string;
  label: string;
  placement: "system" | "user";
  included: boolean;
  overridden: boolean;
  note?: string;
}

export interface PromptPreview {
  systemPrompt: string;
  userTurnContext: string;
  blocks: PromptPreviewBlock[];
  systemPromptChars: number;
  userTurnContextChars: number;
  /**
   * Tools published by name only, whose description and schema tool_search
   * returns on demand. Loaded tools never appear in the prompt: their full
   * definitions travel in the request's tool array.
   */
  discoverableTools: number;
}

export async function fetchPromptPreview(): Promise<PromptPreview> {
  const { data } = await apiClient.get<PromptPreview>("/config/prompt-preview");
  return data;
}

export async function fetchAgentdSettings(): Promise<AgentdSettings> {
  const { data } = await apiClient.get<AgentdSettings>("/config/agentd");
  return data;
}

export async function updateAgentdSettings(
  payload: Partial<AgentdSettings>,
): Promise<AgentdSettings> {
  const tryCall = async (method: "patch" | "put" | "post") => {
    switch (method) {
      case "patch":
        return apiClient.patch<AgentdSettings>("/config/agentd", payload);
      case "put":
        return apiClient.put<AgentdSettings>("/config/agentd", payload);
      case "post":
        return apiClient.post<AgentdSettings>("/config/agentd", payload);
    }
  };

  const methods: Array<"patch" | "put" | "post"> = ["patch", "put", "post"];
  let lastErr: any;
  for (const method of methods) {
    try {
      const { data } = await tryCall(method);
      invalidateSetup();
      return data;
    } catch (e: any) {
      const status = e?.response?.status;
      if (status === 405 || status === 404 || status === 501) {
        lastErr = e;
        continue;
      }
      throw e;
    }
  }
  const err: any = new Error(
    "Agentd configuration is read-only or no write endpoint is available",
  );
  err.code = "READ_ONLY";
  err.response = lastErr?.response;
  throw err;
}

export interface SetupStatus {
  legacyKey?: boolean;
  revision?: number;
  verified?: boolean;
  endpoint?: string;
  state?:
    | "starting"
    | "needs_setup"
    | "verifying"
    | "ready"
    | "degraded"
    | "repair_required";
  ready: boolean;
  needsSetup: boolean;
  provider: string;
  model: string;
  hasCredentials: boolean;
  memoryEnabled: boolean;
  embeddingRequired: boolean;
  configPath?: string;
  baseUrl?: string;
  listenAddr?: string;
}

export interface SetupCompleteRequest {
  useLegacyKey?: boolean;
  expectedRevision?: number;
  allowInference?: boolean;
  provider: string;
  apiKey: string;
  model?: string;
  baseUrl?: string;
  memoryEnabled?: boolean;
  embedApiKey?: string;
  embedBaseUrl?: string;
  embedModel?: string;
  oauth?: boolean;
}

export interface ProviderOAuthFlow {
  id: string;
  provider: string;
  auth_url: string;
  redirect_uri: string;
  expires_at: string;
}

export interface ProviderOAuthStatus {
  id: string;
  state: "pending" | "complete" | "error" | "expired";
  status?: ProviderAccountStatus;
  error?: string;
}

export interface ProviderAccountStatus {
  provider: string;
  signed_in: boolean;
  email?: string;
  account_id?: string;
  org_name?: string;
  expires_at?: string;
}

export async function startProviderOAuth(
  provider: string,
): Promise<ProviderOAuthFlow> {
  const { data } = await apiClient.post<ProviderOAuthFlow>(
    "/provider-oauth/start",
    { provider },
  );
  return data;
}

export async function fetchProviderOAuthStatus(
  id: string,
): Promise<ProviderOAuthStatus> {
  const { data } = await apiClient.get<ProviderOAuthStatus>(
    "/provider-oauth/status",
    { params: { id } },
  );
  return data;
}

export async function cancelProviderOAuth(id: string): Promise<void> {
  await apiClient.post("/provider-oauth/cancel", { id });
}

export async function fetchProviderOAuthAccounts(): Promise<
  ProviderAccountStatus[]
> {
  const { data } = await apiClient.get<{ accounts: ProviderAccountStatus[] }>(
    "/provider-oauth/accounts",
  );
  return data.accounts;
}

export async function signOutProviderOAuth(provider: string): Promise<void> {
  await apiClient.post("/provider-oauth/signout", { provider });
  invalidateSetup();
}

export async function fetchSetupStatus(): Promise<SetupStatus> {
  const { data } = await apiClient.get<SetupStatus>("/setup/status");
  return data;
}

export async function fetchSetupModels(
  payload: SetupCompleteRequest,
  signal: AbortSignal,
): Promise<string[]> {
  const { data } = await apiClient.post<{ models: string[] }>(
    "/setup/models",
    payload,
    { signal },
  );
  return data.models;
}

export async function completeSetup(
  payload: SetupCompleteRequest,
  signal?: AbortSignal,
): Promise<SetupStatus> {
  const { data } = await apiClient.post<SetupStatus>(
    "/setup/complete",
    payload,
    { signal },
  );
  return data;
}
