// Pure transformations behind the chat activity panels: delegated-agent
// activity items, the cockpit timeline and the context-window legend. No Vue,
// no store access; the composable feeds in current values and a clock.
import type {
  AgentThread,
  ChatContextMetricSegmentKind,
  ChatContextMetrics,
  ChatMessage,
} from "@/types/chat";

export type ActivityStatus = "running" | "done" | "stopped" | "error" | "idle";
export type SpecialistActivityItem = {
  id: string;
  assistantMessageId?: string;
  callId?: string;
  parentCallId?: string;
  name: string;
  team?: string;
  model: string;
  status: ActivityStatus;
  statusLabel: string;
  description: string;
  initials: string;
  thoughtSummaries: string[];
  response: string;
  toolEntries: AgentThread["entries"];
  error: string;
  startedAt: string;
  finishedAt?: string;
  updatedAt: number;
  depth: number;
  isOrchestrator: boolean;
};
export type CockpitTimelineTick = {
  id: string;
  label: string;
  position: string;
};
export type CockpitTimelineSegment = {
  id: string;
  label: string;
  status: ActivityStatus;
  left: string;
  width: string;
  durationLabel: string;
};
export type CockpitTimelineLane = {
  id: string;
  name: string;
  status: ActivityStatus;
  statusLabel: string;
  segments: CockpitTimelineSegment[];
};
export type CockpitContextSegmentKind =
  | ChatContextMetricSegmentKind
  | "other"
  | "remaining";
export type CockpitContextSegment = {
  id: CockpitContextSegmentKind;
  kind: CockpitContextSegmentKind;
  label: string;
  tokens: number;
  tokenLabel: string;
  percent: number;
  percentLabel: string;
  color: string;
};

export const COCKPIT_TIMELINE_TICK_MS = 5_000;
const COCKPIT_TIMELINE_MIN_WINDOW_MS = 30_000;
const COCKPIT_TIMELINE_MAX_LANES = 5;

const CONTEXT_SEGMENT_ORDER: CockpitContextSegmentKind[] = [
  "system",
  "summary",
  "history",
  "user",
  "memory",
  "tools",
  "assistant",
  "other",
];
const CONTEXT_SEGMENT_LABELS: Record<CockpitContextSegmentKind, string> = {
  system: "System",
  history: "History",
  user: "User",
  memory: "Memory",
  tools: "Tools",
  summary: "Summary",
  assistant: "Response",
  other: "Other",
  remaining: "Remaining",
};
const CONTEXT_SEGMENT_COLORS: Record<CockpitContextSegmentKind, string> = {
  system: "rgb(var(--color-subtle-foreground) / 0.72)",
  history: "rgb(var(--color-accent) / 0.82)",
  user: "rgb(var(--color-success) / 0.92)",
  memory: "rgb(var(--color-warning) / 0.94)",
  tools: "rgb(var(--color-info) / 0.92)",
  summary: "rgb(176 185 202 / 0.92)",
  assistant: "rgb(var(--color-live) / 0.9)",
  other: "rgb(var(--color-accent) / 0.86)",
  remaining: "rgb(var(--color-border) / 0.54)",
};
const EMPTY_CONTEXT_GRADIENT =
  "conic-gradient(rgb(var(--color-border) / 0.54) 0deg 360deg)";

export function safeTimestampMs(value?: string) {
  if (!value) return 0;
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? ms : 0;
}

export function formatDuration(ms: number) {
  const clamped = Math.max(0, ms);
  const seconds = clamped / 1000;
  if (seconds < 60) return `${seconds.toFixed(1)}s`;
  const minutes = Math.floor(seconds / 60);
  const secs = Math.floor(seconds % 60);
  return `${minutes}:${String(secs).padStart(2, "0")}`;
}

export function snippet(content: string, maxLength = 80) {
  if (!content) return "";
  const trimmed = content.replace(/\s+/g, " ").trim();
  const safeLength = Math.max(4, maxLength);
  return trimmed.length > safeLength
    ? `${trimmed.slice(0, safeLength - 3)}...`
    : trimmed;
}

export function findLast<T>(
  items: T[],
  predicate: (item: T) => boolean,
): T | null {
  for (let i = items.length - 1; i >= 0; i -= 1) {
    if (predicate(items[i])) return items[i];
  }
  return null;
}

export function activityStateLabel(state: ActivityStatus) {
  switch (state) {
    case "running":
      return "Live";
    case "done":
      return "Complete";
    case "stopped":
      return "Stopped";
    case "error":
      return "Error";
    default:
      return "Ready";
  }
}

