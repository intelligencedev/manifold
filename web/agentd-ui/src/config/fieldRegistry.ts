/**
 * Field Registry
 *
 * Single source of truth that maps every setting field to its canonical config
 * path and its write channel:
 *
 *   - "focused": flat top-level `agentdSettings.*` fields. This is the live-apply
 *     channel (persistPrimaryCredential encrypted store, applyAgentdSettings,
 *     buildProvider, refreshSummaryRuntime / LexMinifyRuntime). Credentials live
 *     here and are encrypted; never read credentials from serverConfig.
 *   - "patch": nested `agentdSettings.serverConfig.<group>` objects written via
 *     configPatch. This is a disk-only, restart-required channel with no live
 *     apply, and serves as a read-only inspector.
 *
 * Rule: a single canonical path must map to exactly ONE write channel. The test
 * suite (`tests/field-registry.spec.ts`) enforces this by asserting zero overlap
 * between the focused and patch key sets, so we never silently re-introduce two
 * editors for the same value.
 */

export type WriteChannel = "focused" | "patch";

export interface SettingField {
  /** Flat `agentdSettings.<key>` name (unique per field). */
  key: string;
  /** Canonical config path the value is persisted at. */
  configPath: string;
  /** Write channel that must own this field. */
  channel: WriteChannel;
  /** Settings section that edits it. */
  section: string;
}

/**
 * Focused (live-apply) fields. These are the flat top-level settings edited
 * directly in the forms. Their canonical path is `agentdSettings.<key>`.
 */
