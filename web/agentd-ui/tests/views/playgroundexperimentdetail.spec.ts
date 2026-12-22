import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import PlaygroundExperimentDetailView from "@/views/playground/PlaygroundExperimentDetailView.vue";

const api = vi.hoisted(() => ({
  runs: vi.fn(),
  results: vi.fn(),
}));

vi.mock("@/api/playground", () => ({
  getExperiment: async (id: string) => ({
    id,
    name: "Greeting",
    datasetId: "d",
    variants: [],
    createdAt: "2026-05-19T00:00:00Z",
  }),
  listExperimentRuns: api.runs,
  listRunResults: api.results,
}));

vi.mock("vue-router", () => ({
  useRoute: () => ({ params: { experimentId: "exp" } }),
  useRouter: () => ({ replace: vi.fn() }),
  RouterLink: { template: "<a><slot /></a>" },
}));

const run = (status: string, endedAt: string) => ({
  id: "run-1",
  experimentId: "exp",
  status,
  startedAt: "2026-05-19T00:00:00Z",
  endedAt,
});

describe("Playground experiment detail", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("follows a running run to its results without a reload", async () => {
    api.runs
      .mockResolvedValueOnce([run("running", "0001-01-01T00:00:00Z")])
      .mockResolvedValue([run("completed", "2026-05-19T00:00:05Z")]);
    api.results
      .mockResolvedValueOnce([])
      .mockResolvedValue([
        { id: "r", runId: "run-1", rowId: "ada", output: "Hello, Ada!" },
      ]);

    const wrapper = mount(PlaygroundExperimentDetailView, {
      global: { stubs: { RouterLink: true } },
    });
    await flushPromises();
    expect(wrapper.text()).toContain("Status running");
    expect(wrapper.text()).toContain("Completed: —");

    await vi.advanceTimersByTimeAsync(2000);
    await flushPromises();
    expect(wrapper.text()).toContain("Status completed");
    expect(wrapper.text()).toContain("Hello, Ada!");
    wrapper.unmount();
  });
});
