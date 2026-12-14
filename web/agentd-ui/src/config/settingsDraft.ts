import type { AgentdSettings, PromptDefaults } from "@/api/client";
const defaultAgentdSettings: AgentdSettings = {
  serverConfig: {},
  configSource: "",
  configPatch: {},
  llmProvider: "openai",
  llmApiKey: "",
  llmModel: "",
  llmBaseUrl: "",
  memoryEnabled: false,
  lexMinifyEnabled: false,
  lexMinifyLevel: 0,
  lexMinifyZones: 0,
  lexMinifyCurrentRequestMaxLevel: 0,
  openaiSummaryModel: "",
  openaiSummaryUrl: "",
  summaryProvider: "",
  summaryModel: "",
  summaryUrl: "",
  summaryApiKeySecret: "",
  summaryEnabled: false,
  summaryContextWindowTokens: 32000,
  summaryPlainTextContextWindowTokens: 0,
  summaryReserveBufferTokens: 25000,
  summaryMinKeepLastMessages: 4,
  summaryMaxKeepLastMessages: 0,
  summaryMaxSummaryChunkTokens: 4096,
  summaryCallTimeoutSeconds: 120,
  summaryTokenBudget: 24000,
  summaryInputTokenCeiling: 0,
  summaryPostCompactionPercent: 0,
  requestInfoEnabled: true,
  promptBaseSystem: "",
  summaryInstructions: "",
  promptMemoryInstructions: "",
  promptToolDiscoveryInstructions: "",
  promptToolDiscoveryDirective: "",
  promptSkillDiscoveryInstructions: "",
  promptDefaults: {
    summaryInstructions: "",
    baseSystem: "",
    memoryInstructions: "",
    toolDiscoveryInstructions: "",
    toolDiscoveryDirective: "",
    skillDiscoveryInstructions: "",
  },
  memoryPromptDefaults: {
    evolving: "",
    beliefDistillation: "",
    magmaConsolidation: "",
    magmaIntentClassification: "",
  },
  embedBaseUrl: "https://api.openai.com",
  embedModel: "text-embedding-3-small",
  embedApiKey: "",
  embedApiKeySecret: "",
  embedApiHeader: "Authorization",
  embedApiHeaders: {},
  embedPath: "/v1/embeddings",
  embedInstructionMode: "auto",
  embedInstructionFormat: "qwen",
  embedDefaultQueryInstruction: "",
  embedRagQueryInstruction: "",
  embedEvolvingMemoryQueryInstruction: "",
  embedTransitQueryInstruction: "",
  rerankEnabled: false,
  rerankBaseUrl: "http://localhost:8203",
  rerankModel: "qwen3-reranker-0.6b",
  rerankInstruction: "Classify whether the document matches the query topic",
  rerankApiKey: "",
  rerankApiHeader: "Authorization",
  rerankApiHeaders: {},
  rerankPath: "/v1/rerank",
  agentRunTimeoutSeconds: 0,
  streamRunTimeoutSeconds: 0,
  workflowTimeoutSeconds: 0,
  blockBinaries: "rm,sudo,chown,chmod,dd,mkfs,mount,umount",
  sandboxMode: "",
  sandboxModePending: "",
  sandboxModeEffective: "",
  sandboxModeSource: "",
  sandboxEnabled: null,
  sandboxFailIfUnavailable: null,
  sandboxReadPaths: [],
  sandboxNetworkEnabled: null,
  sandboxNetworkAllowedDomains: [],
  maxCommandSeconds: 30,
  outputTruncateBytes: 131072,
  toolOutputTokenLimit: 10000,
  maxTerminalSessions: 0,
  maxTerminalRuntimeSeconds: 0,
  terminalIdleTTLSeconds: 0,
  terminalOutputBufferBytes: 0,
  otelServiceName: "manifold",
  serviceVersion: "0.1.0",
  environment: "dev",
  otelExporterOtlpEndpoint: "http://localhost:4318",
  logPath: "",
  logLevel: "info",
  webSearxngUrl: "http://localhost:8080",
  databaseUrl: "",
  searchBackend: "postgres",
  searchDsn: "",
  searchIndex: "",
  vectorBackend: "postgres",
  vectorDsn: "",
  vectorIndex: "",
  vectorDimensions: 1536,
  vectorMetric: "cosine",
  graphBackend: "postgres",
  graphDsn: "",
};

