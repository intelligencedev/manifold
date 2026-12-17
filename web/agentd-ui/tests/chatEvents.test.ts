import { describe, expect, it } from "vitest";
import fixture from "./fixtures/chat-events.json";
import { extractEventPayload } from "@/api/chatFrames";
import {
  chatEventSequence,
  narrowChatEvent,
  requestTokenEstimatesFrom,
  type ChatStreamEvent,
} from "@/api/chatEvents";

function frame(value: unknown) {
  return narrowChatEvent(JSON.parse(JSON.stringify(value)));
}

describe("narrowChatEvent: request token estimates", () => {
  it.each([
    ["absent object", {}, undefined],
    ["empty object", { request_token_estimates: {} }, undefined],
    ["null", { request_token_estimates: null }, undefined],
    ["array", { request_token_estimates: [1, 2] }, undefined],
    [
      "all zero",
      {
        request_token_estimates: {
          images: 0,
          tool_schemas: 0,
          tool_arguments: 0,
          fresh_tool_results: 0,
          replayed_tool_results: 0,
          saved_tool_result_tokens: 0,
        },
      },
      {
        images: 0,
        tool_schemas: 0,
        tool_arguments: 0,
        fresh_tool_results: 0,
        replayed_tool_results: 0,
        saved_tool_result_tokens: 0,
      },
    ],
    [
      "some missing, some invalid",
      {
        request_token_estimates: {
          images: 0,
          tool_schemas: -5,
          fresh_tool_results: "invalid",
          replayed_tool_results: 1.5,
          future: 8,
        },
      },
      { images: 0 },
    ],
  ])("%s", (_name, extra, expected) => {
    const event = frame({ type: "context_metrics", ...extra });
    expect(event?.type).toBe("context_metrics");
    if (event?.type !== "context_metrics") return;
    expect(event.request_token_estimates).toEqual(expected);
    if (expected === undefined) {
      expect(event).not.toHaveProperty("request_token_estimates");
    }
  });

  it("does not fill absent estimate fields with zero", () => {
    expect(requestTokenEstimatesFrom({ images: 3 })).toEqual({ images: 3 });
    expect(requestTokenEstimatesFrom({ images: 3 })).not.toHaveProperty(
      "tool_schemas",
    );
  });
});

describe("narrowChatEvent: required fields per kind", () => {
  it.each([
    ["delta without data", { type: "delta" }],
    ["delta with boolean data", { type: "delta", data: false }],
    ["final with numeric data", { type: "final", data: 1 }],
    ["rollback with fractional count", { type: "delta_rollback", count: 2.5 }],
    ["rollback with negative count", { type: "delta_rollback", count: -1 }],
    ["run_started without run id", { type: "run_started" }],
    ["run_started with blank run id", { type: "run_started", run_id: "  " }],
    ["negative sequence", { type: "final", data: "ok", sequence: -3 }],
    ["string sequence", { type: "delta", data: "x", sequence: "4" }],
    ["missing type", { data: "x" }],
    ["empty type", { type: "" }],
    ["overlong type", { type: "x".repeat(81) }],
    ["array payload", [{ type: "delta", data: "x" }]],
    ["null payload", null],
  ])("drops %s", (_name, value) => {
    expect(frame(value)).toBeNull();
  });
});

describe("narrowChatEvent: optional fields", () => {
  it("removes optional fields of the wrong type and keeps the frame", () => {
    const event = frame({
      type: "tool_result",
      tool_id: 7,
      tool_name: "read_file",
      args: { path: "x" },
      data: "ok",
      run_id: 12,
    });
    expect(event).toEqual({
      type: "tool_result",
      tool_name: "read_file",
      data: "ok",
    });
  });

  it("keeps compatible unknown fields on known kinds", () => {
    const event = frame({
      type: "summary",
      committed: true,
      input_tokens: 3400,
      input_tokens_after: 87,
    });
    expect(event).toMatchObject({ committed: true, input_tokens_after: 87 });
  });

  it.each([
    [
      "memory_context",
      { lanes: [1], truncated: "yes", data: "m" },
      { data: "m" },
    ],
    [
      "skill_state",
      { step: "1", state: [], patch: { a: 1 }, done: 1 },
      { patch: { a: 1 } },
    ],
    [
      "input_request",
      { request_id: "r", question: "q?", choices: "a,b", depth: "2" },
      { request_id: "r", question: "q?" },
    ],
    [
      "agent_tool_start",
      { call_id: "c", depth: Number.NaN, args: 4, tool_title: "Read" },
      { call_id: "c", tool_title: "Read" },
    ],
    ["image", { url: 3, name: "cat.png" }, { name: "cat.png" }],
    ["tts_audio", { url: "/a.wav", bytes: -1 }, { url: "/a.wav" }],
    ["error", { data: { message: "x" }, error: "boom" }, { error: "boom" }],
  ])("%s keeps only typed fields", (type, extra, expected) => {
    // NaN does not survive JSON, so narrow the object directly.
    const event = narrowChatEvent({ type, ...extra });
    expect(event).toEqual({ type, ...expected });
  });
});

describe("narrowChatEvent: future kinds", () => {
  it("reduces an unknown kind to its kind and sequence", () => {
    expect(
      extractEventPayload(
        'data: {"type":"future_event","extra":true,"sequence":3}',
      ),
    ).toEqual({ type: "unrecognized", kind: "future_event", sequence: 3 });
    expect(frame({ type: "llm_request", payload: { a: 1 } })).toEqual({
      type: "unrecognized",
      kind: "llm_request",
    });
  });

  it("does not let a server frame impersonate the unrecognized kind", () => {
    expect(frame({ type: "unrecognized", kind: "delta", data: "x" })).toEqual({
      type: "unrecognized",
      kind: "unrecognized",
    });
  });
});

describe("chatEventSequence", () => {
  it.each<[ChatStreamEvent | { sequence?: unknown }, number]>([
    [{ sequence: 4 }, 4],
    [{ sequence: 0 }, 0],
    [{}, 0],
    [{ sequence: "5" }, 0],
  ])("%j -> %d", (event, expected) => {
    expect(chatEventSequence(event)).toBe(expected);
  });
});

it("accepts every frame of the shared fixture", () => {
  for (const value of fixture) {
    const event = frame(value);
    expect(event).toEqual(value);
  }
});
