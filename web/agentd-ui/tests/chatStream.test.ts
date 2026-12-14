import { describe, expect, it, vi } from "vitest";
import {
  extractEventPayload,
  startChatRun,
  streamAgentRun,
  streamAgentVisionRun,
  type ChatStreamEvent,
} from "@/api/chat";

const encoder = new TextEncoder();

function makeSSEStream(chunks: string[]) {
  return new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) {
        controller.enqueue(encoder.encode(chunk));
      }
      controller.close();
    },
  });
}

function makeStartRunResponse(runId = "run-1", sessionId = "abc") {
  return new Response(
    JSON.stringify({
      run_id: runId,
      session_id: sessionId,
      user_message_id: "user-1",
      assistant_message_id: "assistant-1",
      status: "running",
    }),
    {
      status: 200,
      headers: { "Content-Type": "application/json" },
    },
  );
}

describe("extractEventPayload", () => {
  it("parses a simple SSE payload", () => {
    const raw = 'data: {"type":"delta","data":"hi"}';
    const event = extractEventPayload(raw);
    expect(event).toEqual({ type: "delta", data: "hi" });
  });

  it("returns null for invalid JSON", () => {
    const logged = vi.spyOn(console, "error").mockImplementation(() => {});
    const event = extractEventPayload("data: not-json");
    expect(event).toBeNull();
    expect(logged).not.toHaveBeenCalled();
  });

  it("returns null when type missing", () => {
    const event = extractEventPayload('data: {"foo": "bar"}');
    expect(event).toBeNull();
  });
});