export function initialsForName(name: string) {
  const parts = (name || "Agent").split(/[\s_-]+/).filter(Boolean);
  if (!parts.length) return "?";
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return `${parts[0][0]}${parts[1][0]}`.toUpperCase();
}

function agentThreadTimestamp(thread: AgentThread) {
  const lastEntry = thread.entries[thread.entries.length - 1];
  const stamp = lastEntry?.createdAt || thread.finishedAt || thread.startedAt;
  return safeTimestampMs(stamp);
}

export function activityDescriptionForThread(thread: AgentThread) {
  const latestEntry = thread.entries[thread.entries.length - 1];
  if (thread.error) return thread.error;
  if (latestEntry?.type === "tool") {
    return latestEntry.title ? `Tool: ${latestEntry.title}` : "Using a tool";
  }
  const latestThought =
    thread.thoughtSummaries[thread.thoughtSummaries.length - 1];
  if (latestThought) return snippet(latestThought, 96);
  if (thread.content) return snippet(thread.content, 96);
  if (thread.prompt) return snippet(thread.prompt, 96);
  return thread.status === "running" ? "Working" : "No details yet";
}

export function activityItemFromThread(
  thread: AgentThread,
): SpecialistActivityItem {
  const name = (thread.agent || "Delegated agent").trim() || "Delegated agent";
  const status = thread.status as ActivityStatus;
  const team = (thread.team || "").trim() || undefined;
  return {
    assistantMessageId: thread.assistantMessageId,
    callId: thread.callId,
    parentCallId: thread.parentCallId,
    id: [thread.assistantMessageId, thread.callId].filter(Boolean).join(":"),
    name,
    team,
    model: (thread.model || "").trim(),
    status,
    statusLabel: activityStateLabel(status),
    description: activityDescriptionForThread(thread),
    initials: initialsForName(name),
    thoughtSummaries: thread.thoughtSummaries || [],
    response: thread.content || "",
    toolEntries: thread.entries.filter((entry) => entry.type === "tool"),
    error: thread.error || "",
    startedAt: thread.startedAt,
    finishedAt: thread.finishedAt,
    updatedAt: agentThreadTimestamp(thread),
    depth: thread.depth,
    isOrchestrator: false,
  };
}

/** The coordinating assistant shown alongside its delegated agents. */
export function orchestratorActivityItem(input: {
  agentName: string;
  agentModel: string;
  teamName?: string;
  assistant: ChatMessage | null;
  streaming: boolean;
  thoughtSummaries: string[];
  elapsedMs: number;
  now: number;
}): SpecialistActivityItem {
  const { agentName, agentModel, assistant, thoughtSummaries, now } = input;
  // A reply the user stopped is not a failure, even though it carries the
  // "Generation stopped" notice in its error field.
  const status: ActivityStatus = assistant?.stopped
    ? "stopped"
    : assistant?.error
      ? "error"
      : input.streaming
        ? "running"
        : assistant?.content
          ? "done"
          : "idle";
  const latestThought = thoughtSummaries[thoughtSummaries.length - 1];
  const startMs = assistant ? safeTimestampMs(assistant.createdAt) || now : now;
  const endMs =
    assistant &&
    status !== "running" &&
    status !== "idle" &&
    input.elapsedMs > 0
      ? startMs + input.elapsedMs
      : undefined;
  return {
    id: "orchestrator",
    name: agentName || "orchestrator",
    team: input.teamName,
    model: agentModel || "",
    status,
    statusLabel: activityStateLabel(status),
    description: latestThought
      ? snippet(latestThought, 96)
      : assistant?.content
        ? snippet(assistant.content, 96)
        : status === "running"
          ? "Coordinating response"
          : "Ready",
    initials: initialsForName(agentName || "orchestrator"),
    thoughtSummaries,
    response: assistant?.content || "",
    toolEntries: (assistant?.activityToolEntries || []).filter(
      (entry) => entry.type === "tool",
    ),
    error: assistant?.error || "",
    startedAt: new Date(startMs).toISOString(),
    finishedAt: endMs ? new Date(endMs).toISOString() : undefined,
    updatedAt: status === "running" ? now : (endMs ?? startMs),
    depth: 0,
    isOrchestrator: true,
  };
}

