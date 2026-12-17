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
    const costs = wrapper.findAll(
      '[aria-label="Estimated cost by currency"] li',
    );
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

  it("pages provider calls and logs with cursors and no invented tokens", async () => {
    const call = {
      event: "provider.attempt.ended",
      message: "Provider attempt ended.",
      run_id: "run_1",
      provider: "openai",
      outcome: "success",
      duration_ms: 900,
    };
    const calls = [
      { ...call, usage_state: "measured", input_tokens: 15, output_tokens: 0 },
      { ...call, usage_state: "unavailable" },
      {
        ...call,
        usage_state: "measured",
        input_tokens: 100,
        output_tokens: 20,
        estimated_cost: 0.0123,
        cost_currency: "USD",
        provider_try: 2,
      },
    ].map((event, i) => ({
      ...event,
      event_id: "ev_c" + i,
      time: new Date(Date.UTC(2026, 11, 13, 23, 40 - i)).toISOString(),
    }));
    vi.mocked(fetchEvents).mockImplementation(async (_w, filters) =>
      filters.kind === "provider.attempt.ended"
        ? filters.cursor
          ? { events: [], partial: false }
          : { events: calls, partial: false, next: "older" }
        : pageFixture(),
    );
    const wrapper = mount(OverviewView);
    await flushPromises();
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Traces")!
      .trigger("click");
    await flushPromises();
    const panel = wrapper.get('[aria-label="Traces"]');
    const rows = panel.findAll("tbody tr").map((row) =>
      row
        .findAll("td")
        .slice(1)
        .map((cell) => cell.text()),
    );
    expect(rows).toEqual([
      ["openai", "success", "0.90 s", "15", "Not priced"],
      ["openai", "success", "0.90 s", "Unavailable", "Not priced"],
      ["openai · try 2", "success", "0.90 s", "120", "Estimated USD 0.0123"],
    ]);
    await panel
      .findAll("button")
      .find((b) => b.text() === "Older")!
      .trigger("click");
    await flushPromises();
    expect(vi.mocked(fetchEvents)).toHaveBeenLastCalledWith(
      "24h",
      expect.objectContaining({
        kind: "provider.attempt.ended",
        cursor: "older",
        limit: 25,
      }),
      expect.anything(),
    );
    expect(panel.text()).toContain("No provider calls recorded");

    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Logs")!
      .trigger("click");
    await flushPromises();
    const logs = wrapper.get('[aria-label="Logs"]');
    await logs.get('select[aria-label="Minimum severity"]').setValue("error");
    await flushPromises();
    expect(vi.mocked(fetchEvents)).toHaveBeenLastCalledWith(
      "24h",
      expect.objectContaining({ level: "error", cursor: undefined }),
      expect.anything(),
    );
    expect(logs.text()).not.toContain("private prompt marker");
    wrapper.unmount();
    vi.mocked(fetchEvents).mockImplementation(async () => pageFixture());
  });

  it("applies the dashboard layout to every panel", async () => {
    const wrapper = mount(OverviewView);
    await flushPromises();
    const scopeOf = (el: Element) =>
      el.getAttributeNames().find((name) => name.startsWith("data-v-"));
    const scope = scopeOf(wrapper.get(".dashboard").element);
    expect(scope).toBeTruthy();
    // Scoped layout rules reach a child panel only through its single root.
    // A panel without the scope falls into one of twelve grid tracks.
    const panels = wrapper.findAll(".dashboard > [data-panel]");
    expect(panels.length).toBe(8);
    for (const panel of panels) {
      expect(
        panel.element.hasAttribute(scope!),
        panel.attributes("data-panel"),
      ).toBe(true);
    }
  });

  it("ranks advisory items and keeps current health apart from history", async () => {
    const snapshot = snapshotFixture();
    snapshot.dropped = 4;
    snapshot.pendingInputs = 1;
    snapshot.queue = { queued: 0, running: 0, waiting: 2 };
    snapshot.attempts = {
      ended: 9,
      success: 6,
      failed: 2,
      timeout: 1,
      cancelled: 0,
    };
    snapshot.host = {
      sampledAt: "2026-12-13T23:59:59Z",
      heapBytes: 1,
      goroutines: 1,
      lastGCPauseSeconds: null,
      residentBytes: null,
      profileFreeBytes: 512 * 2 ** 20,
    };
    snapshot.lifecycle = {
      starts: 3,
      launches: { ended: 3, success: 2, failed: 1, timeout: 0, cancelled: 0 },
      startup: { samples: 2, medianSeconds: 1, p95Seconds: null },
      shows: 0,
      hides: 0,
      handoffs: 0,
      trayFailures: 1,
      sleeps: 0,
      wakes: 0,
      shutdownsStarted: 0,
    };
    vi.mocked(fetchOverview).mockResolvedValueOnce(snapshot);
    const wrapper = mount(OverviewView);
    await flushPromises();
    const items = wrapper
      .findAll("[data-attention]")
      .map((item) => item.attributes("data-attention"));
    expect(items).toEqual([
      "collection",
      "launch",
      "disk",
      "failed",
      "timeout",
      "provider",
      "input",
      "waiting",
      "tray",
    ]);
    const attention = wrapper.get('[data-panel="attention"]');
    expect(attention.text()).toContain("3 provider requests failed");
    expect(attention.text()).toContain("512 MiB free");
    expect(wrapper.get('[data-testid="collection-health"]').text()).toBe(
      "Now: Collection interrupted",
    );
    await attention.get('[data-attention="provider"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('[aria-label="Traces"]').exists()).toBe(true);
    wrapper.unmount();
  });

  it("keeps the attention space and reports healthy recording when all clear", async () => {
    const snapshot = snapshotFixture();
    snapshot.runs = {
      ended: 3,
      success: 3,
      failed: 0,
      timeout: 0,
      cancelled: 0,
    };
    vi.mocked(fetchOverview).mockResolvedValueOnce(snapshot);
    const wrapper = mount(OverviewView);
    await flushPromises();
    expect(wrapper.findAll("[data-attention]")).toHaveLength(0);
    expect(wrapper.get('[data-panel="attention"]').text()).toContain(
      "No issues in recorded activity.",
    );
    expect(wrapper.get('[data-testid="collection-health"]').text()).toBe(
      "Now: Recording locally",
    );
    wrapper.unmount();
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