describe("streamAgentRun", () => {
  it("emits SSE events from the stream", async () => {
    const chunks = [
      'data: {"type":"delta","data":"Hello"}\n\n',
      'data: {"type":"final","data":"Hello world"}\n\n',
    ];
    const response = new Response(makeSSEStream(chunks), {
      status: 200,
      headers: { "Content-Type": "text/event-stream" },
    });

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(makeStartRunResponse())
      .mockResolvedValueOnce(response);
    const received: ChatStreamEvent[] = [];

    await streamAgentRun({
      prompt: "test",
      sessionId: "abc",
      fetchImpl: fetchMock,
      onEvent: (event) => received.push(event),
    });

    expect(received).toEqual([
      { type: "run_started", run_id: "run-1", session_id: "abc" },
      { type: "delta", data: "Hello" },
      { type: "final", data: "Hello world" },
    ]);
  });

  it("handles non-streaming JSON responses", async () => {
    const response = new Response(JSON.stringify({ result: "done" }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(makeStartRunResponse("run-json", ""))
      .mockResolvedValueOnce(response);
    const received: ChatStreamEvent[] = [];

    await streamAgentRun({
      prompt: "hello",
      onEvent: (event) => received.push(event),
      fetchImpl: fetchMock,
    });

    expect(received).toEqual([
      { type: "run_started", run_id: "run-json", session_id: "" },
      { type: "final", data: "done" },
    ]);
  });

  it("preserves duration from non-streaming JSON responses", async () => {
    const response = new Response(
      JSON.stringify({ result: "done", durationMs: 12437 }),
      {
        status: 200,
        headers: { "Content-Type": "application/json" },
      },
    );

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(makeStartRunResponse("run-duration", ""))
      .mockResolvedValueOnce(response);
    const received: ChatStreamEvent[] = [];

    await streamAgentRun({
      prompt: "hello",
      onEvent: (event) => received.push(event),
      fetchImpl: fetchMock,
    });

    expect(received).toEqual([
      { type: "run_started", run_id: "run-duration", session_id: "" },
      { type: "final", data: "done", durationMs: 12437 },
    ]);
  });

  it("includes memory settings in the run payload", async () => {
    const response = new Response(JSON.stringify({ result: "done" }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(makeStartRunResponse())
      .mockResolvedValueOnce(response);

    await streamAgentRun({
      prompt: "hello",
      sessionId: "abc",
      memoryEnabled: false,
      onEvent: () => {},
      fetchImpl: fetchMock,
    });

    const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
    expect(JSON.parse(String(init.body))).toMatchObject({
      prompt: "hello",
      session_id: "abc",
      memory_enabled: false,
    });
  });

  it("routes team runs with the team query parameter", async () => {
    const response = new Response(JSON.stringify({ result: "done" }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(makeStartRunResponse())
      .mockResolvedValueOnce(response);

    await streamAgentRun({
      prompt: "hello",
      teamName: "ops",
      onEvent: () => {},
      fetchImpl: fetchMock,
    });

    expect(String(fetchMock.mock.calls[0]?.[0])).toBe(
      "/api/chat/runs?team=ops",
    );
  });
});

describe("streamAgentVisionRun", () => {
  it("uses base64 JSON so desktop WebKit can forward image bodies", async () => {
    const response = new Response(
      makeSSEStream(['data: {"type":"final","data":"seen"}\n\n']),
      {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      },
    );
    const fetchMock = vi.fn().mockResolvedValue(response);
    const received: ChatStreamEvent[] = [];
    const file = new File(
      [new Uint8Array([0x89, 0x50, 0x4e, 0x47])],
      "sample.png",
      {
        type: "image/png",
      },
    );

    await streamAgentVisionRun({
      prompt: "describe this",
      sessionId: "abc",
      files: [file],
      fetchImpl: fetchMock,
      onEvent: (event) => received.push(event),
    });

    const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
    expect(init.headers).toMatchObject({
      Accept: "text/event-stream",
      "Content-Type": "application/json",
    });
    expect(init.keepalive).toBe(false);
    expect(init.body).not.toBeInstanceOf(FormData);
    expect(JSON.parse(String(init.body))).toEqual({
      prompt: "describe this",
      session_id: "abc",
      images: [
        {
          name: "sample.png",
          mime_type: "image/png",
          data: "iVBORw==",
        },
      ],
    });
    expect(received).toEqual([{ type: "final", data: "seen" }]);
  });
});

describe("skill selection in the run payload", () => {
  async function capturePayload(
    options: Record<string, unknown>,
  ): Promise<Record<string, unknown>> {
    const fetchMock = vi.fn().mockResolvedValue(makeStartRunResponse());
    await startChatRun({
      prompt: "test",
      sessionId: "abc",
      fetchImpl: fetchMock,
      onEvent: () => undefined,
      ...options,
    } as never);
    const init = fetchMock.mock.calls[0][1] as RequestInit;
    return JSON.parse(String(init.body));
  }

  it("sends Chrome-only as a turn option without changing the prompt", async () => {
    const limited = await capturePayload({ chromeOnly: true });
    expect(limited).toMatchObject({ prompt: "test", chrome_only: true });
    expect(await capturePayload({})).not.toHaveProperty("chrome_only");
  });
  it("sends skill_id when a skill is selected", async () => {
    const payload = await capturePayload({
      projectId: "demo",
      skillId: "project:warehouse",
    });
    expect(payload.skill_id).toBe("project:warehouse");
    expect(payload.project_id).toBe("demo");
  });

  it("omits skill_id when no skill is selected", async () => {
    const payload = await capturePayload({ projectId: "demo" });
    expect(payload).not.toHaveProperty("skill_id");
  });

  it("omits a blank skill id rather than sending an empty string", async () => {
    const payload = await capturePayload({ projectId: "demo", skillId: "   " });
    expect(payload).not.toHaveProperty("skill_id");
  });
});

it("retains present zero estimates without filling absent fields", () => {
  const frame = extractEventPayload(
    'data: {"type":"context_metrics","request_token_estimates":{"images":0,"tool_schemas":-5,"fresh_tool_results":"invalid","future":8},"future":1}',
  );
  expect(frame?.request_token_estimates).toEqual({ images: 0 });
  expect(
    extractEventPayload('data: {"type":"context_metrics"}')
      ?.request_token_estimates,
  ).toBeUndefined();
});
it("rejects malformed known fields and accepts compatible unknown frames", () => {
  expect(extractEventPayload('data: {"type":"delta","data":false}')).toBeNull();
  expect(
    extractEventPayload('data: {"type":"delta_rollback","count":2.5}'),
  ).toBeNull();
  expect(
    extractEventPayload('data: {"type":"final","data":"ok","sequence":-3}'),
  ).toBeNull();
  expect(
    extractEventPayload(
      'data: {"type":"future_event","extra":true,"sequence":3}',
    )?.sequence,
  ).toBe(3);
});

it("handles mixed line endings and stops reading on a consumer failure", async () => {
  const { readEventStream } = await import("@/api/chatFrames");
  const cancel = vi.fn();
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      c.enqueue(
        encoder.encode(
          ': keepalive\r\rdata: {"type":"delta",\r\ndata: "data":"東京"}\r\r',
        ),
      );
    },
    cancel,
  });
  const reader = body.getReader();
  const received: ChatStreamEvent[] = [];
  await expect(
    readEventStream(reader, new TextDecoder(), (event) => {
      received.push(event);
      throw new Error("stop");
    }),
  ).rejects.toThrow("stop");
  expect(received).toEqual([{ type: "delta", data: "東京" }]);
  expect(cancel).toHaveBeenCalledTimes(1);
  expect(body.locked).toBe(false);
});
