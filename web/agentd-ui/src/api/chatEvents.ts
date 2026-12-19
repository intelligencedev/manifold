import type { RequestTokenEstimates } from "@/types/chat";

// Typed chat stream events. Frames arrive as unknown JSON; narrowChatEvent is
// the only place that decides what a frame of each kind may contain. Every
// consumer after it can rely on the declared field types instead of
// re-checking them.
//
// Rules applied at this boundary:
// - A frame without a usable type, or with an invalid sequence, is dropped.
// - A known kind missing a field it cannot work without is dropped.
// - An optional known field with the wrong type is removed; the frame stays.
// - Unknown fields are kept untouched so newer servers stay compatible.
// - An unknown kind becomes an "unrecognized" event that carries only its
//   kind and sequence, so the durable cursor still advances past it.

/** Fields every frame may carry. */
interface ChatEventBase {
  sequence?: number;
  run_id?: string;
  session_id?: string;
  created_at?: string;
  [extra: string]: unknown;
}

export interface ChatTextEvent extends ChatEventBase {
  type: "delta";
  data: string;
}

export interface ChatFinalEvent extends ChatEventBase {
  type: "final";
  data: string;
  durationMs?: number;
  duration_ms?: number;
}

export interface ChatRollbackEvent extends ChatEventBase {
  type: "delta_rollback";
  count: number;
}

export interface ChatThoughtSummaryEvent extends ChatEventBase {
  type: "thought_summary";
  data?: string;
}

export interface ChatRunStartedEvent extends ChatEventBase {
  type: "run_started";
  run_id: string;
}

export interface ChatErrorEvent extends ChatEventBase {
  type: "error";
  data?: string;
  error?: string;
  /** Set when the server classified the failure. */
  code?: string;
  reason?: string;
  kind?: string;
  tries?: number;
}

/** What the run is doing between visible outputs. Carries no content. */
export interface ChatRunStatusEvent extends ChatEventBase {
  type: "run_status";
  phase: string;
  step?: number;
  try?: number;
  max_tries?: number;
  attempt?: number;
  interrupted?: number;
  strategy?: string;
  kind?: string;
  reason?: string;
  at?: string;
}

/** Fields shared by tool frames of the assistant and of delegated agents. */
export interface ChatToolFields {
  tool_id?: string;
  tool_name?: string;
  tool_title?: string;
  title?: string;
  args?: string;
  data?: string;
}

export interface ChatToolEvent extends ChatEventBase, ChatToolFields {
  type: "tool_start" | "tool_result";
}

export interface ChatMediaEvent extends ChatEventBase {
  type: "image" | "video";
  name?: string;
  mime?: string;
  rel_path?: string;
  file_path?: string;
  url?: string;
  data_url?: string;
}

export interface ChatAudioEvent extends ChatEventBase {
  type: "tts_chunk" | "tts_audio";
  title?: string;
  url?: string;
  file_path?: string;
  b64?: string;
  bytes?: number;
}

export interface ChatMemoryContextEvent extends ChatEventBase {
  type: "memory_context";
  data?: string;
  token_estimate?: number;
  truncated?: boolean;
  duration_ms?: number;
  lanes?: Record<string, unknown>;
}

export interface ChatContextMetricsEvent extends ChatEventBase {
  type: "context_metrics";
  phase?: string;
  input_tokens?: number;
  context_window?: number;
  summary_threshold?: number;
  token_budget?: number;
  reserve_tokens?: number;
  message_count?: number;
  summarized_count?: number;
  will_summarize?: boolean;
  segments?: unknown[];
  request_token_estimates?: RequestTokenEstimates;
}

export interface ChatSummaryEvent extends ChatEventBase {
  type: "summary";
  input_tokens?: number;
  token_budget?: number;
  context_window?: number;
  reserve_tokens?: number;
  message_count?: number;
  summarized_count?: number;
}

export interface ChatSkillStateEvent extends ChatEventBase {
  type: "skill_state";
  step?: number;
  version?: number;
  attempts?: number;
  state?: Record<string, unknown>;
  patch?: Record<string, unknown>;
  action?: string;
  done?: boolean;
  diagnostics?: unknown[];
}