const focusedFields: SettingField[] = [
  // General / app
  {
    key: "environment",
    configPath: "agentdSettings.environment",
    channel: "focused",
    section: "general",
  },
  {
    key: "serviceVersion",
    configPath: "agentdSettings.serviceVersion",
    channel: "focused",
    section: "general",
  },
  {
    key: "otelServiceName",
    configPath: "agentdSettings.otelServiceName",
    channel: "focused",
    section: "general",
  },
  // requestInfoEnabled is intentionally unregistered: it is always on globally
  // and opted out per specialist, so no settings form edits it.

  // Primary LLM
  {
    key: "llmProvider",
    configPath: "agentdSettings.llmProvider",
    channel: "focused",
    section: "llm",
  },
  {
    key: "llmModel",
    configPath: "agentdSettings.llmModel",
    channel: "focused",
    section: "llm",
  },
  {
    key: "llmBaseUrl",
    configPath: "agentdSettings.llmBaseUrl",
    channel: "focused",
    section: "llm",
  },
  {
    key: "llmApiKey",
    configPath: "agentdSettings.llmApiKey",
    channel: "focused",
    section: "llm",
  },

  // Memory
  {
    key: "memoryEnabled",
    configPath: "agentdSettings.memoryEnabled",
    channel: "focused",
    section: "memory",
  },

  // Summarization
  {
    key: "summaryEnabled",
    configPath: "agentdSettings.summaryEnabled",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryProvider",
    configPath: "agentdSettings.summaryProvider",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryModel",
    configPath: "agentdSettings.summaryModel",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryUrl",
    configPath: "agentdSettings.summaryUrl",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryApiKeySecret",
    configPath: "agentdSettings.summaryApiKeySecret",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryContextWindowTokens",
    configPath: "agentdSettings.summaryContextWindowTokens",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryPlainTextContextWindowTokens",
    configPath: "agentdSettings.summaryPlainTextContextWindowTokens",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryReserveBufferTokens",
    configPath: "agentdSettings.summaryReserveBufferTokens",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryMinKeepLastMessages",
    configPath: "agentdSettings.summaryMinKeepLastMessages",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryMaxKeepLastMessages",
    configPath: "agentdSettings.summaryMaxKeepLastMessages",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryMaxSummaryChunkTokens",
    configPath: "agentdSettings.summaryMaxSummaryChunkTokens",
    channel: "focused",
    section: "summarization",
  },
  {
    key: "summaryCallTimeoutSeconds",
    configPath: "agentdSettings.summaryCallTimeoutSeconds",
    channel: "focused",
    section: "summarization",
  },

  // Lex minify
  {
    key: "lexMinifyEnabled",
    configPath: "agentdSettings.lexMinifyEnabled",
    channel: "focused",
    section: "lexminify",
  },
  {
    key: "lexMinifyLevel",
    configPath: "agentdSettings.lexMinifyLevel",
    channel: "focused",
    section: "lexminify",
  },
  {
    key: "lexMinifyZones",
    configPath: "agentdSettings.lexMinifyZones",
    channel: "focused",
    section: "lexminify",
  },
  {
    key: "lexMinifyCurrentRequestMaxLevel",
    configPath: "agentdSettings.lexMinifyCurrentRequestMaxLevel",
    channel: "focused",
    section: "lexminify",
  },

  // Embeddings / Reranking
  {
    key: "embedBaseUrl",
    configPath: "agentdSettings.embedBaseUrl",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedModel",
    configPath: "agentdSettings.embedModel",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedPath",
    configPath: "agentdSettings.embedPath",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedApiHeader",
    configPath: "agentdSettings.embedApiHeader",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedApiKey",
    configPath: "agentdSettings.embedApiKey",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedApiKeySecret",
    configPath: "agentdSettings.embedApiKeySecret",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedApiHeaders",
    configPath: "agentdSettings.embedApiHeaders",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedInstructionMode",
    configPath: "agentdSettings.embedInstructionMode",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedInstructionFormat",
    configPath: "agentdSettings.embedInstructionFormat",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedDefaultQueryInstruction",
    configPath: "agentdSettings.embedDefaultQueryInstruction",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedRagQueryInstruction",
    configPath: "agentdSettings.embedRagQueryInstruction",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedEvolvingMemoryQueryInstruction",
    configPath: "agentdSettings.embedEvolvingMemoryQueryInstruction",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "embedTransitQueryInstruction",
    configPath: "agentdSettings.embedTransitQueryInstruction",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "rerankEnabled",
    configPath: "agentdSettings.rerankEnabled",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "rerankBaseUrl",
    configPath: "agentdSettings.rerankBaseUrl",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "rerankModel",
    configPath: "agentdSettings.rerankModel",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "rerankPath",
    configPath: "agentdSettings.rerankPath",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "rerankApiHeader",
    configPath: "agentdSettings.rerankApiHeader",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "rerankApiKey",
    configPath: "agentdSettings.rerankApiKey",
    channel: "focused",
    section: "embeddings",
  },
  {
    key: "rerankInstruction",
    configPath: "agentdSettings.rerankInstruction",
    channel: "focused",
    section: "embeddings",
  },

  // Timeouts & Execution safety
  {
    key: "agentRunTimeoutSeconds",
    configPath: "agentdSettings.agentRunTimeoutSeconds",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "streamRunTimeoutSeconds",
    configPath: "agentdSettings.streamRunTimeoutSeconds",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "workflowTimeoutSeconds",
    configPath: "agentdSettings.workflowTimeoutSeconds",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "maxCommandSeconds",
    configPath: "agentdSettings.maxCommandSeconds",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "outputTruncateBytes",
    configPath: "agentdSettings.outputTruncateBytes",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "toolOutputTokenLimit",
    configPath: "agentdSettings.toolOutputTokenLimit",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "blockBinaries",
    configPath: "agentdSettings.blockBinaries",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "sandboxModePending",
    configPath: "agentdSettings.sandboxModePending",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "sandboxFailIfUnavailable",
    configPath: "agentdSettings.sandboxFailIfUnavailable",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "sandboxReadPaths",
    configPath: "agentdSettings.sandboxReadPaths",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "sandboxNetworkEnabled",
    configPath: "agentdSettings.sandboxNetworkEnabled",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "sandboxNetworkAllowedDomains",
    configPath: "agentdSettings.sandboxNetworkAllowedDomains",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "maxTerminalSessions",
    configPath: "agentdSettings.maxTerminalSessions",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "maxTerminalRuntimeSeconds",
    configPath: "agentdSettings.maxTerminalRuntimeSeconds",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "terminalIdleTTLSeconds",
    configPath: "agentdSettings.terminalIdleTTLSeconds",
    channel: "focused",
    section: "timeouts",
  },
  {
    key: "terminalOutputBufferBytes",
    configPath: "agentdSettings.terminalOutputBufferBytes",
    channel: "focused",
    section: "timeouts",
  },

  // Observability & logging
  {
    key: "otelExporterOtlpEndpoint",
    configPath: "agentdSettings.otelExporterOtlpEndpoint",
    channel: "focused",
    section: "observability",
  },
  {
    key: "logPath",
    configPath: "agentdSettings.logPath",
    channel: "focused",
    section: "observability",
  },
  {
    key: "logLevel",
    configPath: "agentdSettings.logLevel",
    channel: "focused",
    section: "observability",
  },
  {
    key: "logPayloads",
    configPath: "agentdSettings.logPayloads",
    channel: "focused",
    section: "observability",
  },
  {
    key: "logRawPrompts",
    configPath: "agentdSettings.logRawPrompts",
    channel: "focused",
    section: "observability",
  },

  // Web / Search
  {
    key: "webSearxngUrl",
    configPath: "agentdSettings.webSearxngUrl",
    channel: "focused",
    section: "web",
  },

  // Databases
  {
    key: "databaseUrl",
    configPath: "agentdSettings.databaseUrl",
    channel: "focused",
    section: "databases",
  },
  {
    key: "searchBackend",
    configPath: "agentdSettings.searchBackend",
    channel: "focused",
    section: "databases",
  },
  {
    key: "searchDsn",
    configPath: "agentdSettings.searchDsn",
    channel: "focused",
    section: "databases",
  },
  {
    key: "searchIndex",
    configPath: "agentdSettings.searchIndex",
    channel: "focused",
    section: "databases",
  },
  {
    key: "vectorBackend",
    configPath: "agentdSettings.vectorBackend",
    channel: "focused",
    section: "databases",
  },
  {
    key: "vectorDsn",
    configPath: "agentdSettings.vectorDsn",
    channel: "focused",
    section: "databases",
  },
  {
    key: "vectorIndex",
    configPath: "agentdSettings.vectorIndex",
    channel: "focused",
    section: "databases",
  },
  {
    key: "vectorDimensions",
    configPath: "agentdSettings.vectorDimensions",
    channel: "focused",
    section: "databases",
  },
  {
    key: "vectorMetric",
    configPath: "agentdSettings.vectorMetric",
    channel: "focused",
    section: "databases",
  },
  {
    key: "graphBackend",
    configPath: "agentdSettings.graphBackend",
    channel: "focused",
    section: "databases",
  },
  {
    key: "graphDsn",
    configPath: "agentdSettings.graphDsn",
    channel: "focused",
    section: "databases",
  },
];

