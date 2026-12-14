import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";

import { fetchAgentRuns } from "@/api/client";
import OverviewView from "@/views/OverviewView.vue";

vi.mock("@/api/client", () => ({
  listSpecialists: async () => [
    { name: "Primary Agent", paused: false, model: "local" },
  ],
  fetchAgentRuns: vi.fn(async () => [
    {
      id: "run-123",
      prompt: "private prompt marker",
      createdAt: new Date(Date.now() - 1000).toISOString(),
      status: "completed",
      tokens: 120,
    },
  ]),
  fetchTokenMetrics: async () => ({ source: "none", models: [] }),
  fetchTraceMetrics: async () => ({
    source: "local",
    traces: [
      { name: "Total only", totalTokens: 120 },
      { name: "Partial", promptTokens: 3 },
      { name: "Complete", promptTokens: 15, completionTokens: 0 },
      { name: "Zero", totalTokens: 0 },
      { name: "Unavailable" },
    ].map((trace) => ({ ...trace, status: "ok", timestamp: 100 })),
  }),
  fetchLogMetrics: async () => ({ source: "none", logs: [] }),
  fetchMemoryMetrics: async () => ({ source: "none" }),
}));
vi.mock("@/api/memory", () => ({ fetchMemorySessions: async () => [] }));

const storageKey = "overview-dashboard-layout";
afterEach(() => localStorage.removeItem(storageKey));

describe("Overview", () => {
  it.each([
    "{broken",
    JSON.stringify([{ i: "logs", x: 0, y: 0, h: 100, w: 12 }]),
  ])("ignores legacy coordinates %s", async (value) => {
    localStorage.setItem(storageKey, value);
    const wrapper = mount(OverviewView);
    await flushPromises();
    expect(
      wrapper
        .findAll("[data-panel]")
        .map((panel) => panel.attributes("data-panel")),
    ).toEqual([
      "throughput",
      "agents",
      "traces",
      "tokens",
      "metrics",
      "memory",
      "runs",
      "logs",
    ]);
    expect(wrapper.text()).toContain("Primary Agent");
    expect(wrapper.get('[data-panel="metrics"]').text()).toContain(
      "Memory metrics unavailable",
    );
    expect(wrapper.get('[data-panel="agents"]').text()).not.toContain("online");
    expect(
      wrapper.get('[data-panel="throughput"] li:last-child').text(),
    ).toContain("1 run");
    expect(wrapper.text()).toContain("run-123");
    expect(wrapper.text()).not.toContain("private prompt marker");
    expect(
      wrapper.find("[draggable=true],.vue-resizable-handle").exists(),
    ).toBe(false);
    expect(localStorage.getItem(storageKey)).toBe(value);
  });

  it("does not invent missing trace token counts", async () => {
    const wrapper = mount(OverviewView);
    await flushPromises();
    const labels = wrapper
      .get('[data-panel="traces"]')
      .findAll("p")
      .map((element) => element.text())
      .filter((text) => /tokens|prompt|completion/i.test(text));
    expect(labels).toEqual([
      "120 tokens",
      "3 prompt",
      "15 tokens · 15 prompt / 0 completion",
      "0 tokens",
      "Tokens not reported",
    ]);
  });

  it("distinguishes failed requests from a measured zero", async () => {
    vi.mocked(fetchAgentRuns).mockRejectedValueOnce(new Error("offline"));
    const wrapper = mount(OverviewView);
    await flushPromises();
    const values = wrapper
      .findAll("dd span:first-child")
      .map((item) => item.text());
    expect(values).toEqual(["—", "—", "0", "1"]);
    expect(wrapper.get('[data-panel="throughput"]').text()).toContain(
      "Run history unavailable",
    );
    expect(wrapper.get('[data-panel="runs"]').text()).toContain(
      "Run history unavailable",
    );
  });
});
