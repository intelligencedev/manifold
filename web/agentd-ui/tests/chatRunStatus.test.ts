import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { narrowChatEvent } from "@/api/chatEvents";
import {
  RUN_STALL_AFTER_MS,
  formatIdle,
  runFailureFromEvent,
  runStalledForMs,
  runStateDetail,
  runStateLabel,
  runStatusFromEvent,
  suggestsOtherModel,
} from "@/lib/chat/runStatus";
import { createChatStoreState } from "@/stores/chatStoreState";
import { handleStreamEvent } from "@/stores/chatStreamEvents";
import type { ChatMessage } from "@/types/chat";

const streamId = "stream-1";
const sessionId = "session-1";
const assistantId = "assistant-1";
const start = Date.parse("2026-12-18T10:00:00.000Z");

function makeStreamingState() {
  const state = createChatStoreState();
  state.setStreamingState(sessionId, {
    streamId,
    runId: "run-1",
    controller: undefined,
  } as never);
  state.setMessages(sessionId, [
    {
      id: assistantId,
      role: "assistant",
      content: "",
      createdAt: "2026-12-18T10:00:00.000Z",
      streaming: true,
    },
  ]);
  return state;
}

function feed(state: ReturnType<typeof createChatStoreState>, event: object) {
  const narrowed = narrowChatEvent(JSON.parse(JSON.stringify(event)));
  expect(narrowed).not.toBeNull();
  handleStreamEvent(
    state,
    { invalidateQueries: () => {} },
    narrowed as never,
    sessionId,
    assistantId,
    streamId,
  );
}

function assistant(state: ReturnType<typeof createChatStoreState>) {
  return state.messagesBySession.value[sessionId][0];
}

function message(extra: Partial<ChatMessage>): ChatMessage {
  return {
    id: "m",
    role: "assistant",
    content: "",
    createdAt: "2026-12-18T10:00:00.000Z",
    streaming: true,
    ...extra,
  };
}

describe("run state labels", () => {
  it.each([
    ["waiting_provider", {}, "Waiting for provider"],
    ["reasoning", {}, "Reasoning"],
    ["generating_text", {}, "Generating response"],
    ["generating_tool_arguments", {}, "Generating tool arguments"],
    [
      "recovering_output_limit",
      { try: 2, max_tries: 3 },
      "Recovering from output limit (attempt 2 of 3)",
    ],
    ["retrying", { try: 3 }, "Retrying inference (attempt 3)"],
    ["paused_sleep", {}, "Paused due to system sleep"],
    ["reclaimed", {}, "Waiting to resume after an interruption"],
    ["recovery_exhausted", {}, "Recovery exhausted"],
  ])("%s", (phase, fields, label) => {
    const runStatus = runStatusFromEvent({ phase, ...fields }, start);
    expect(runStatus).toBeDefined();
    expect(runStateLabel(message({ runStatus }))).toBe(label);
  });

  it("shows a running tool and a pending question over the model phase", () => {
    const runStatus = runStatusFromEvent({ phase: "waiting_provider" }, start);
    expect(
      runStateLabel(
        message({
          runStatus,
          responseParts: [
            { id: "t", type: "tool", title: "run", status: "running" },
          ] as never,
        }),
      ),
    ).toBe("Executing tool");
    expect(
      runStateLabel(
        message({
          runStatus,
          inputRequests: [{ status: "pending" }] as never,
        }),
      ),
    ).toBe("Waiting for user input");
  });

  it("keeps a sleep pause visible while a tool is still marked running", () => {
    const runStatus = runStatusFromEvent({ phase: "paused_sleep" }, start);
    expect(
      runStateLabel(
        message({
          runStatus,
          responseParts: [
            { id: "t", type: "tool", title: "run", status: "running" },
          ] as never,
        }),
      ),
    ).toBe("Paused due to system sleep");
  });

  it("ignores a phase it does not know and falls back to Working", () => {
    expect(runStatusFromEvent({ phase: "future_phase" })).toBeUndefined();
    expect(runStateLabel(message({}))).toBe("Working");
  });

  it("explains a recovery without showing any model content", () => {
    const runStatus = runStatusFromEvent({
      phase: "recovering_output_limit",
      kind: "reasoning",
      strategy: "reduce_reasoning",
    });
    expect(runStateDetail(message({ runStatus }))).toBe(
      "The model ran out of output while reasoning. Trying again with a different approach: less reasoning.",
    );
  });
});

