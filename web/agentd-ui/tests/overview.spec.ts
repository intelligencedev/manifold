import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";

import { observeWindow, startStreamLookup } from "@/lib/windowHealth";
import { fetchOverview, fetchEvents } from "@/api/diagnostics";
import { snapshotFixture, pageFixture } from "./fixtures/diagnostics";
vi.mock("@/api/diagnostics", () => ({
  windows: ["1h", "24h", "7d", "30d"],
  fetchOverview: vi.fn(async () => snapshotFixture()),
  fetchEvents: vi.fn(async () => pageFixture()),
}));
import OverviewView from "@/views/OverviewView.vue";

vi.mock("@/api/client", () => ({
  listSpecialists: async () => [
    { name: "Primary Agent", paused: false, model: "local" },
  ],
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
  it("keeps current activity separate from terminal outcomes and measured usage", async () => {
    const snapshot = snapshotFixture();
    snapshot.activeRuns = 1;
    snapshot.pendingInputs = 2;
    snapshot.runs = {
      ended: 12,
      success: 8,
      failed: 1,
      timeout: 1,
      cancelled: 2,
    };
    snapshot.successRate = 0.8;
    snapshot.measured = {
      input: 140,
      output: 30,
      attempts: 2,
      cached: 0,
      reasoning: 0,
    };
    snapshot.missingUsage = 1;
    snapshot.estimates = [
      { currency: "EUR", amount: 1, priced: 1 },
      { currency: "USD", amount: 2, priced: 1 },
    ];
    vi.mocked(fetchOverview).mockResolvedValueOnce(snapshot);
    const wrapper = mount(OverviewView);
    await flushPromises();
    expect(
      wrapper.findAll(".summary dd span:first-child").map((el) => el.text()),
    ).toEqual(["12", "80%", "1.5 s", "170"]);
    expect(wrapper.get(".summary").text()).toContain("1 active now");
    const costs = wrapper.findAll('[aria-label="Estimated cost by currency"] li');
    expect(costs.map((row) => row.text())).toEqual([
      "Estimated EUR 1 · 1 of 5 requests priced",
      "Estimated USD 2 · 1 of 5 requests priced",
    ]);
    expect(wrapper.get('[data-panel="attention"]').text()).toContain(
      "2 requests need input in Chat",
    );
    expect(wrapper.get('[data-panel="queue"]').text()).toContain(
      "2 pending chat requests",
    );
    wrapper.unmount();
  });
  it("shows separate browser failure, cancellation, partial and stale counts", async () => {
    const wrapper = mount(OverviewView);
    await flushPromises();
    const panel = wrapper.get('[data-panel="tools"]');
    const dialog = panel.get("dialog");
    expect(dialog.text()).toContain("2 active grants");
    expect(dialog.text()).toContain("Chrome · read");
    expect(dialog.findAll("tbody td").map((cell) => cell.text())).toEqual([
      "36",
      "3",
      "3",
      "4",
      "1",
      "4.3 s",
    ]);
    wrapper.unmount();
  });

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
      "outcomes",
      "attention",
      "latency",
      "usage",
      "tools",
      "queue",
      "runs",
      "diagnostics",
    ]);
    expect(wrapper.get('[data-panel="queue"]').text()).toContain(
      "Memory metrics unavailable",
    );
    expect(wrapper.get('[data-panel="attention"]').text()).not.toContain(
      "online",
    );
    expect(wrapper.get('[data-panel="outcomes"]').text()).toContain(
      "Succeeded",
    );
    expect(wrapper.get('[data-panel="runs"]').findAll("tbody tr")).toHaveLength(
      6,
    );
    expect(
      wrapper.findAll("dd span:first-child").map((el) => el.text()),
    ).toEqual(["36", "90.9%", "1.5 s", "120"]);
    expect(wrapper.get('[data-panel="usage"]').text()).toContain("2 estimated");
    await wrapper.get('[data-panel="outcomes"] button').trigger("click");
    expect(
      wrapper.get('[data-panel="outcomes"] tbody').findAll("tr"),
    ).toHaveLength(48);
    expect(
      wrapper.get('[data-panel="outcomes"] tbody').findAll("tr")[20].text(),
    ).toContain("—");
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Specialists")!
      .trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("Primary Agent");
    expect(wrapper.text()).not.toContain("private prompt marker");
    expect(
      wrapper.find("[draggable=true],.vue-resizable-handle").exists(),
    ).toBe(false);
    expect(localStorage.getItem(storageKey)).toBe(value);
  });

  it("does not invent missing trace token counts", async () => {
    const wrapper = mount(OverviewView);
    await flushPromises();
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Traces")!
      .trigger("click");
    await flushPromises();
    const labels = wrapper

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
    vi.mocked(fetchOverview).mockRejectedValueOnce(new Error("offline"));
    vi.mocked(fetchEvents).mockRejectedValue(new Error("offline"));
    const wrapper = mount(OverviewView);
    await flushPromises();
    const values = wrapper
      .findAll("dd span:first-child")
      .map((item) => item.text());
    expect(values).toEqual(["—", "—", "—", "—"]);
    expect(wrapper.get('[data-panel="outcomes"]').text()).toContain(
      "Local history unavailable",
    );
    expect(wrapper.get('[data-panel="runs"]').text()).toContain(
      "Run history unavailable",
    );
  });
});

