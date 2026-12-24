import { mount } from "@vue/test-utils";
import { useChatStore } from "@/stores/chat";
import { render, fireEvent, waitFor } from "@testing-library/vue";
import { describe, it, expect, vi, beforeEach } from "vitest";
import ChatView from "@/views/ChatView.vue";
import type { ChatStreamEvent, StreamAgentRunOptions } from "@/api/chat";

vi.mock("@/composables/dialogs", async (load) => ({
  ...await load<typeof import("@/composables/dialogs")>(),
  confirmDialog: vi.fn().mockResolvedValue(true),
}));
const chatApiMocks = vi.hoisted(() => ({
  clearChatContext: vi.fn(),
  sessions: [] as Array<Record<string, unknown>>,
  messages: [] as Array<Record<string, unknown>>,
  activities: [] as Array<Record<string, unknown>>,
  agents: [
    { name: "orchestrator", model: "gpt-5", paused: false },
    { name: "orchestrator-max", model: "gpt-5", paused: false },
    { name: "ops", model: "gpt-agent", paused: false },
  ],
  teams: [
    {
      name: "ops",
      orchestratorName: "orchestrator-max",
      members: ["orchestrator-max", "ops"],
    },
  ],
  listProjects: vi.fn(async () => [{ id: "proj-1", name: "Demo Project" }]),
  // The app stores both sides of a turn, and the view reads the transcript
  // back once the run ends. A server that had forgotten the turn would be
  // reported as stale, so the fake remembers it too.
  startChatRun: vi.fn(async (options: StreamAgentRunOptions) => {
    const createdAt = "2026-01-01T00:00:00.000Z";
    chatApiMocks.messages = [
      ...chatApiMocks.messages,
      {
        id: options.userMessageId,
        role: "user",
        content: options.prompt,
        createdAt,
      },
      {
        id: options.assistantMessageId,
        role: "assistant",
        content: "done",
        createdAt,
      },
    ];
    return {
      run_id: "run-1",
      session_id: "session-1",
      user_message_id: "user-1",
      assistant_message_id: "assistant-1",
      status: "running",
    };
  }),
  streamChatRunEvents: vi.fn(
    async (options: { onEvent: (event: ChatStreamEvent) => void }) => {
      options.onEvent({ type: "final", data: "done", sequence: 1 });
    },
  ),
  updateChatSessionMemorySettings: vi.fn(
    async (
      id: string,
      settings: {
        memoryEnabled?: boolean;
        evolvingMemoryEnabled?: boolean;
        beliefMemoryEnabled?: boolean;
      },
    ) => ({
      id,
      name: "Session",
      projectId: "proj-1",
      memoryEnabled: settings.memoryEnabled ?? true,
      evolvingMemoryEnabled: settings.memoryEnabled ?? true,
      beliefMemoryEnabled: settings.memoryEnabled ?? true,
    }),
  ),
  updateChatSessionPinned: vi.fn(async (id: string, pinned: boolean) => ({
    id,
    name: "Session",
    projectId: "proj-1",
    pinned,
    memoryEnabled: true,
    evolvingMemoryEnabled: true,
    beliefMemoryEnabled: true,
  })),
  updateChatSessionActiveTarget: vi.fn(
    async (
      id: string,
      target: { activeAgent: string; activeTeam: string },
    ) => ({
      id,
      name: "Session",
      projectId: "proj-1",
      activeAgent: target.activeAgent,
      activeTeam: target.activeTeam,
      memoryEnabled: true,
      evolvingMemoryEnabled: true,
      beliefMemoryEnabled: true,
    }),
  ),
}));

const nativeAttachmentMocks = vi.hoisted(() => ({
  selectNativeChatAttachmentFiles: vi.fn(
    async (): Promise<File[] | null> => null,
  ),
}));

const desktopNotificationMocks = vi.hoisted(() => ({
  notifyDesktopRunCompleted: vi.fn(async () => true),
}));

vi.mock("@/lib/nativeChatAttachments", () => nativeAttachmentMocks);
vi.mock("@/lib/desktopNotifications", () => desktopNotificationMocks);