export interface ChatInputRequestEvent extends ChatEventBase {
  type: "input_request";
  request_id?: string;
  question?: string;
  reason?: string;
  choices?: unknown[];
  allow_free_text?: boolean;
  multiple?: boolean;
  agent?: string;
  model?: string;
  call_id?: string;
  parent_call_id?: string;
  depth?: number;
}

export interface ChatInputRequestCancelledEvent extends ChatEventBase {
  type: "input_request_cancelled";
  request_id?: string;
  error?: string;
}

export type ChatAgentTraceEventType =
  | "agent_start"
  | "agent_delta"
  | "agent_final"
  | "agent_tool_start"
  | "agent_tool_result"
  | "agent_error"
  | "agent_thought_summary";

export interface ChatAgentTraceEvent extends ChatEventBase, ChatToolFields {
  type: ChatAgentTraceEventType;
  call_id?: string;
  parent_call_id?: string;
  agent?: string;
  team?: string;
  model?: string;
  content?: string;
  error?: string;
  thought_summary?: string;
  depth?: number;
}

/** A kind this UI does not present. Only the cursor needs it. */
export interface ChatUnrecognizedEvent {
  type: "unrecognized";
  kind: string;
  sequence?: number;
}

export type ChatStreamEvent =
  | ChatTextEvent
  | ChatFinalEvent
  | ChatRollbackEvent
  | ChatThoughtSummaryEvent
  | ChatRunStartedEvent
  | ChatErrorEvent
  | ChatRunStatusEvent
  | ChatToolEvent
  | ChatMediaEvent
  | ChatAudioEvent
  | ChatMemoryContextEvent
  | ChatContextMetricsEvent
  | ChatSummaryEvent
  | ChatSkillStateEvent
  | ChatInputRequestEvent
  | ChatInputRequestCancelledEvent
  | ChatAgentTraceEvent
  | ChatUnrecognizedEvent;

export type ChatStreamEventType = ChatStreamEvent["type"];

type FieldKind =
  | "string"
  | "number"
  | "natural"
  | "boolean"
  | "record"
  | "array";
type Schema = {
  required?: Record<string, FieldKind>;
  optional?: Record<string, FieldKind>;
};

const toolFields: Record<string, FieldKind> = {
  tool_id: "string",
  tool_name: "string",
  tool_title: "string",
  title: "string",
  args: "string",
  data: "string",
};

const agentTraceSchema: Schema = {
  optional: {
    ...toolFields,
    call_id: "string",
    parent_call_id: "string",
    agent: "string",
    team: "string",
    model: "string",
    content: "string",
    error: "string",
    thought_summary: "string",
    depth: "number",
  },
};

const schemas: Record<Exclude<ChatStreamEventType, "unrecognized">, Schema> = {
  delta: { required: { data: "string" } },
  final: {
    required: { data: "string" },
    optional: { durationMs: "number", duration_ms: "number" },
  },
  delta_rollback: { required: { count: "natural" } },
  thought_summary: { optional: { data: "string" } },
  run_started: { required: { run_id: "string" } },
  error: {
    optional: {
      data: "string",
      error: "string",
      code: "string",
      reason: "string",
      kind: "string",
      tries: "natural",
    },
  },
  run_status: {
    required: { phase: "string" },
    optional: {
      step: "natural",
      try: "natural",
      max_tries: "natural",
      attempt: "natural",
      interrupted: "natural",
      strategy: "string",
      kind: "string",
      reason: "string",
      at: "string",
    },
  },
  tool_start: { optional: toolFields },
  tool_result: { optional: toolFields },
  image: {
    optional: {
      name: "string",
      mime: "string",
      rel_path: "string",
      file_path: "string",
      url: "string",
      data_url: "string",
    },
  },
  tts_chunk: {
    optional: {
      title: "string",
      url: "string",
      file_path: "string",
      b64: "string",
      bytes: "natural",
    },
  },
  memory_context: {
    optional: {
      data: "string",
      token_estimate: "number",
      truncated: "boolean",
      duration_ms: "number",
      lanes: "record",
    },
  },
  context_metrics: {
    optional: {
      phase: "string",
      input_tokens: "number",
      context_window: "number",
      summary_threshold: "number",
      token_budget: "number",
      reserve_tokens: "number",
      message_count: "number",
      summarized_count: "number",
      will_summarize: "boolean",
      segments: "array",
    },
  },
  summary: {
    optional: {
      input_tokens: "number",
      token_budget: "number",
      context_window: "number",
      reserve_tokens: "number",
      message_count: "number",
      summarized_count: "number",
    },
  },
  skill_state: {
    optional: {
      step: "number",
      version: "number",
      attempts: "number",
      state: "record",
      patch: "record",
      action: "string",
      done: "boolean",
      diagnostics: "array",
    },
  },
  input_request: {
    optional: {
      request_id: "string",
      question: "string",
      reason: "string",
      choices: "array",
      allow_free_text: "boolean",
      multiple: "boolean",
      agent: "string",
      model: "string",
      call_id: "string",
      parent_call_id: "string",
      depth: "number",
    },
  },
  input_request_cancelled: {
    optional: { request_id: "string", error: "string" },
  },
  agent_start: agentTraceSchema,
  agent_delta: agentTraceSchema,
  agent_final: agentTraceSchema,
  agent_tool_start: agentTraceSchema,
  agent_tool_result: agentTraceSchema,
  agent_error: agentTraceSchema,
  agent_thought_summary: agentTraceSchema,
  // Filled below: video and tts_audio share their sibling's fields.
  video: {},
  tts_audio: {},
};
schemas.video = schemas.image;
schemas.tts_audio = schemas.tts_chunk;