/** Running items first, then most recently updated. Sorts in place. */
export function sortActivityItems(items: SpecialistActivityItem[]) {
  return items.sort((a, b) => {
    if (a.status === "running" && b.status !== "running") return -1;
    if (a.status !== "running" && b.status === "running") return 1;
    return b.updatedAt - a.updatedAt;
  });
}

export function activityStartMs(item: SpecialistActivityItem, now: number) {
  return safeTimestampMs(item.startedAt) || item.updatedAt || now;
}

function activityEndMs(
  item: SpecialistActivityItem,
  fallbackEndMs: number,
  now: number,
) {
  const start = activityStartMs(item, now);
  if (item.finishedAt) {
    const finished = safeTimestampMs(item.finishedAt);
    if (finished) return Math.max(start, finished);
  }
  if (item.status === "running") return Math.max(start, fallbackEndMs);
  return Math.max(start, fallbackEndMs, item.updatedAt || 0);
}

function timelineFallbackEndMs(item: SpecialistActivityItem, now: number) {
  if (item.status === "running") return now;
  const latestEntry = Math.max(
    0,
    ...item.toolEntries.map((entry) => safeTimestampMs(entry.createdAt)),
  );
  return Math.max(latestEntry, item.updatedAt || 0);
}

function roundedTimelineStart(ms: number) {
  return Math.floor(ms / COCKPIT_TIMELINE_TICK_MS) * COCKPIT_TIMELINE_TICK_MS;
}

