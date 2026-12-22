import { effectScope } from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { useSettingsDraft } from "@/composables/useSettingsDraft";
import { normalizeAgentdSettings } from "@/config/settingsDraft";
const api = vi.hoisted(() => ({
  fetchAgentdSettings: vi.fn(),
  updateAgentdSettings: vi.fn(),
}));
vi.mock("@/api/client", () => api);
vi.mock("@/stores/tts", () => ({
  useTtsStore: () => ({ loadServerSettings: vi.fn() }),
}));
afterEach(() => vi.resetAllMocks());

async function fixture() {
  const scope = effectScope();
  const model = scope.run(() => useSettingsDraft("desktop"))!;
  api.fetchAgentdSettings.mockResolvedValueOnce({
    settingsRevision: 4,
    summaryInstructions: "initial",
    maxSteps: 6,
  });
  await model.loadAgentdSettings();
  return { scope, model };
}

it("preserves an unrelated edit on group save and updates revision without submitting the full form", async () => {
  const { scope, model } = await fixture();
  model.agentdSettings.value.summaryInstructions = "draft";
  api.updateAgentdSettings.mockResolvedValueOnce({
    settingsRevision: 5,
    summaryInstructions: "initial",
    maxSteps: 6,
  });
  await model.saveConfigGroup("stt", { engine: "openai" });
  expect(api.updateAgentdSettings).toHaveBeenCalledWith({
    settingsRevision: 4,
    configPatch: { stt: { engine: "openai" } },
  });
  expect(model.agentdSettings.value.settingsRevision).toBe(5);
  expect(model.agentdSettings.value.summaryInstructions).toBe("draft");
  model.executionSaved(5, 6);
  await model.saveAgentdSettings();
  expect(api.updateAgentdSettings).toHaveBeenLastCalledWith({
    summaryInstructions: "draft",
    settingsRevision: 6,
  });
  scope.stop();
});
it("keeps changes made during save, suppresses duplicate clicks and reports stale state without response data", async () => {
  const { scope, model } = await fixture();
  let deliver!: (response: unknown) => void;
  api.updateAgentdSettings.mockReturnValueOnce(
    new Promise((resolve) => {
      deliver = resolve;
    }),
  );
  model.agentdSettings.value.summaryInstructions = "first";
  const done = model.saveAgentdSettings();
  model.agentdSettings.value.summaryInstructions = "second";
  await model.saveAgentdSettings();
  expect(api.updateAgentdSettings).toHaveBeenCalledOnce();
  deliver({ summaryInstructions: "first", settingsRevision: 4, maxSteps: 6 });
  await done;
  expect(model.agentdSettings.value.summaryInstructions).toBe("second");
  api.updateAgentdSettings.mockRejectedValueOnce({
    response: { status: 409, data: { error: "private" } },
  });
  await model.saveConfigGroup("tts", { engine: "born" });
  expect(model.agentdSaveError.value).toContain("Reload");
  expect(model.agentdSaveError.value).not.toContain("private");
  expect(model.agentdSuccess.value).toBe("");
  scope.stop();
});
it("does not silently share default objects between drafts", () => {
  const one = normalizeAgentdSettings();
  one.serverConfig.extra = 1;
  expect(normalizeAgentdSettings().serverConfig).not.toHaveProperty("extra");
});

it("saves the unified desktop memory groups once with the current revision", async () => {
  const { scope, model } = await fixture();
  api.updateAgentdSettings.mockResolvedValueOnce({
    settingsRevision: 5,
    memoryEnabled: true,
  });
  const evolving = { projectReuse: true };
  const memory = { enabled: true, evolving };
  const transit = { defaultListLimit: 15 };
  await model.saveMemorySettings({
    configPatch: {
      memory,
      transit,
      evolvingMemory: evolving,
      magma: {},
      beliefMemory: {},
    },
  });
  expect(api.updateAgentdSettings).toHaveBeenCalledWith({
    settingsRevision: 4,
    configPatch: { memory, transit },
  });
  expect(model.agentdSettings.value.settingsRevision).toBe(5);
  expect(model.agentdSuccess.value).toContain("Restart");
  scope.stop();
});

it("submits the exact Decisions pair with its desktop revision", async () => {
  const { scope, model } = await fixture();
  const decisions = {
    endpoint: "https://example.invalid/v1/decisions",
    model: "sample",
  };
  api.updateAgentdSettings.mockResolvedValueOnce({ settingsRevision: 5 });
  await model.saveConfigGroup("decisions", decisions);
  expect(api.updateAgentdSettings).toHaveBeenLastCalledWith({
    settingsRevision: 4,
    configPatch: { decisions },
  });
  scope.stop();
});