const commonFields: Record<string, FieldKind> = {
  run_id: "string",
  session_id: "string",
  created_at: "string",
};

const estimateFields = [
  "images",
  "tool_schemas",
  "tool_arguments",
  "fresh_tool_results",
  "replayed_tool_results",
  "saved_tool_result_tokens",
] as const;

function isNatural(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function matches(kind: FieldKind, value: unknown) {
  switch (kind) {
    case "string":
      return typeof value === "string";
    case "number":
      return typeof value === "number" && Number.isFinite(value);
    case "natural":
      return isNatural(value);
    case "boolean":
      return typeof value === "boolean";
    case "record":
      return isRecord(value);
    case "array":
      return Array.isArray(value);
  }
}

function dropInvalid(
  raw: Record<string, unknown>,
  fields: Record<string, FieldKind> | undefined,
) {
  if (!fields) return;
  for (const [name, kind] of Object.entries(fields)) {
    if (name in raw && !matches(kind, raw[name])) delete raw[name];
  }
}

/** Keeps present, non-negative integer estimates. Zero is a measurement. */
export function requestTokenEstimatesFrom(
  value: unknown,
): RequestTokenEstimates | undefined {
  if (!isRecord(value)) return undefined;
  const accepted: RequestTokenEstimates = {};
  for (const field of estimateFields) {
    if (isNatural(value[field])) accepted[field] = value[field];
  }
  return Object.keys(accepted).length ? accepted : undefined;
}

function isKnownType(
  type: string,
): type is Exclude<ChatStreamEventType, "unrecognized"> {
  return Object.prototype.hasOwnProperty.call(schemas, type);
}

/** Narrows one decoded frame to a typed event, or null when unusable. */
export function narrowChatEvent(value: unknown): ChatStreamEvent | null {
  if (!isRecord(value)) return null;
  const raw = value;
  const type = raw.type;
  if (typeof type !== "string" || !type || type.length > 80) return null;
  if (raw.sequence !== undefined && !isNatural(raw.sequence)) return null;
  if (!isKnownType(type)) {
    const unknown: ChatUnrecognizedEvent = { type: "unrecognized", kind: type };
    if (raw.sequence !== undefined) unknown.sequence = raw.sequence;
    return unknown;
  }
  const schema = schemas[type];
  for (const [name, kind] of Object.entries(schema.required || {})) {
    if (!matches(kind, raw[name])) return null;
  }
  if (type === "run_started" && !(raw.run_id as string).trim()) return null;
  dropInvalid(raw, commonFields);
  dropInvalid(raw, schema.optional);
  if (type === "context_metrics") {
    const estimates = requestTokenEstimatesFrom(raw.request_token_estimates);
    delete raw.request_token_estimates;
    if (estimates) raw.request_token_estimates = estimates;
  }
  return raw as unknown as ChatStreamEvent;
}

/** A positive durable sequence, or 0 when the frame has none. */
export function chatEventSequence(event: { sequence?: unknown }) {
  const value = event.sequence;
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0
    ? value
    : 0;
}