it("does not infer activity when the host sent no observations", async () => {
  vi.mocked(fetchOverview).mockResolvedValueOnce(snapshotFixture());
  const wrapper = mount(OverviewView);
  await flushPromises();
  const toggle = wrapper
    .findAll("button")
    .find((b) => b.text() === "App activity");
  expect(toggle).toBeDefined();
  await toggle!.trigger("click");
  const panel = wrapper.get('[aria-label="App activity"]');
  expect(panel.text()).toContain("No app activity recorded");
  expect(panel.text()).not.toContain("0 starts");
  wrapper.unmount();
});

it("keeps current readings available with no historical activity", async () => {
  const fixture = snapshotFixture();
  fixture.host = {
    sampledAt: "2026-01-01T12:30:00Z",
    residentBytes: null,
    heapBytes: 64 * 2 ** 20,
    goroutines: 79,
    lastGCPauseSeconds: null,
    profileFreeBytes: 0,
  };
  vi.mocked(fetchOverview).mockResolvedValueOnce(fixture);
  const wrapper = mount(OverviewView);
  await flushPromises();
  await wrapper
    .findAll("button")
    .find((b) => b.text() === "App activity")!
    .trigger("click");
  const panel = wrapper.get('[aria-label="Current resources"]');
  expect(panel.text()).toContain("64.0 MiB");
  expect(panel.text()).toContain("0 B");
  expect(panel.text()).toContain("79");
  expect(panel.text().match(/Unavailable/g)).toHaveLength(2);
  expect(panel.get("time").attributes("datetime")).toBe(fixture.host.sampledAt);
  wrapper.unmount();
});

it("shows only window counts and distinguishes unsupported blocking observations", async () => {
  vi.stubGlobal("PerformanceObserver", undefined);
  const stop = observeWindow();
  try {
    window.dispatchEvent(
      new ErrorEvent("error", { message: "private-message" }),
    );
    startStreamLookup()(false);
    vi.mocked(fetchOverview).mockResolvedValueOnce(snapshotFixture());
    const wrapper = mount(OverviewView);
    await flushPromises();
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "App activity")!
      .trigger("click");
    const panel = wrapper.get('[aria-label="Window performance"]');
    expect(panel.text()).toContain("Unavailable");
    expect(panel.text()).toContain("1 of 1 failed");
    expect(panel.text()).not.toContain("private-message");
    wrapper.unmount();
  } finally {
    stop();
    vi.unstubAllGlobals();
  }
});
