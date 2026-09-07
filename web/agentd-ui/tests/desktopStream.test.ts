import { afterEach, expect, it, vi } from "vitest";
import { fetchDesktopStream } from "@/api/desktopStream";
import {
  streamAgentRun,
  streamAgentVisionRun,
  streamChatRunEvents,
} from "@/api/chatStream";

function bind(
  config: unknown = { baseURL: "http://127.0.0.1:43210", token: "secret" },
) {
  document.documentElement.dataset.host = "desktop";
  Object.assign(window, {
    go: {
      desktop: { Streams: { GetConfig: vi.fn().mockResolvedValue(config) } },
    },
  });
}

afterEach(() => {
  delete document.documentElement.dataset.host;
  Reflect.deleteProperty(window, "go");
});

it("preserves browser requests and native platforms without a direct config", async () => {
  const fetchImpl = vi.fn().mockResolvedValue(new Response());
  const init = { credentials: "include" as const };
  await fetchDesktopStream("/agent/run", init, fetchImpl);
  expect(fetchImpl).toHaveBeenLastCalledWith("/agent/run", init);
  bind(null);
  await fetchDesktopStream("/agent/run", init, fetchImpl);
  expect(fetchImpl).toHaveBeenLastCalledWith("/agent/run", init);
});

it("authenticates direct requests without cookies or redirects and preserves cancellation", async () => {
  bind();
  const fetchImpl = vi.fn().mockResolvedValue(new Response());
  const controller = new AbortController();
  await fetchDesktopStream(
    "/api/chat/runs/run-1/events?after=7",
    { signal: controller.signal, headers: { Accept: "text/event-stream" } },
    fetchImpl,
  );
  const [url, init] = fetchImpl.mock.calls[0];
  expect(url).toBe("http://127.0.0.1:43210/api/chat/runs/run-1/events?after=7");
  expect(init).toMatchObject({
    signal: controller.signal,
    credentials: "omit",
    redirect: "error",
    mode: "cors",
  });
  expect(init.headers.get("X-Manifold-Desktop-Token")).toBe("secret");
  expect(init.headers.get("Accept")).toBe("text/event-stream");
});

it.each([
  "https://evil.example/agent/run",
  "//evil.example/agent/run",
  "/\\evil.example/agent/run",
])("does not leak credentials to %s", async (path) => {
  bind();
  const fetchImpl = vi.fn();
  await expect(fetchDesktopStream(path, {}, fetchImpl)).rejects.toThrow(
    "Invalid desktop",
  );
  expect(fetchImpl).not.toHaveBeenCalled();
});

it.each(["http://evil.example", "https://127.0.0.1", "http://user@127.0.0.1"])(
  "rejects non-private config %s",
  async (baseURL) => {
    bind({ baseURL, token: "secret" });
    const fetchImpl = vi.fn();
    await expect(
      fetchDesktopStream("/agent/run", {}, fetchImpl),
    ).rejects.toThrow("Invalid desktop");
    expect(fetchImpl).not.toHaveBeenCalled();
  },
);

it.each(["chat", "vision", "events"])(
  "delivers %s events before the stream completes",
  async (kind) => {
    bind();
    let controller!: ReadableStreamDefaultController<Uint8Array>;
    const body = new ReadableStream<Uint8Array>({
      start(value) {
        controller = value;
      },
    });
    const fetchImpl = vi.fn().mockResolvedValue(
      new Response(body, {
        headers: { "Content-Type": "text/event-stream" },
      }),
    );
    if (kind === "chat") {
      fetchImpl.mockResolvedValueOnce(
        new Response(
          JSON.stringify({ run_id: "run-1", session_id: "session-1" }),
          { headers: { "Content-Type": "application/json" } },
        ),
      );
    }
    const onEvent = vi.fn();
    const options = { prompt: "hello", onEvent, fetchImpl };
    let completed = false;
    const pending = (
      kind === "events"
        ? streamChatRunEvents({ ...options, runId: "run-1", after: 7 })
        : kind === "vision"
          ? streamAgentVisionRun({ ...options, files: [] })
          : streamAgentRun(options)
    ).then(() => {
      completed = true;
    });
    controller.enqueue(
      new TextEncoder().encode('data: {"type":"delta","data":"first"}\n\n'),
    );
    await vi.waitFor(() =>
      expect(onEvent).toHaveBeenCalledWith({ type: "delta", data: "first" }),
    );
    expect(completed).toBe(false);
    expect(fetchImpl.mock.calls.at(-1)![0]).toMatch(
      /^http:\/\/127\.0\.0\.1:43210\//,
    );
    controller.close();
    await pending;
  },
);