// The browser controls have their own specs. Here the app answers that it
// does not offer them, which is what a build without browser tools does.
vi.mock("@/api/clientCore", () => ({
  baseURL: "/api",
  apiClient: { request: vi.fn(async () => ({ status: 204 })) },
}));

vi.mock("@/api/client", () => ({
  fetchAgentdSettings: async () => ({
    openaiSummaryModel: "gpt-5",
    openaiSummaryUrl: "https://api.openai.com/v1",
    summaryEnabled: true,
    summaryContextWindowTokens: 32000,
    summaryPlainTextContextWindowTokens: 90000,
    summaryReserveBufferTokens: 25000,
    summaryMinKeepLastMessages: 4,
    summaryMaxKeepLastMessages: 12,
    summaryMaxSummaryChunkTokens: 4096,
    summaryCallTimeoutSeconds: 120,
    summaryTokenBudget: 7000,
    requestInfoEnabled: true,
  }),
  listProjects: chatApiMocks.listProjects,
  listAgents: async () => chatApiMocks.agents,
  listTeams: async () => chatApiMocks.teams,
  getUserPreferences: async () => ({ activeProjectId: "proj-1" }),
  setActiveProject: async () => {},
  createProject: async () => ({ id: "proj-1", name: "Demo Project" }),
  listProjectTree: async () => [],
  deletePath: async () => {},
  createDir: async () => {},
  moveProjectPath: async () => {},
}));

vi.mock("@/api/chat", () => ({
  clearChatContext: chatApiMocks.clearChatContext,
  listChatSessions: async () => chatApiMocks.sessions,
  fetchChatMessages: async () => chatApiMocks.messages,
  fetchChatActivities: async () => chatApiMocks.activities,
  createChatSession: async () => ({
    id: "session-1",
    name: "Session",
    projectId: "proj-1",
    memoryEnabled: true,
    evolvingMemoryEnabled: true,
    beliefMemoryEnabled: true,
  }),
  deleteChatSession: async () => {},
  renameChatSession: async () => {},
  updateChatSessionProject: async (id: string, projectId: string) => ({
    id,
    name: "Session",
    projectId,
    memoryEnabled: true,
    evolvingMemoryEnabled: true,
    beliefMemoryEnabled: true,
  }),
  updateChatSessionMemorySettings: chatApiMocks.updateChatSessionMemorySettings,
  updateChatSessionCommandPolicyAllowAll: async (
    id: string,
    allow: boolean,
  ) => ({
    id,
    name: "Session",
    projectId: "proj-1",
    commandPolicyAllowAll: allow,
    memoryEnabled: true,
    evolvingMemoryEnabled: true,
    beliefMemoryEnabled: true,
  }),
  updateChatSessionActiveTarget: chatApiMocks.updateChatSessionActiveTarget,
  updateChatSessionPinned: chatApiMocks.updateChatSessionPinned,
  generateChatSessionTitle: async () => ({
    id: "session-1",
    name: "Session",
    projectId: "proj-1",
    memoryEnabled: true,
    evolvingMemoryEnabled: true,
    beliefMemoryEnabled: true,
  }),
  listActiveChatRuns: async () => [],
  resumeChatRun: vi.fn(async () => {}),
  startChatRun: chatApiMocks.startChatRun,
  streamChatRunEvents: chatApiMocks.streamChatRunEvents,
  streamAgentVisionRun: vi.fn(async () => {}),
}));

beforeEach(() => {
  chatApiMocks.sessions = [];
  chatApiMocks.messages = [];
  chatApiMocks.activities = [];
  chatApiMocks.agents = [
    { name: "orchestrator", model: "gpt-5", paused: false },
    { name: "orchestrator-max", model: "gpt-5", paused: false },
    { name: "ops", model: "gpt-agent", paused: false },
  ];
  chatApiMocks.teams = [
    {
      name: "ops",
      orchestratorName: "orchestrator-max",
      members: ["orchestrator-max", "ops"],
    },
  ];
  chatApiMocks.startChatRun.mockClear();
  chatApiMocks.streamChatRunEvents.mockClear();
  chatApiMocks.listProjects.mockClear();
  chatApiMocks.updateChatSessionMemorySettings.mockClear();
  chatApiMocks.updateChatSessionActiveTarget.mockClear();
  chatApiMocks.updateChatSessionPinned.mockClear();
  nativeAttachmentMocks.selectNativeChatAttachmentFiles.mockReset();
  nativeAttachmentMocks.selectNativeChatAttachmentFiles.mockResolvedValue(null);
  desktopNotificationMocks.notifyDesktopRunCompleted.mockClear();
});

