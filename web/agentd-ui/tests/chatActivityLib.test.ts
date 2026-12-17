import { describe, expect, it } from "vitest";
import {
  activityItemFromThread,
  cockpitTimeline,
  contextGradient,
  contextLabel,
  contextLegend,
  contextPercent,
  contextTitle,
  formatDuration,
  memoryContextPillMeta,
  orchestratorActivityItem,
  snippet,
  sortActivityItems,
  type SpecialistActivityItem,
} from "@/lib/chat/activity";
import {
  chatExportDocument,
  parseAgentModelLabel,
  projectDropdownOptions,
  usernameFromUser,
} from "@/lib/chat/chatView";
import type {
  AgentThread,
  ChatContextMetrics,
  ChatMessage,
} from "@/types/chat";

const t0 = Date.parse("2026-12-16T10:00:00.000Z");
const iso = (offsetMs: number) => new Date(t0 + offsetMs).toISOString();

function thread(overrides: Partial<AgentThread> = {}): AgentThread {
  return {
    callId: "call-1",
    assistantMessageId: "assistant-1",
    agent: "researcher",
    depth: 1,
    status: "running",
    content: "",
    entries: [],
    thoughtSummaries: [],
    startedAt: iso(0),
    ...overrides,
  };
}

function metrics(
  overrides: Partial<ChatContextMetrics> = {},
): ChatContextMetrics {
  return {
    phase: "provider",
    inputTokens: 1000,
    contextWindow: 4000,
    summaryThreshold: 3000,
    reserveTokens: 500,
    messageCount: 3,
    willSummarize: false,
    segments: [
      { kind: "system", tokens: 200 },
      { kind: "history", tokens: 300 },
      { kind: "history", tokens: 100 },
      { kind: "tools", tokens: 0 },
    ],
    ...overrides,
  };
}

describe("activity items", () => {
  it.each<[string, Partial<AgentThread>, string]>([
    ["error first", { error: "boom", content: "x" }, "boom"],
    [
      "latest tool",
      {
        entries: [
          { id: "e", type: "tool", title: "read_file", createdAt: iso(1) },
        ],
        thoughtSummaries: ["thinking"],
      },
      "Tool: read_file",
    ],
    ["thought", { thoughtSummaries: ["a", "b  c"] }, "b c"],
    ["content", { content: "answer" }, "answer"],
    ["prompt", { prompt: "do it" }, "do it"],
    ["running", {}, "Working"],
    ["idle", { status: "done" }, "No details yet"],
  ])("describes a thread by %s", (_name, overrides, description) => {
    expect(activityItemFromThread(thread(overrides)).description).toBe(
      description,
    );
  });

  it("keys items by message and call and keeps only tool entries", () => {
    const item = activityItemFromThread(
      thread({
        agent: "  ",
        team: " red ",
        entries: [
          { id: "a", type: "tool", createdAt: iso(5) },
          { id: "b", type: "error", content: "x", createdAt: iso(9) },
        ],
      }),
    );
    expect(item).toMatchObject({
      id: "assistant-1:call-1",
      name: "Delegated agent",
      team: "red",
      initials: "DA",
      statusLabel: "Live",
      updatedAt: t0 + 9,
    });
    expect(item.toolEntries.map((entry) => entry.id)).toEqual(["a"]);
  });

  it("sorts running items first, then newest", () => {
    const items = [
      { id: "old", status: "done", updatedAt: 1 },
      { id: "new", status: "done", updatedAt: 5 },
      { id: "live", status: "running", updatedAt: 0 },
    ] as SpecialistActivityItem[];
    expect(sortActivityItems(items).map((item) => item.id)).toEqual([
      "live",
      "new",
      "old",
    ]);
  });

  it.each<[string, Partial<ChatMessage> | null, boolean, string]>([
    ["error", { content: "x", error: "failed" }, true, "error"],
    ["streaming", { content: "" }, true, "running"],
    ["answered", { content: "hi" }, false, "done"],
    ["empty", null, false, "idle"],
  ])(
    "derives the orchestrator status: %s",
    (_name, assistant, streaming, status) => {
      const item = orchestratorActivityItem({
        agentName: "",
        agentModel: "m",
        assistant: assistant
          ? ({
              id: "a",
              role: "assistant",
              createdAt: iso(0),
              content: "",
              ...assistant,
            } as ChatMessage)
          : null,
        streaming,
        thoughtSummaries: [],
        elapsedMs: 2000,
        now: t0 + 5000,
      });
      expect(item.status).toBe(status);
      expect(item.name).toBe("orchestrator");
      if (status === "done") expect(item.finishedAt).toBe(iso(2000));
      if (status === "running") expect(item.updatedAt).toBe(t0 + 5000);
    },
  );
});