it("saves changed prompt fields and summarization fields sequentially with updated revision", async () => {
  const { scope, model } = await fixture();
  model.agentdSettings.value.summaryMinKeepLastMessages = 8;
  model.agentdSettings.value.promptMemoryInstructions = "Keep tags";
  model.agentdSettings.value.summaryInstructions = "Compact";
  api.updateAgentdSettings
    .mockResolvedValueOnce({
      settingsRevision: 5,
      promptMemoryInstructions: "Keep tags",
      summaryInstructions: "Compact",
      summaryMinKeepLastMessages: 4,
    })
    .mockResolvedValueOnce({
      settingsRevision: 6,
      promptMemoryInstructions: "Keep tags",
      summaryInstructions: "Compact",
      summaryMinKeepLastMessages: 8,
    });
  await model.saveAgentdSettings();
  expect(api.updateAgentdSettings).toHaveBeenNthCalledWith(1, {
    promptMemoryInstructions: "Keep tags",
    summaryInstructions: "Compact",
    settingsRevision: 4,
  });
  expect(api.updateAgentdSettings).toHaveBeenNthCalledWith(2, {
    summaryMinKeepLastMessages: 8,
    settingsRevision: 5,
  });
  expect(model.agentdSuccess.value).toContain("Restart");
  expect(model.agentdSuccess.value).toContain("Summarization saved");
  expect(model.hasDraftChanges.value).toBe(false);
  expect(model.agentdSettings.value.summaryMinKeepLastMessages).toBe(8);
  scope.stop();
});

it.each(["models", "archaeology", "harness", "skillState"])(
  "sends only %s and its revision",
  async (group) => {
    const { scope, model } = await fixture();
    api.updateAgentdSettings.mockResolvedValueOnce({ settingsRevision: 5 });
    await model.saveConfigGroup(group, {});
    expect(api.updateAgentdSettings).toHaveBeenLastCalledWith({
      settingsRevision: 4,
      configPatch: { [group]: {} },
    });
    expect(model.agentdSuccess.value).toContain(
      group === "models" ? "active" : "Restart",
    );
    scope.stop();
  },
);

it("isolates summary changes and binds the credential to the provider", async () => {
  const { scope, model } = await fixture();
  model.agentdSettings.value.summaryUrl = "https://summary.example/v1";
  model.agentdSettings.value.summaryModel = "compact";
  model.agentdSettings.value.lexMinifyEnabled = true;
  api.updateAgentdSettings.mockResolvedValueOnce({
    settingsRevision: 5,
    summaryUrl: "https://summary.example/v1",
    summaryModel: "compact",
  });
  await model.saveAgentdSettings();
  expect(api.updateAgentdSettings).toHaveBeenLastCalledWith({
    settingsRevision: 4,
    summaryModel: "compact",
    summaryUrl: "https://summary.example/v1",
    summaryApiKeySecret: "",
  });
  expect(model.agentdSettings.value.lexMinifyEnabled).toBe(true);
  expect(model.agentdSuccess.value).toContain("unsaved");
  scope.stop();
});

it("keeps terminal limits off the ranking request and sends only edits", async () => {
  const { scope, model } = await fixture();
  model.agentdSettings.value.rerankBaseUrl = "https://rank.example";
  model.agentdSettings.value.maxTerminalSessions = 6;
  api.updateAgentdSettings.mockResolvedValueOnce({
    settingsRevision: 5,
    rerankBaseUrl: "https://rank.example",
  });
  await model.saveAgentdSettings();
  expect(api.updateAgentdSettings).toHaveBeenLastCalledWith({
    settingsRevision: 4,
    rerankBaseUrl: "https://rank.example",
    rerankApiKeySecret: "",
  });
  expect(model.agentdSettings.value.maxTerminalSessions).toBe(6);
  api.updateAgentdSettings.mockResolvedValueOnce({
    settingsRevision: 6,
    maxTerminalSessions: 6,
  });
  await model.saveAgentdSettings();
  expect(api.updateAgentdSettings).toHaveBeenLastCalledWith({
    settingsRevision: 5,
    maxTerminalSessions: 6,
  });
  expect(model.agentdSuccess.value).toContain("Restart");
  scope.stop();
});
