import { createApp } from "vue";
import { createPinia, setActivePinia } from "pinia";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { queryClient } from "../setupTests";
import { useChatStore } from "@/stores/chat";
import type { ChatStreamEvent } from "@/api/chat";

const chatApiMocks = vi.hoisted(() => ({
  cancelChatRun: vi.fn(async () => {}),
  listActiveChatRuns: vi.fn(async () => []),
  startChatRun: vi.fn(),
  streamChatRunEvents: vi.fn(),
  listChatSessions: vi.fn(async () => []),
  createChatSession: vi.fn(),
  fetchChatMessages: vi.fn(async () => []),
  fetchChatActivities: vi.fn(async () => []),
  generateChatSessionTitle: vi.fn(),
  resumeChatRun: vi.fn(),
  streamAgentVisionRun: vi.fn(),
}));

vi.mock("@/api/chat", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/chat")>();
  return {
    ...actual,
    cancelChatRun: chatApiMocks.cancelChatRun,
    listActiveChatRuns: chatApiMocks.listActiveChatRuns,
    startChatRun: chatApiMocks.startChatRun,
    streamChatRunEvents: chatApiMocks.streamChatRunEvents,
    listChatSessions: chatApiMocks.listChatSessions,
    createChatSession: chatApiMocks.createChatSession,
    fetchChatMessages: chatApiMocks.fetchChatMessages,
    fetchChatActivities: chatApiMocks.fetchChatActivities,
    generateChatSessionTitle: chatApiMocks.generateChatSessionTitle,
    resumeChatRun: chatApiMocks.resumeChatRun,
    streamAgentVisionRun: chatApiMocks.streamAgentVisionRun,
  };
});

describe("chat stopStreaming stops subagents", () => {
  beforeEach(() => {
    const pinia = createPinia();
    createApp({}).use(pinia).use(VueQueryPlugin, { queryClient });
    setActivePinia(pinia);
    chatApiMocks.cancelChatRun.mockClear();
    chatApiMocks.listActiveChatRuns.mockReset();
    chatApiMocks.listActiveChatRuns.mockResolvedValue([]);
    chatApiMocks.startChatRun.mockReset();
    chatApiMocks.streamChatRunEvents.mockReset();
  });

  it("cancels the active run and marks all running subagents stopped immediately", async () => {
    let resolveStream!: () => void;
    let emitEvent!: (event: ChatStreamEvent) => void;
    chatApiMocks.startChatRun.mockResolvedValue({
      run_id: "run-123",
      session_id: "sess-1",
      user_message_id: "u1",
      assistant_message_id: "a1",
      status: "running",
    });
    chatApiMocks.streamChatRunEvents.mockImplementation(
      ({
        signal,
        onEvent,
      }: {
        signal?: AbortSignal;
        onEvent: (event: ChatStreamEvent) => void;
      }) => {
        emitEvent = onEvent;
        return new Promise<void>((resolve) => {
          resolveStream = resolve;
          signal?.addEventListener("abort", () => resolve(), { once: true });
        });
      },
    );

    const store = useChatStore();
    store.sessions.push({
      id: "sess-1",
      name: "Test",
      createdAt: "2026-12-30T00:00:00Z",
      updatedAt: "2026-12-30T00:00:00Z",
    });
    store.activeSessionId = "sess-1";

    const pending = store.sendPrompt("Run subagents");
    await vi.waitFor(() => {
      expect(chatApiMocks.streamChatRunEvents).toHaveBeenCalledOnce();
    });

    emitEvent({
      type: "agent_start",
      agent: "researcher",
      call_id: "call-1",
      parent_call_id: "root",
      depth: 1,
      content: "Find docs",
    });
    emitEvent({
      type: "agent_start",
      agent: "coder",
      call_id: "call-2",
      parent_call_id: "call-1",
      depth: 2,
      content: "Implement fix",
    });

    expect(store.agentThreads).toHaveLength(2);
    expect(store.agentThreads.every((t) => t.status === "running")).toBe(true);

    store.stopStreaming("sess-1");
    resolveStream();
    await pending;

    expect(chatApiMocks.cancelChatRun).toHaveBeenCalledWith("run-123");
    expect(store.agentThreads).toHaveLength(2);
    for (const thread of store.agentThreads) {
      expect(thread.status).toBe("stopped");
      expect(thread.finishedAt).toBeTruthy();
    }
  });

  it("cancels a newly spawned run if Stop was clicked before startChatRun resolved", async () => {
    let resolveStart!: (value: {
      run_id: string;
      session_id: string;
      user_message_id: string;
      assistant_message_id: string;
      status: string;
    }) => void;
    chatApiMocks.startChatRun.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveStart = resolve;
        }),
    );

    const store = useChatStore();
    store.sessions.push({
      id: "sess-race",
      name: "Race",
      createdAt: "2026-12-30T00:00:00Z",
      updatedAt: "2026-12-30T00:00:00Z",
    });
    store.activeSessionId = "sess-race";

    const pending = store.sendPrompt("Stop before run_id");
    await vi.waitFor(() => {
      expect(chatApiMocks.startChatRun).toHaveBeenCalledOnce();
    });

    store.stopStreaming("sess-race");
    resolveStart({
      run_id: "run-late",
      session_id: "sess-race",
      user_message_id: "u2",
      assistant_message_id: "a2",
      status: "running",
    });
    await pending;

    expect(chatApiMocks.cancelChatRun).toHaveBeenCalledWith("run-late");
  });
});