describe("stall detection", () => {
  it("measures time since progress, not elapsed time", () => {
    const active = message({ lastProgressAt: start });
    expect(runStalledForMs(active, start + RUN_STALL_AFTER_MS - 1)).toBe(0);
    expect(runStalledForMs(active, start + RUN_STALL_AFTER_MS)).toBe(
      RUN_STALL_AFTER_MS,
    );
  });

  it.each([
    ["finished", { streaming: false }],
    [
      "paused for sleep",
      { runStatus: { phase: "paused_sleep" as const, at: start } },
    ],
    ["waiting for the user", { inputRequests: [{ status: "pending" }] }],
    [
      "running a tool",
      { responseParts: [{ type: "tool", status: "running" }] },
    ],
  ])("is not a stall when %s", (_name, extra) => {
    const idle = message({ lastProgressAt: start, ...(extra as object) });
    expect(runStalledForMs(idle, start + 10 * RUN_STALL_AFTER_MS)).toBe(0);
  });

  it("formats idle time in whole units", () => {
    expect(formatIdle(95_000)).toBe("1 min");
    expect(formatIdle(45_000)).toBe("45s");
    expect(formatIdle(3_900_000)).toBe("1 h 5 min");
  });
});

describe("run_status stream events", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(start);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("tracks the phase and counts only real output as progress", () => {
    const state = makeStreamingState();
    feed(state, { type: "delta", data: "hello" });
    expect(assistant(state).lastProgressAt).toBe(start);

    vi.setSystemTime(start + 60_000);
    feed(state, {
      type: "run_status",
      phase: "recovering_output_limit",
      try: 2,
      max_tries: 3,
      kind: "tool_arguments",
      strategy: "split_tool_calls",
    });
    expect(assistant(state).runStatus).toMatchObject({
      phase: "recovering_output_limit",
      try: 2,
      maxTries: 3,
      kind: "tool_arguments",
      strategy: "split_tool_calls",
    });
    expect(assistant(state).lastProgressAt).toBe(start);

    feed(state, { type: "run_status", phase: "reasoning" });
    expect(assistant(state).lastProgressAt).toBe(start);

    vi.setSystemTime(start + 120_000);
    feed(state, { type: "delta", data: " again" });
    expect(assistant(state).lastProgressAt).toBe(start + 120_000);
  });

  it("does not report a stall for the time spent asleep", () => {
    const state = makeStreamingState();
    feed(state, { type: "delta", data: "hello" });
    feed(state, {
      type: "run_status",
      phase: "paused_sleep",
      reason: "system_sleep",
    });
    const asleep = start + 8 * 60 * 60 * 1000;
    expect(runStalledForMs(assistant(state), asleep)).toBe(0);
    expect(runStateLabel(assistant(state))).toBe("Paused due to system sleep");

    vi.setSystemTime(asleep);
    feed(state, { type: "run_status", phase: "waiting_provider" });
    expect(runStalledForMs(assistant(state), asleep + 1000)).toBe(0);
    expect(runStateLabel(assistant(state))).toBe("Waiting for provider");
  });

  it("drops a status frame without a phase and keeps unknown phases inert", () => {
    expect(narrowChatEvent({ type: "run_status" })).toBeNull();
    const state = makeStreamingState();
    feed(state, { type: "run_status", phase: "future_phase" });
    expect(assistant(state).runStatus).toBeUndefined();
  });

  it("keeps the classified cause of an exhausted recovery", () => {
    const state = makeStreamingState();
    feed(state, { type: "run_status", phase: "recovery_exhausted" });
    feed(state, {
      type: "error",
      data: "(error) The model reached the provider's output limit 3 times",
      code: "recovery_exhausted",
      reason: "output_limit",
      kind: "reasoning",
      tries: 3,
    });
    const failed = assistant(state);
    expect(failed.streaming).toBe(false);
    expect(failed.runStatus).toBeUndefined();
    expect(failed.runFailure).toEqual({
      code: "recovery_exhausted",
      reason: "output_limit",
      kind: "reasoning",
      tries: 3,
    });
    expect(suggestsOtherModel(failed)).toBe(true);
  });

  it("leaves an ordinary error unclassified", () => {
    const state = makeStreamingState();
    feed(state, { type: "error", data: "(error) boom" });
    expect(assistant(state).runFailure).toBeUndefined();
    expect(suggestsOtherModel(assistant(state))).toBe(false);
  });
});

describe("runFailureFromEvent", () => {
  it("does not suggest another model for repeated interruptions", () => {
    const runFailure = runFailureFromEvent({
      code: "recovery_exhausted",
      reason: "interrupted",
      tries: 4,
    });
    expect(suggestsOtherModel(message({ runFailure }))).toBe(false);
  });
});