type NumericSettingKey =
  | "summaryContextWindowTokens"
  | "summaryPlainTextContextWindowTokens"
  | "summaryReserveBufferTokens"
  | "summaryMinKeepLastMessages"
  | "summaryMaxKeepLastMessages"
  | "summaryMaxSummaryChunkTokens"
  | "summaryCallTimeoutSeconds"
  | "summaryTokenBudget"
  | "summaryInputTokenCeiling"
  | "summaryPostCompactionPercent"
  | "agentRunTimeoutSeconds"
  | "streamRunTimeoutSeconds"
  | "workflowTimeoutSeconds"
  | "maxCommandSeconds"
  | "outputTruncateBytes"
  | "toolOutputTokenLimit"
  | "maxTerminalSessions"
  | "maxTerminalRuntimeSeconds"
  | "terminalIdleTTLSeconds"
  | "terminalOutputBufferBytes"
  | "vectorDimensions"
  | "lexMinifyLevel"
  | "lexMinifyZones"
  | "lexMinifyCurrentRequestMaxLevel";

type BooleanSettingKey =
  | "summaryEnabled"
  | "requestInfoEnabled"
  | "memoryEnabled"
  | "rerankEnabled"
  | "lexMinifyEnabled";

const numericSettingKeys: NumericSettingKey[] = [
  "summaryContextWindowTokens",
  "summaryPlainTextContextWindowTokens",
  "summaryReserveBufferTokens",
  "summaryMinKeepLastMessages",
  "summaryMaxKeepLastMessages",
  "summaryMaxSummaryChunkTokens",
  "summaryCallTimeoutSeconds",
  "summaryTokenBudget",
  "summaryInputTokenCeiling",
  "summaryPostCompactionPercent",
  "agentRunTimeoutSeconds",
  "streamRunTimeoutSeconds",
  "workflowTimeoutSeconds",
  "maxCommandSeconds",
  "outputTruncateBytes",
  "toolOutputTokenLimit",
  "maxTerminalSessions",
  "maxTerminalRuntimeSeconds",
  "terminalIdleTTLSeconds",
  "terminalOutputBufferBytes",
  "vectorDimensions",
  "lexMinifyLevel",
  "lexMinifyZones",
  "lexMinifyCurrentRequestMaxLevel",
];
const booleanSettingKeys: BooleanSettingKey[] = [
  "summaryEnabled",
  "requestInfoEnabled",
  "memoryEnabled",
  "rerankEnabled",
  "lexMinifyEnabled",
];

