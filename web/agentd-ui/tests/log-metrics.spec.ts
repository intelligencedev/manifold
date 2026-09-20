import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { defineComponent, ref } from "vue";
import { useLogMetrics } from "@/composables/observability/useLogMetrics";
import type { MetricsTimeRangeValue } from "@/composables/observability/useTokenMetrics";
import LogsPanel from "@/components/observability/LogsPanel.vue";
import { queryClient } from "./setupTests";

const { fetchLogMetrics } = vi.hoisted(() => ({
  fetchLogMetrics: vi.fn(),
}));

vi.mock("@/api/client", () => ({ fetchLogMetrics }));

describe("useLogMetrics", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    queryClient.clear();
    fetchLogMetrics.mockReset();
    fetchLogMetrics.mockResolvedValue({
      timestamp: 1,
      source: "process",
      logs: [],
    });
  });

  afterEach(() => {
    queryClient.clear();
    vi.useRealTimers();
  });

  it("refreshes the live Manifold log stream every second", async () => {
    const harness = defineComponent({
      setup() {
        useLogMetrics(ref<MetricsTimeRangeValue>("1h"));
        return () => null;
      },
    });
    const wrapper = mount(harness);

    await flushPromises();
    expect(fetchLogMetrics).toHaveBeenCalledTimes(1);

    await vi.advanceTimersByTimeAsync(1_000);
    await flushPromises();
    expect(fetchLogMetrics).toHaveBeenCalledTimes(2);

    wrapper.unmount();
    queryClient.clear();
  });

  it("renders newly appended file logs and opens the correct repeated event", async () => {
    const initial = {
      id: "file-startup",
      timestamp: 1_800_000_000,
      level: "info",
      message: "startup",
    };
    fetchLogMetrics.mockResolvedValue({ source: "file", logs: [initial] });
    const wrapper = mount(LogsPanel, {
      props: { timeRange: "1h" },
      global: {
        stubs: { DropdownSelect: true },
      },
    });
    try {
      await flushPromises();
      expect(wrapper.text()).toContain("startup");
      expect(wrapper.text()).toContain("Live");
      const repeated = {
        timestamp: initial.timestamp + 1,
        level: "info",
        message: "jev_evaluation",
      };
      fetchLogMetrics.mockResolvedValue({
        source: "file",
        logs: [
          { ...repeated, id: "file-second" },
          { ...repeated, id: "file-first" },
          initial,
        ],
      });
      await vi.advanceTimersByTimeAsync(1_000);
      await flushPromises();
      const rows = wrapper.findAll("button");
      expect(rows).toHaveLength(3);
      expect(rows[0].text()).toContain("jev_evaluation");
      expect(rows[1].text()).toContain("jev_evaluation");
      await rows[0].trigger("click");
      expect(wrapper.emitted("selectLog")).toEqual([
        [{ id: "file-second", window: "1h" }],
      ]);
    } finally {
      wrapper.unmount();
      queryClient.clear();
    }
    const calls = fetchLogMetrics.mock.calls.length;
    await vi.advanceTimersByTimeAsync(2_000);
    expect(fetchLogMetrics).toHaveBeenCalledTimes(calls);
  });
});