describe("cockpit timeline", () => {
  it("shows an empty 30 second window", () => {
    const { ticks, lanes } = cockpitTimeline([], t0 + 2_500);
    expect(lanes).toEqual([]);
    expect(ticks.map((tick) => tick.label)).toEqual([
      "00:00",
      "00:05",
      "00:10",
      "00:15",
      "00:20",
      "00:25",
      "00:30",
    ]);
    expect(ticks.at(-1)?.position).toBe("100.00%");
  });

  it("places a running lane up to the clock and grows the window", () => {
    const item = activityItemFromThread(thread({ startedAt: iso(0) }));
    const { ticks, lanes } = cockpitTimeline([item], t0 + 60_000);
    expect(ticks[1].label).toBe("00:15");
    expect(lanes[0].segments[0]).toMatchObject({
      left: "0.00%",
      durationLabel: "1:00",
      status: "running",
    });
  });
});

describe("context legend", () => {
  it("adds unattributed input as other and the free remainder", () => {
    const legend = contextLegend(metrics());
    expect(legend.map((segment) => [segment.kind, segment.tokens])).toEqual([
      ["system", 200],
      ["history", 400],
      ["other", 400],
      ["remaining", 3000],
    ]);
    expect(legend[0].percentLabel).toBe("5.0%");
    expect(legend[3].percentLabel).toBe("75%");
    expect(contextPercent(metrics())).toBe(25);
    expect(contextLabel(metrics())).toBe("1,000 / 4,000");
    expect(contextGradient(metrics(), legend)).toMatch(
      /^conic-gradient\(.* 0\.00deg 18\.00deg, /,
    );
    expect(contextTitle(metrics(), legend).split("\n")).toHaveLength(5);
  });

  it("shows unknown metrics as an empty ring", () => {
    const empty = metrics({ contextWindow: 0 });
    expect(contextLegend(empty)).toEqual([]);
    expect(contextLabel(empty)).toBe("Unknown");
    expect(contextPercent(undefined)).toBe(0);
    expect(contextGradient(undefined, [])).toContain("0deg 360deg");
    expect(contextTitle(undefined, [])).toBe("No context metrics yet");
  });
});

describe("small formatters", () => {
  it.each([
    [0, "0.0s"],
    [-5, "0.0s"],
    [59_940, "59.9s"],
    [61_000, "1:01"],
  ])("formatDuration(%d) = %s", (ms, label) => {
    expect(formatDuration(ms)).toBe(label);
  });

  it("collapses whitespace and shortens snippets", () => {
    expect(snippet("a\n\n b", 10)).toBe("a b");
    expect(snippet("abcdefghij", 6)).toBe("abc...");
    expect(snippet("", 6)).toBe("");
  });

  it("summarizes memory context lanes, tokens and truncation", () => {
    const message = {
      memoryContext: {
        text: "m",
        tokenEstimate: 1200,
        truncated: true,
        lanes: { a: { returned: true }, b: { items: 2 }, c: { items: 0 } },
      },
    } as unknown as ChatMessage;
    expect(memoryContextPillMeta(message)).toBe(
      "2 lanes · 1,200 tokens · truncated",
    );
    expect(memoryContextPillMeta({} as ChatMessage)).toBe("");
  });
});

describe("chat view helpers", () => {
  it.each([
    ["", { agentName: "", model: "" }],
    ["gpt-x", { agentName: "", model: "gpt-x" }],
    ["coder:org/model:tag", { agentName: "coder", model: "org/model:tag" }],
  ])("parses %j", (label, expected) => {
    expect(parseAgentModelLabel(label)).toEqual(expected);
  });

  it("greets by name, then by email local part", () => {
    expect(usernameFromUser({ name: " Ada " })).toBe("Ada");
    expect(usernameFromUser({ email: "ada@example.invalid" })).toBe("ada");
    expect(usernameFromUser({ email: "@x" })).toBe("@x");
    expect(usernameFromUser(null)).toBeNull();
  });

  it("locks a selected project that is no longer listed", () => {
    expect(projectDropdownOptions([], "")).toEqual([
      { id: "", label: "Temporary project", value: "" },
    ]);
    const options = projectDropdownOptions([{ id: "p1", name: "One" }], "gone");
    expect(options.map((option) => [option.value, option.disabled])).toEqual([
      ["", true],
      ["gone", true],
      ["p1", undefined],
    ]);
  });

  it("exports a conversation with a safe file name", () => {
    const shared = { id: "att", name: "a.txt", kind: "text" as const };
    const { json, filename } = chatExportDocument(
      {
        id: "s1",
        name: "Plan: v2/x",
        createdAt: iso(0),
        updatedAt: iso(0),
      },
      [
        {
          id: "m1",
          role: "user",
          content: "hi",
          createdAt: iso(0),
          attachments: [shared],
        },
      ] as ChatMessage[],
      new Date(t0),
    );
    expect(filename).toBe("Plan__v2_x-2026-12-16T10-00-00.json");
    const parsed = JSON.parse(json);
    expect(parsed.exportedAt).toBe(iso(0));
    expect(parsed.messages[0].attachments).toEqual([
      { id: "att", name: "a.txt", kind: "text" },
    ]);
  });
});