// Smoke test for chat send interaction

describe("ChatView", () => {
  function renderChatView() {
    return render(ChatView);
  }

  function sessionMeta(overrides: Record<string, unknown> = {}) {
    return {
      id: "session-1",
      name: "Session",
      createdAt: "2026-01-01T00:00:00.000Z",
      updatedAt: "2026-01-01T00:00:00.000Z",
      projectId: "proj-1",
      memoryEnabled: true,
      evolvingMemoryEnabled: true,
      beliefMemoryEnabled: true,
      ...overrides,
    };
  }

  it("returns to the requesting desktop chat even when already on the chat page", async () => {
    chatApiMocks.sessions = [sessionMeta(), sessionMeta({ id: "session-2" })];
    const wrapper = mount(ChatView);
    const chat = useChatStore();
    const router = wrapper.vm.$router;
    await waitFor(() => expect(chat.sessions).toHaveLength(2));
    chat.selectSession("session-1");
    await router.push("/chat");
    await router.push("/chat?session=session-2");
    await waitFor(() => {
      expect(chat.activeSessionId).toBe("session-2");
      expect(router.currentRoute.value.query.session).toBeUndefined();
    });
    wrapper.unmount();
  });

  it("keeps earlier messages visible when clearing chat context", async () => {
    chatApiMocks.sessions = [sessionMeta()];
    chatApiMocks.messages = [{id:"first",role:"user",content:"Earlier question"}];
    chatApiMocks.clearChatContext.mockImplementationOnce(async () => {
      chatApiMocks.messages = [
        ...chatApiMocks.messages,
        { id: "context-reset-1", role: "system", content: "Context cleared" },
      ];
    });
    const view = renderChatView();
    await view.findByText("Earlier question");
    await fireEvent.click(view.getByText("Clear context…"));
    await view.findByText("Context cleared");
    expect(chatApiMocks.clearChatContext).toHaveBeenCalledWith("session-1", false);
    expect(view.getByText("Earlier question")).toBeInTheDocument();
  });

  function configureOpsTeam() {
    chatApiMocks.teams = [
      {
        name: "ops",
        orchestratorName: "orchestrator-max",
        members: ["orchestrator-max", "ops"],
      },
    ];
  }

  it("loads projects without expensive usage stats on mount", async () => {
    renderChatView();

    await waitFor(() => {
      expect(chatApiMocks.listProjects).toHaveBeenCalledWith({
        includeUsage: false,
        signal: expect.anything(),
      });
    });
  });

  it("renders the redesigned chat landmarks with real application labels", async () => {
    const { findByRole, getByText } = renderChatView();

    await findByRole("heading", { name: "Conversations" });

    expect(await findByRole("heading", { name: "Conversation" })).toBeTruthy();
    expect(getByText("Agents Execution Timeline")).toBeTruthy();
    const timeline = getByText("Agents Execution Timeline").closest(
      "section",
    )!;
    expect(timeline.style.display).toBe("none");
    await fireEvent.click(getByText("Timeline"));
    expect(timeline.style.display).not.toBe("none");
    const inspector = document.querySelector<HTMLElement>(
      ".chat-participants-panel",
    )!;
    if (inspector.style.display === "none") {
      await fireEvent.click(
        await findByRole("button", { name: "Run details" }),
      );
    }
    await fireEvent.click(
      await findByRole("button", { name: "Close run details" }),
    );
    expect(inspector.style.display).toBe("none");
    await fireEvent.click(await findByRole("button", { name: "Run details" }));
    expect(inspector.style.display).not.toBe("none");
  });

  it("renders execution activity as a time grid", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-01-01T00:00:10.000Z"));
    chatApiMocks.sessions = [sessionMeta()];
    chatApiMocks.messages = [
      {
        id: "assistant-1",
        role: "assistant",
        content: "Coordinating agent work.",
        createdAt: "2026-01-01T00:00:00.000Z",
      },
    ];
    chatApiMocks.activities = [
      {
        callId: "call-1",
        assistantMessageId: "assistant-1",
        agent: "Topology Expert",
        model: "gpt-4o",
        prompt: "Compute invariants",
        depth: 1,
        status: "done",
        content: "Computed invariants.",
        entries: [
          {
            id: "tool-1",
            type: "tool",
            title: "web_search",
            content: "Search academic papers on Klein bottle curvature",
            createdAt: "2026-01-01T00:00:01.000Z",
          },
        ],
        thoughtSummaries: [],
        startedAt: "2026-01-01T00:00:01.000Z",
        finishedAt: "2026-01-01T00:00:03.000Z",
      },
      {
        callId: "call-2",
        assistantMessageId: "assistant-1",
        agent: "Geometry Analyst",
        model: "claude-3.5-sonnet",
        prompt: "Compare manifolds",
        depth: 1,
        status: "running",
        content: "",
        entries: [],
        thoughtSummaries: [],
        startedAt: "2026-01-01T00:00:08.000Z",
      },
    ];

    const { findByRole, findAllByText, getAllByText, getByText } =
      renderChatView();

    await findByRole("heading", { name: "Conversations" });
    await findAllByText("Topology Expert");

    expect(getByText("00:00")).toBeTruthy();
    expect(getByText("00:05")).toBeTruthy();
    expect(getAllByText("Geometry Analyst").length).toBeGreaterThan(0);
    expect(getAllByText("2.0s").length).toBeGreaterThan(0);
  });

  it("updates live agent runtime while the run remains active", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-01-01T00:00:10.000Z"));
    chatApiMocks.sessions = [sessionMeta()];
    chatApiMocks.messages = [
      {
        id: "assistant-1",
        role: "assistant",
        content: "Still coordinating.",
        createdAt: "2026-01-01T00:00:00.000Z",
        streaming: true,
      },
    ];
    chatApiMocks.activities = [
      {
        callId: "call-1",
        assistantMessageId: "assistant-1",
        agent: "Geometry Analyst",
        model: "claude-3.5-sonnet",
        prompt: "Compare manifolds",
        depth: 1,
        status: "running",
        content: "",
        entries: [],
        thoughtSummaries: [],
        startedAt: "2026-01-01T00:00:08.000Z",
      },
    ];

    const { findByRole, findAllByText, getAllByText } = renderChatView();

    await findByRole("heading", { name: "Conversations" });
    await findAllByText("Geometry Analyst");

    expect(getAllByText("2.0s").length).toBeGreaterThan(0);

    await vi.advanceTimersByTimeAsync(3000);

    await waitFor(() => {
      expect(getAllByText("5.0s").length).toBeGreaterThan(0);
    });
  });

  async function waitForProjectSelection(
    findByLabelText: (text: string) => Promise<HTMLElement>,
  ) {
    const projectSelect = (await findByLabelText(
      "Project",
    )) as HTMLSelectElement;
    await waitFor(() => {
      expect(projectSelect.value).toBe("proj-1");
    });
  }

  async function waitForTeamOption(
    findByLabelText: (text: string) => Promise<HTMLElement>,
    value: string,
  ) {
    const teamSelect = (await findByLabelText(
      "Agent team",
    )) as HTMLSelectElement;
    await waitFor(() => {
      expect(
        Array.from(teamSelect.options).some((option) => option.value === value),
      ).toBe(true);
    });
    return teamSelect;
  }

  async function findComposer() {
    await waitFor(() => {
      expect(document.querySelector("textarea")).toBeTruthy();
    });
    return document.querySelector("textarea") as HTMLTextAreaElement;
  }

  it("shows the active orchestrator in the prompt placeholder", async () => {
    const { findByPlaceholderText } = renderChatView();

    await findByPlaceholderText("Message orchestrator...");
  });

  it("adds files selected by the native attachment picker", async () => {
    nativeAttachmentMocks.selectNativeChatAttachmentFiles.mockResolvedValue([
      new File(["native notes"], "native-notes.md", {
        type: "text/markdown",
      }),
    ]);
    const { findByLabelText, findByText } = renderChatView();

    await waitForProjectSelection(findByLabelText);
    await fireEvent.click(await findByLabelText("Attach files"));

    expect(await findByText("native-notes.md")).toBeTruthy();
    expect(
      nativeAttachmentMocks.selectNativeChatAttachmentFiles,
    ).toHaveBeenCalledTimes(1);
  });

  it("sends a message and echoes", async () => {
    const { findByLabelText, getByText } = renderChatView();

    const input = await findComposer();
    const projectSelect = (await findByLabelText(
      "Project",
    )) as HTMLSelectElement;
    await waitFor(() => {
      expect(projectSelect.value).toBe("proj-1");
    });
    await fireEvent.update(input, "hello");
    await fireEvent.submit(input.form as HTMLFormElement);

    await waitFor(() => {
      expect(getByText("hello")).toBeTruthy();
    });
    await waitFor(() => {
      expect(
        desktopNotificationMocks.notifyDesktopRunCompleted,
      ).toHaveBeenCalledWith(
        expect.objectContaining({
          sessionID: "session-1",
          body: "done",
        }),
      );
    });
  });

  it("routes by leading @agent tag and strips it from provider prompt", async () => {
    const { findByLabelText } = renderChatView();

    const input = await findComposer();
    const projectSelect = (await findByLabelText(
      "Project",
    )) as HTMLSelectElement;
    await waitFor(() => {
      expect(projectSelect.value).toBe("proj-1");
    });
    await fireEvent.update(input, "@orchestrator-max write a haiku");
    await fireEvent.submit(input.form as HTMLFormElement);

    await waitFor(() => {
      expect(chatApiMocks.startChatRun).toHaveBeenCalled();
    });
    const args = chatApiMocks.startChatRun.mock.calls.at(-1)?.[0];
    expect(args?.agent).toBe("orchestrator-max");
    expect(args?.projectId).toBe("proj-1");
    expect(args?.prompt).toBe("write a haiku");
    await waitFor(() => {
      expect(chatApiMocks.updateChatSessionActiveTarget).toHaveBeenCalledWith(
        "session-1",
        {
          activeAgent: "orchestrator-max",
          activeTeam: "",
        },
      );
    });
  });

  it("routes by leading @team tag and strips it from provider prompt", async () => {
    configureOpsTeam();
    const { findByLabelText } = renderChatView();

    const input = await findComposer();
    await waitForProjectSelection(findByLabelText);
    await waitForTeamOption(findByLabelText, "ops");
    await fireEvent.update(input, "@ops write a rollout plan");
    await fireEvent.submit(input.form as HTMLFormElement);

    await waitFor(() => {
      expect(chatApiMocks.startChatRun).toHaveBeenCalled();
    });
    const args = chatApiMocks.startChatRun.mock.calls.at(-1)?.[0];
    expect(args?.teamName).toBe("ops");
    expect(args?.agent).toBeUndefined();
    expect(args?.prompt).toBe("write a rollout plan");
  });

  it("prefers a team when a leading mention matches a team and agent", async () => {
    configureOpsTeam();
    chatApiMocks.agents = [
      ...chatApiMocks.agents,
      { name: "ops", model: "gpt-agent", paused: false },
    ];
    const { findByLabelText } = renderChatView();

    const input = await findComposer();
    await waitForProjectSelection(findByLabelText);
    await waitForTeamOption(findByLabelText, "ops");
    await fireEvent.update(input, "@ops inspect the incident");
    await fireEvent.submit(input.form as HTMLFormElement);

    await waitFor(() => {
      expect(chatApiMocks.startChatRun).toHaveBeenCalled();
    });
    const args = chatApiMocks.startChatRun.mock.calls.at(-1)?.[0];
    expect(args?.teamName).toBe("ops");
    expect(args?.agent).toBeUndefined();
    expect(args?.prompt).toBe("inspect the incident");
  });

  it("routes untagged prompts through selected team and returns to default on all participants", async () => {
    configureOpsTeam();
    const { findByLabelText } = renderChatView();

    const input = await findComposer();
    await waitForProjectSelection(findByLabelText);
    const teamSelect = await waitForTeamOption(findByLabelText, "ops");

    await fireEvent.update(teamSelect, "ops");
    await fireEvent.update(input, "status update");
    await fireEvent.submit(input.form as HTMLFormElement);

    await waitFor(() => {
      expect(chatApiMocks.startChatRun).toHaveBeenCalled();
    });
    let args = chatApiMocks.startChatRun.mock.calls.at(-1)?.[0];
    expect(args?.teamName).toBe("ops");
    expect(args?.agent).toBeUndefined();
    await waitFor(() => {
      expect(chatApiMocks.updateChatSessionActiveTarget).toHaveBeenCalledWith(
        "session-1",
        {
          activeAgent: "orchestrator",
          activeTeam: "ops",
        },
      );
    });

    await fireEvent.update(teamSelect, "");
    await fireEvent.update(input, "default status");
    await fireEvent.submit(input.form as HTMLFormElement);

    await waitFor(() => {
      expect(chatApiMocks.startChatRun).toHaveBeenCalledTimes(2);
    });
    args = chatApiMocks.startChatRun.mock.calls.at(-1)?.[0];
    expect(args?.teamName).toBeUndefined();
    expect(args?.agent).toBeUndefined();
  });

  it("shows the selected team orchestrator instead of the default orchestrator participant", async () => {
    configureOpsTeam();
    const { findByLabelText } = renderChatView();

    await waitForProjectSelection(findByLabelText);
    const teamSelect = await waitForTeamOption(findByLabelText, "ops");
    await fireEvent.update(teamSelect, "ops");

    await waitFor(() => {
      expect(document.querySelector("textarea")?.placeholder).toBe(
        "Message orchestrator-max...",
      );
    });
    await waitFor(() => {
      const participantNames = Array.from(
        document.querySelectorAll(".participant-name"),
      ).map((el) => el.textContent?.trim());
      expect(participantNames).toContain("orchestrator-max");
      expect(participantNames).toContain("ops");
      expect(participantNames).not.toContain("orchestrator");
    });
  });

  it("sends the active session memory toggles with a run", async () => {
    const { findByLabelText } = renderChatView();

    const input = await findComposer();
    const projectSelect = (await findByLabelText(
      "Project",
    )) as HTMLSelectElement;
    await waitFor(() => {
      expect(projectSelect.value).toBe("proj-1");
    });

    const memoryToggle = (await findByLabelText("Memory")) as HTMLInputElement;
    await fireEvent.click(memoryToggle);
    await waitFor(() => {
      expect(chatApiMocks.updateChatSessionMemorySettings).toHaveBeenCalledWith(
        "session-1",
        { memoryEnabled: false, zeroMemEnabled: false },
      );
    });

    await fireEvent.update(input, "remember less");
    await fireEvent.submit(input.form as HTMLFormElement);

    await waitFor(() => {
      expect(chatApiMocks.startChatRun).toHaveBeenCalled();
    });
    const args = chatApiMocks.startChatRun.mock.calls.at(-1)?.[0];
    expect(args?.memoryEnabled).toBe(false);
  });

  it("persists the Zero-Mem toggle independently of the memory toggle", async () => {
    const { findByLabelText } = renderChatView();

    await findComposer();
    const projectSelect = (await findByLabelText(
      "Project",
    )) as HTMLSelectElement;
    await waitFor(() => {
      expect(projectSelect.value).toBe("proj-1");
    });

    const zeroMemToggle = (await findByLabelText(
      "Zero-Mem",
    )) as HTMLInputElement;
    expect(zeroMemToggle.checked).toBe(false);
    await fireEvent.click(zeroMemToggle);
    await waitFor(() => {
      expect(chatApiMocks.updateChatSessionMemorySettings).toHaveBeenCalledWith(
        "session-1",
        { memoryEnabled: true, zeroMemEnabled: true },
      );
    });
  });

  it("hydrates the prompt placeholder from the persisted active agent", async () => {
    chatApiMocks.sessions = [sessionMeta({ activeAgent: "ops" })];
    const { findByPlaceholderText } = renderChatView();

    await findByPlaceholderText("Message ops...");
    expect(chatApiMocks.updateChatSessionActiveTarget).not.toHaveBeenCalled();
  });
});