function formatTimelineOffset(ms: number) {
  const totalSeconds = Math.max(0, Math.round(ms / 1000));
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

function percentBetween(value: number, start: number, span: number) {
  if (span <= 0) return "0%";
  const pct = Math.min(100, Math.max(0, ((value - start) / span) * 100));
  return `${pct.toFixed(2)}%`;
}

/** The earliest-started items, at most five, in start order. */
export function timelineItems(items: SpecialistActivityItem[], now: number) {
  return [...items]
    .sort((a, b) => activityStartMs(a, now) - activityStartMs(b, now))
    .slice(0, COCKPIT_TIMELINE_MAX_LANES);
}

function timelineWindow(items: SpecialistActivityItem[], now: number) {
  if (!items.length) {
    return {
      startMs: roundedTimelineStart(now),
      spanMs: COCKPIT_TIMELINE_MIN_WINDOW_MS,
      stepMs: COCKPIT_TIMELINE_TICK_MS,
    };
  }
  const earliest = Math.min(...items.map((item) => activityStartMs(item, now)));
  const startMs = roundedTimelineStart(earliest);
  const latest = Math.max(
    ...items.map((item) =>
      activityEndMs(item, timelineFallbackEndMs(item, now), now),
    ),
  );
  const rawSpan = Math.max(
    COCKPIT_TIMELINE_MIN_WINDOW_MS,
    latest - startMs + COCKPIT_TIMELINE_TICK_MS,
  );
  const stepMs =
    Math.ceil(rawSpan / 6 / COCKPIT_TIMELINE_TICK_MS) *
    COCKPIT_TIMELINE_TICK_MS;
  return { startMs, spanMs: stepMs * 6, stepMs };
}

/** Seven evenly spaced ticks and one lane per item for the given clock. */
export function cockpitTimeline(
  items: SpecialistActivityItem[],
  now: number,
): { ticks: CockpitTimelineTick[]; lanes: CockpitTimelineLane[] } {
  const window = timelineWindow(items, now);
  const ticks = Array.from({ length: 7 }, (_, index) => {
    const offset = index * window.stepMs;
    return {
      id: String(index),
      label: formatTimelineOffset(offset),
      position: percentBetween(
        window.startMs + offset,
        window.startMs,
        window.spanMs,
      ),
    };
  });
  const lanes = items.map((item) => {
    const start = activityStartMs(item, now);
    const end = activityEndMs(item, timelineFallbackEndMs(item, now), now);
    const durationPercent = Math.max(
      2.6,
      ((Math.max(end, start + 800) - start) / window.spanMs) * 100,
    );
    return {
      id: item.id,
      name: item.name,
      status: item.status,
      statusLabel: item.statusLabel,
      segments: [
        {
          id: `${item.id}:activity`,
          label: `${item.name} ${item.statusLabel} ${formatDuration(end - start)}`,
          status: item.status,
          left: percentBetween(start, window.startMs, window.spanMs),
          width: `${Math.min(100, durationPercent).toFixed(2)}%`,
          durationLabel: formatDuration(end - start),
        },
      ],
    };
  });
  return { ticks, lanes };
}

function contextLegendSegment(
  kind: CockpitContextSegmentKind,
  tokens: number,
  contextWindow: number,
): CockpitContextSegment {
  const percent = contextWindow > 0 ? (tokens / contextWindow) * 100 : 0;
  return {
    id: kind,
    kind,
    label: CONTEXT_SEGMENT_LABELS[kind],
    tokens,
    tokenLabel: tokens.toLocaleString(),
    percent,
    percentLabel: `${percent >= 10 ? percent.toFixed(0) : percent.toFixed(1)}%`,
    color: CONTEXT_SEGMENT_COLORS[kind],
  };
}

export function contextPercent(metrics?: ChatContextMetrics) {
  if (!metrics?.contextWindow) return 0;
  return Math.min(
    100,
    Math.round((metrics.inputTokens / metrics.contextWindow) * 100),
  );
}

export function contextLabel(metrics?: ChatContextMetrics) {
  if (!metrics?.contextWindow) return "Unknown";
  return `${metrics.inputTokens.toLocaleString()} / ${metrics.contextWindow.toLocaleString()}`;
}

/**
 * Segments in a fixed order, then the unused remainder. Input tokens the
 * server did not attribute to a segment are shown as "Other".
 */
export function contextLegend(
  metrics?: ChatContextMetrics,
): CockpitContextSegment[] {
  if (!metrics?.contextWindow) return [];
  const totals = new Map<CockpitContextSegmentKind, number>();
  for (const segment of metrics.segments) {
    if (segment.tokens <= 0) continue;
    totals.set(segment.kind, (totals.get(segment.kind) ?? 0) + segment.tokens);
  }
  const segmentedTokens = Array.from(totals.values()).reduce(
    (sum, tokens) => sum + tokens,
    0,
  );
  const unsegmentedTokens = Math.max(0, metrics.inputTokens - segmentedTokens);
  if (unsegmentedTokens > 0) totals.set("other", unsegmentedTokens);

  const legend = CONTEXT_SEGMENT_ORDER.flatMap((kind) => {
    const tokens = totals.get(kind) ?? 0;
    if (tokens <= 0) return [];
    return [contextLegendSegment(kind, tokens, metrics.contextWindow)];
  });
  const remainingTokens = Math.max(
    0,
    metrics.contextWindow - metrics.inputTokens,
  );
  if (remainingTokens > 0) {
    legend.push(
      contextLegendSegment("remaining", remainingTokens, metrics.contextWindow),
    );
  }
  return legend;
}

export function contextGradient(
  metrics: ChatContextMetrics | undefined,
  legend: CockpitContextSegment[],
) {
  if (!metrics?.contextWindow) return EMPTY_CONTEXT_GRADIENT;
  let cursor = 0;
  const stops: string[] = [];
  for (const segment of legend) {
    const end = Math.min(
      360,
      cursor + (segment.tokens / metrics.contextWindow) * 360,
    );
    if (end <= cursor) continue;
    stops.push(`${segment.color} ${cursor.toFixed(2)}deg ${end.toFixed(2)}deg`);
    cursor = end;
    if (cursor >= 360) break;
  }
  if (!stops.length) return EMPTY_CONTEXT_GRADIENT;
  return `conic-gradient(${stops.join(", ")})`;
}

export function contextTitle(
  metrics: ChatContextMetrics | undefined,
  legend: CockpitContextSegment[],
) {
  if (!metrics) return "No context metrics yet";
  const lines = [
    `Context: ${metrics.inputTokens.toLocaleString()} / ${metrics.contextWindow.toLocaleString()} tokens`,
  ];
  for (const segment of legend) {
    lines.push(
      `${segment.label}: ${segment.tokenLabel} (${segment.percentLabel})`,
    );
  }
  return lines.join("\n");
}

/** "2 lanes · 1,200 tokens · truncated" for the memory context pill. */
export function memoryContextPillMeta(message: ChatMessage) {
  const context = message.memoryContext;
  if (!context) return "";
  const parts: string[] = [];
  const laneCount = context.lanes
    ? Object.values(context.lanes).filter(
        (lane) => lane.returned || (lane.items ?? 0) > 0,
      ).length
    : 0;
  if (laneCount > 0) {
    parts.push(`${laneCount} ${laneCount === 1 ? "lane" : "lanes"}`);
  }
  if (context.tokenEstimate && context.tokenEstimate > 0) {
    parts.push(`${context.tokenEstimate.toLocaleString()} tokens`);
  }
  if (context.truncated) parts.push("truncated");
  return parts.join(" · ");
}
