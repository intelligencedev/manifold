import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import EditSpecialistRoot from "@/components/specialists/EditSpecialistRoot.vue";
import type { Specialist } from "@/api/client";

const apiMocks = vi.hoisted(() => ({
  upsertSpecialist: vi.fn(),
  confirmDialog: vi.fn(),
}));

vi.mock("@/composables/dialogs", () => ({
  confirmDialog: apiMocks.confirmDialog,
}));
vi.mock("@/api/client", () => ({
  upsertSpecialist: apiMocks.upsertSpecialist,
}));

vi.mock("@/api/playground", () => ({
  listPrompts: async () => [{ id: "manifold", name: "manifold" }],
  listPromptVersions: async () => [
    { id: "manifold-1.0", promptId: "manifold", semver: "1.0" },
  ],
}));

vi.mock("@/api/secrets", () => ({
  listNamedSecrets: async () => [],
}));

vi.mock("@/api/tools", () => ({
  fetchToolCatalog: async () => [
    { name: "agent_response", description: "Return the final answer" },
    { name: "fetch", description: "Fetch a URL" },
    { name: "search", description: "Search the web" },
  ],
}));

const providerDefaults = {
  openai: {
    provider: "openai",
    baseURL: "https://api.openai.com/v1",
    model: "gpt-5",
  },
};

function baseSpecialist(overrides: Partial<Specialist> = {}): Specialist {
  return {
    id: 1,
    name: "coder",
    description: "Code specialist",
    provider: "openai",
    baseURL: "https://api.openai.com/v1",
    model: "gpt-5",
    summaryContextWindowTokens: 0,
    enableTools: true,
    imageGeneration: false,
    autoDiscover: null,
    paused: false,
    allowTools: [],
    system: "",
    extraHeaders: {},
    extraParams: {},
    teams: [],
    ...overrides,
  };
}

function mountEditor(initial: Specialist) {
  return mount(EditSpecialistRoot, {
    props: {
      initial,
      providerOptions: ["openai"],
      providerDefaults,
      availableTeams: [],
    },
    global: {
      stubs: {
        CodeEditor: {
          props: ["modelValue"],
          emits: ["update:modelValue", "blur"],
          template:
            '<textarea :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" @blur="$emit(\'blur\')" />',
        },
        KeyValueTableEditor: {
          props: ["modelValue"],
          emits: ["update:modelValue", "editJson", "blur"],
          template: "<div />",
        },
      },
    },
  });
}

async function clickSave(wrapper: ReturnType<typeof mountEditor>) {
  const saveButton = wrapper
    .findAll("button")
    .find((button) => button.text() === "Save");
  expect(saveButton).toBeTruthy();
  await saveButton!.trigger("click");
  await flushPromises();
}

describe("EditSpecialistRoot harness settings", () => {
  beforeEach(() => {
    apiMocks.upsertSpecialist.mockReset();
    apiMocks.upsertSpecialist.mockImplementation(async (sp: Specialist) => ({
      ...sp,
      id: sp.id ?? 1,
    }));
  });

  it("submits null harness when the per-specialist override is disabled", async () => {
    const wrapper = mountEditor(baseSpecialist());
    await flushPromises();

    await clickSave(wrapper);

    const payload = apiMocks.upsertSpecialist.mock.calls[0][0] as Specialist;
    expect(payload.harness).toBeNull();
  });

  it("persists the configured playground prompt reference", async () => {
    const wrapper = mountEditor(
      baseSpecialist({
        promptId: "manifold",
        promptVersionId: "manifold-1.0",
      }),
    );
    await flushPromises();

    await clickSave(wrapper);

    const payload = apiMocks.upsertSpecialist.mock.calls[0][0] as Specialist;
    expect(payload.promptId).toBe("manifold");
    expect(payload.promptVersionId).toBe("manifold-1.0");
  });

  it("submits workflow harness settings from the specialist editor", async () => {
    const wrapper = mountEditor(baseSpecialist());
    await flushPromises();

    await wrapper.find("#sp-harness-enabled").setValue(true);
    await flushPromises();
    await wrapper.find("select#sp-harness-mode").setValue("workflow");
    await wrapper.find("#sp-harness-max-retries").setValue("6");
    await wrapper.find("#sp-harness-max-tool-errors").setValue("4");
    await wrapper
      .find("#sp-harness-terminal-tools")
      .setValue("agent_response\nfinalize");
    await wrapper.find("#sp-harness-required-steps").setValue("search, fetch");
    await wrapper.find("#sp-harness-compact-keep").setValue("5");
    await wrapper.find("#sp-harness-phase-thresholds").setValue("0.5, 0.8");

    await clickSave(wrapper);

    const payload = apiMocks.upsertSpecialist.mock.calls[0][0] as Specialist;
    expect(payload.harness).toEqual({
      enabled: true,
      mode: "workflow",
      rescueEnabled: true,
      maxRetriesPerStep: 6,
      maxToolErrors: 4,
      terminalTools: ["agent_response", "finalize"],
      requiredSteps: ["search", "fetch"],
      toolPrerequisites: {},
      compact: {
        enabled: true,
        keepRecentSteps: 5,
        phaseThresholds: [0.5, 0.8],
      },
    });
  });

  it("keeps an edited draft through a cancelled discard without saving", async () => {
    const initial = baseSpecialist();
    const w = mountEditor(initial);
    await flushPromises();
    await w.get("#sp-harness-enabled").setValue(true);
    const cancel = w.findAll("button").find((b) => b.text() === "Cancel")!;
    apiMocks.confirmDialog
      .mockResolvedValueOnce(false)
      .mockResolvedValueOnce(true);
    await cancel.trigger("click");
    await flushPromises();
    expect(apiMocks.confirmDialog).toHaveBeenCalledOnce();
    expect(w.emitted("cancel")).toBeUndefined();
    expect(w.find("#sp-harness-mode").exists()).toBe(true);
    expect(initial.harness).toBeUndefined();
    await cancel.trigger("click");
    await flushPromises();
    expect(w.emitted("cancel")).toHaveLength(1);
    expect(apiMocks.upsertSpecialist).not.toHaveBeenCalled();
  });
  it("retains team membership and a named secret across create and reopen", async () => {
    const w = mountEditor(
      baseSpecialist({
        id: undefined,
        name: "",
        apiKeySecret: "fixture",
        teams: ["writing"],
      }),
    );
    await flushPromises();
    await w.get("#sp-name").setValue("editor");
    await w.get("#sp-harness-enabled").setValue(true);
    await w.get("#sp-harness-max-retries").setValue("7");
    await clickSave(w);
    const saved = apiMocks.upsertSpecialist.mock.calls[0]?.[0] as Specialist;
    expect(saved).toMatchObject({
      name: "editor",
      apiKeySecret: "fixture",
      teams: ["writing"],
      harness: { maxRetriesPerStep: 7 },
    });
    const reopened = mountEditor(saved);
    await flushPromises();
    expect(
      reopened.get<HTMLInputElement>("#sp-harness-max-retries").element.value,
    ).toBe("7");
  });
});