/**
 * Patch (disk-only, restart-required) group keys. Each is the canonical
 * `agentdSettings.serverConfig.<key>` nested object written via configPatch.
 */
const patchGroupKeys: SettingField[] = [
  // Memory stack
  {
    key: "memory",
    configPath: "agentdSettings.serverConfig.memory",
    channel: "patch",
    section: "memory",
  },
  {
    key: "evolvingMemory",
    configPath: "agentdSettings.serverConfig.evolvingMemory",
    channel: "patch",
    section: "memory",
  },
  {
    key: "beliefMemory",
    configPath: "agentdSettings.serverConfig.beliefMemory",
    channel: "patch",
    section: "memory",
  },
  {
    key: "magma",
    configPath: "agentdSettings.serverConfig.magma",
    channel: "patch",
    section: "memory",
  },
  {
    key: "transit",
    configPath: "agentdSettings.serverConfig.transit",
    channel: "patch",
    section: "memory",
  },
  // LLM advanced
  {
    key: "models",
    configPath: "agentdSettings.serverConfig.models",
    channel: "patch",
    section: "llm",
  },
  {
    key: "llmClient",
    configPath: "agentdSettings.serverConfig.llmClient",
    channel: "patch",
    section: "llm",
  },
  // Runtime & tools
  {
    key: "__root",
    configPath: "agentdSettings.serverConfig.__root",
    channel: "patch",
    section: "runtime",
  },
  {
    key: "projects",
    configPath: "agentdSettings.serverConfig.projects",
    channel: "patch",
    section: "runtime",
  },
  {
    key: "harness",
    configPath: "agentdSettings.serverConfig.harness",
    channel: "patch",
    section: "runtime",
  },
  {
    key: "codeQA",
    configPath: "agentdSettings.serverConfig.codeQA",
    channel: "patch",
    section: "runtime",
  },
  {
    key: "tokenization",
    configPath: "agentdSettings.serverConfig.tokenization",
    channel: "patch",
    section: "runtime",
  },
  {
    key: "imageTool",
    configPath: "agentdSettings.serverConfig.imageTool",
    channel: "patch",
    section: "runtime",
  },
  // Execution policy
  {
    key: "exec",
    configPath: "agentdSettings.serverConfig.exec",
    channel: "patch",
    section: "timeouts",
  },
  // Archaeology
  {
    key: "archaeology",
    configPath: "agentdSettings.serverConfig.archaeology",
    channel: "patch",
    section: "archaeology",
  },
  // Integrations
  {
    key: "auth",
    configPath: "agentdSettings.serverConfig.auth",
    channel: "patch",
    section: "integrations",
  },
  {
    key: "tts",
    configPath: "agentdSettings.serverConfig.tts",
    channel: "patch",
    section: "integrations",
  },
  {
    key: "stt",
    configPath: "agentdSettings.serverConfig.stt",
    channel: "patch",
    section: "integrations",
  },
  {
    key: "mcp",
    configPath: "agentdSettings.serverConfig.mcp",
    channel: "patch",
    section: "integrations",
  },
];

export const fieldRegistry: SettingField[] = [
  ...focusedFields,
  ...patchGroupKeys,
];

export function fieldsForChannel(channel: WriteChannel): SettingField[] {
  return fieldRegistry.filter((field) => field.channel === channel);
}

export function focusedFieldKeys(): string[] {
  return fieldsForChannel("focused").map((field) => field.key);
}

export function patchFieldKeys(): string[] {
  return fieldsForChannel("patch").map((field) => field.key);
}

/**
 * Returns any key that is registered on more than one write channel. A key may
 * legitimately appear across sections, but never across channels.
 */
export function channelOverlaps(): string[] {
  const focused = new Set(focusedFieldKeys());
  const patch = new Set(patchFieldKeys());
  return [...focused].filter((key) => patch.has(key));
}