function toNumber(value: unknown, fallback: number): number {
  if (typeof value === "number" && Number.isFinite(value)) {
    return value;
  }
  const parsed = Number(value);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function toBoolean(value: unknown, fallback: boolean): boolean {
  if (typeof value === "boolean") {
    return value;
  }
  if (typeof value === "string") {
    const trimmed = value.trim().toLowerCase();
    if (trimmed === "true" || trimmed === "1" || trimmed === "yes") {
      return true;
    }
    if (trimmed === "false" || trimmed === "0" || trimmed === "no") {
      return false;
    }
  }
  return fallback;
}

// Each overridable prompt block and the server-supplied default behind it. The
// textareas are seeded with the default text so an operator can read what the
// agent actually runs before deciding to change it; the server treats a value
// equal to its default as "no override", so an untouched form stays on the
// built-in prompt and keeps tracking future releases.
export const promptOverrideFields = [
  { key: "summaryInstructions", builtin: "summaryInstructions" },
  { key: "promptBaseSystem", builtin: "baseSystem" },
  { key: "promptMemoryInstructions", builtin: "memoryInstructions" },
  {
    key: "promptToolDiscoveryInstructions",
    builtin: "toolDiscoveryInstructions",
  },
  { key: "promptToolDiscoveryDirective", builtin: "toolDiscoveryDirective" },
  {
    key: "promptSkillDiscoveryInstructions",
    builtin: "skillDiscoveryInstructions",
  },
] as const satisfies ReadonlyArray<{
  key: keyof AgentdSettings;
  builtin: keyof PromptDefaults;
}>;

export type PromptOverrideKey = (typeof promptOverrideFields)[number]["key"];

function seedPromptOverrideDefaults(settings: AgentdSettings): void {
  for (const field of promptOverrideFields) {
    const builtin = settings.promptDefaults?.[field.builtin] ?? "";
    if (!builtin) continue;
    if (String(settings[field.key] ?? "").trim() === "") {
      (settings[field.key] as string) = builtin;
    }
  }
}

export function normalizeAgentdSettings(
  input?: Partial<AgentdSettings>,
): AgentdSettings {
  const merged = {
    ...structuredClone(defaultAgentdSettings),
    ...JSON.parse(JSON.stringify(input ?? {})),
  } as AgentdSettings & {
    summaryThreshold?: unknown;
    summaryKeepLast?: unknown;
    commandRules?: unknown;
  };
  delete merged.summaryThreshold;
  delete merged.summaryKeepLast;
  delete merged.commandRules;
  for (const key of numericSettingKeys) {
    merged[key] = toNumber(input?.[key], defaultAgentdSettings[key]);
  }
  for (const key of booleanSettingKeys) {
    merged[key] = toBoolean(input?.[key], defaultAgentdSettings[key]);
  }
  merged.sandboxReadPaths = normalizeStringList(
    input?.sandboxReadPaths,
    defaultAgentdSettings.sandboxReadPaths,
  );
  merged.sandboxNetworkAllowedDomains = normalizeStringList(
    input?.sandboxNetworkAllowedDomains,
    defaultAgentdSettings.sandboxNetworkAllowedDomains,
  );
  merged.promptDefaults = {
    ...defaultAgentdSettings.promptDefaults,
    ...(input?.promptDefaults ?? {}),
  };
  merged.memoryPromptDefaults = {
    ...defaultAgentdSettings.memoryPromptDefaults,
    ...(input?.memoryPromptDefaults ?? {}),
  };
  seedPromptOverrideDefaults(merged);
  merged.summaryTokenBudget = effectiveSummaryTokenBudget(merged);
  return merged;
}

function normalizeStringList(
  value: unknown,
  fallback: string[] = [],
): string[] {
  if (!Array.isArray(value)) return [...fallback];
  return value.map((entry) => String(entry ?? "").trim()).filter(Boolean);
}

export function effectiveSummaryTokenBudget(
  settings: Pick<
    AgentdSettings,
    | "summaryContextWindowTokens"
    | "summaryReserveBufferTokens"
    | "summaryInputTokenCeiling"
  >,
): number {
  const contextWindow = Math.max(
    0,
    toNumber(settings.summaryContextWindowTokens, 0),
  );
  const reserveTokens = Math.max(
    0,
    toNumber(settings.summaryReserveBufferTokens, 0),
  );
  if (contextWindow <= 0) return 0;
  const reserve = Math.min(
    reserveTokens || 25_000,
    Math.floor(contextWindow / 4),
  );
  const ceiling = toNumber(settings.summaryInputTokenCeiling, 0);
  const usable = contextWindow - reserve;
  return ceiling > 0 ? Math.min(usable, ceiling) : usable;
}

export function draftChanges(base: AgentdSettings, current: AgentdSettings) {
  const diff: Partial<AgentdSettings> = {};
  for (const key of Object.keys(current) as (keyof AgentdSettings)[]) {
    if (JSON.stringify(base[key]) !== JSON.stringify(current[key])) {
      Object.assign(diff, { [key]: current[key] });
    }
  }
  return diff;
}
