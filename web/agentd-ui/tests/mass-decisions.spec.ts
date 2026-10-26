import { mount, flushPromises } from "@vue/test-utils";
import { VueQueryPlugin, QueryClient } from "@tanstack/vue-query";
import { describe, it, expect, vi, beforeEach } from "vitest";
import MassDecisionPanel from "@/components/mass/MassDecisionPanel.vue";
import { fetchMassEvents, saveMassDecision } from "@/api/mass";
vi.mock("@/api/mass", () => ({
  fetchMassEvents: vi.fn(),
  saveMassDecision: vi.fn(),
}));
vi.mock("@/api/decisions", () => ({
  getDecisionDefaults: vi
    .fn()
    .mockResolvedValue([
      {
        protocol: "openai",
        endpoint: "https://api.openai.com/v1/decisions",
        model: "gpt-6-luna",
        label: "OpenAI",
      },
    ]),
}));
vi.mock("@/api/secrets", () => ({
  listNamedSecrets: vi.fn().mockResolvedValue([{ name: "key" }]),
}));
const config = {
  mode: "shadow" as const,
  protocol: "systemone" as const,
  endpoint: "http://127.0.0.1:8899/v1/systemone",
  model: "d3",
  maxComparisons: 50,
  maxInputBytes: 10000,
  timeoutSeconds: 30,
};
function render(running = false) {
  return mount(MassDecisionPanel, {
    props: { studyId: "s", config, running },
    global: {
      plugins: [
        [
          VueQueryPlugin,
          {
            queryClient: new QueryClient({
              defaultOptions: { queries: { retry: false } },
            }),
          },
        ],
      ],
    },
  });
}
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(fetchMassEvents).mockResolvedValue({
    studyId: "s",
    feedback: [],
    judgments: [],
  });
  vi.mocked(saveMassDecision).mockResolvedValue(config);
});
describe("MASS decision experiments", () => {
  it("saves provider presets without extra fields or old credentials", async () => {
    const wrapper = render();
    await flushPromises();
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "OpenAI")!
      .trigger("click");
    await wrapper.find("form").trigger("submit");
    await flushPromises();
    expect(saveMassDecision).toHaveBeenCalledWith("s", {
      ...config,
      protocol: "openai",
      endpoint: "https://api.openai.com/v1/decisions",
      model: "gpt-6-luna",
      apiKeySecret: "",
    });
    expect(wrapper.text()).toContain("Settings saved");
    wrapper.unmount();
  });
  it("excludes failures and skips from paired agreement and shows feedback", async () => {
    vi.mocked(fetchMassEvents).mockResolvedValue({
      studyId: "s",
      feedback: [],
      judgments: ["ok", "error", "skipped"].map((status, i) => ({
        id: String(i),
        studyId: "s",
        kind: "decision_shadow",
        judge: "decision",
        createdAt: "today",
        preference: { winner: "B", rationale: "Missing evidence" },
        decision: {
          stage: "rank",
          config,
          status: status as "ok" | "error" | "skipped",
          winner: status === "ok" ? "A" : undefined,
          inputHash: "hash",
          inputBytes: 100,
          primaryMs: 400,
          elapsedMs: 10,
        },
      })),
    });
    const wrapper = render();
    await flushPromises();
    expect(wrapper.text()).toContain("0%");
    expect(wrapper.text()).toContain("1 valid pairs");
    expect(wrapper.text()).toContain("DISAGREE");
    expect(wrapper.text()).toContain("Missing evidence");
    wrapper.unmount();
  });
  it("disables settings while a phase runs", async () => {
    const wrapper = render(true);
    await flushPromises();
    expect(wrapper.find("fieldset").attributes()).toHaveProperty("disabled");
    expect(wrapper.find('button[type="submit"]').attributes()).toHaveProperty(
      "disabled",
    );
    wrapper.unmount();
  });
});
