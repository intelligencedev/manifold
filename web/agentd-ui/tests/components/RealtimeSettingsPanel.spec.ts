import { flushPromises, mount } from "@vue/test-utils";
import { describe, expect, it, vi } from "vitest";

const apiMocks = vi.hoisted(() => ({
  fetchRealtimeSettings: vi.fn(async () => ({
    revision: 3,
    config: { mode: "cascaded" as const, activeProfileId: "", profiles: [] },
    adapters: [
      {
        id: "llamacpp_omni",
        displayName: "llama.cpp-omni (MiniCPM-o / comni)",
        description: "Local full-duplex server",
        defaultEndpoint: "ws://127.0.0.1:19095/backend",
        defaultSystemPrompt: "Short spoken answers.",
        defaultInputSampleRate: 16000,
        defaultOutputSampleRate: 24000,
        defaultChunkMs: 1000,
        defaultInitTimeoutSeconds: 120,
        defaultInputEncoding: "f32le" as const,
        defaultOutputEncoding: "f32le" as const,
        capabilities: {
          fullDuplex: true,
          halfDuplex: true,
          audioIn: true,
          audioOut: true,
          videoIn: true,
          textIn: true,
          toolCalling: true,
          explicitInterrupt: false,
          requiresSilenceSync: true,
          supportsBudgets: true,
          requiresCredential: false,
          supportsModelField: false,
          supportsVoiceField: false,
          inputEncodings: ["f32le" as const],
          outputEncodings: ["f32le" as const],
        },
      },
    ],
  })),
  saveRealtimeSettings: vi.fn(async (_rev: number, config: unknown) => ({
    revision: 4,
    config,
    adapters: [],
  })),
  testRealtimeProfile: vi.fn(async () => ({
    ok: true,
    engine: "comni",
    latencyMs: 12,
    detail: "Engine comni status: ok",
  })),
}));

vi.mock("@/api/tools", () => ({
  fetchToolCatalog: vi.fn(async () => [
    { name: "web_search", description: "Search the web" },
    { name: "file_read", description: "Read files from disk" },
    { name: "agent_call", description: "Delegate to a Manifold agent" },
  ]),
}));

vi.mock("@/api/realtimeNative", async () => {
  const actual = await vi.importActual<typeof import("@/api/realtimeNative")>(
    "@/api/realtimeNative",
  );
  return {
    ...actual,
    fetchRealtimeSettings: apiMocks.fetchRealtimeSettings,
    saveRealtimeSettings: apiMocks.saveRealtimeSettings,
    testRealtimeProfile: apiMocks.testRealtimeProfile,
  };
});

import RealtimeSettingsPanel from "@/components/settings/RealtimeSettingsPanel.vue";

describe("RealtimeSettingsPanel", () => {
  it("adds a MiniCPM-o profile, tests connection, and saves settings", async () => {
    const wrapper = mount(RealtimeSettingsPanel, {
      props: { secrets: [{ name: "OPENAI_KEY", value: "" }] as never },
    });
    await flushPromises();

    const addBtn = wrapper
      .findAll("button")
      .find((b) => b.text().includes("MiniCPM-o"));
    expect(addBtn).toBeTruthy();
    await addBtn!.trigger("click");
    await flushPromises();

    expect(wrapper.find("#rt-endpoint-0").element).toHaveProperty(
      "value",
      "ws://127.0.0.1:19095/backend",
    );
    await wrapper
      .get("#rt-endpoint-0")
      .setValue("ws://192.168.1.10:19095/backend");

    const testBtn = wrapper
      .findAll("button")
      .find((b) => b.text().includes("Test connection"));
    expect(testBtn).toBeTruthy();
    await testBtn!.trigger("click");
    await flushPromises();

    expect(apiMocks.testRealtimeProfile).toHaveBeenCalledTimes(1);
    expect(wrapper.text()).toContain("Connected (comni, 12 ms)");

    // Configure Allow list + Tool search and pick a tool from the catalog.
    const allowListRadio = wrapper
      .findAll('input[type="radio"]')
      .find((r) => (r.element as HTMLInputElement).value === "allow-list");
    expect(allowListRadio).toBeTruthy();
    await allowListRadio!.setValue(true);
    await flushPromises();

    await wrapper.get("#rt-tool-search-0").setValue(true);
    await wrapper.get("#rt-tools-filter-0").setValue("web");
    await flushPromises();

    const toolCheckboxes = wrapper
      .findAll('input[type="checkbox"]')
      .filter((c) => c.element.closest("label")?.textContent?.includes("web_search"));
    expect(toolCheckboxes.length).toBe(1);
    await toolCheckboxes[0].setValue(true);
    await flushPromises();

    const saveBtn = wrapper
      .findAll("button")
      .find((b) => b.text().includes("Save Realtime Settings"));
    expect(saveBtn).toBeTruthy();
    await saveBtn!.trigger("click");
    await flushPromises();

    expect(apiMocks.saveRealtimeSettings).toHaveBeenCalledTimes(1);
    const savedPayload = apiMocks.saveRealtimeSettings.mock.calls[0][1] as {
      profiles: Array<{
        toolPolicy?: string;
        toolSearch?: boolean;
        toolAllowList?: string[];
      }>;
    };
    expect(savedPayload.profiles[0].toolPolicy).toBe("allow-list");
    expect(savedPayload.profiles[0].toolSearch).toBe(true);
    expect(savedPayload.profiles[0].toolAllowList).toEqual(["web_search"]);
    expect(wrapper.emitted("saved")?.[0]).toEqual([3, 4]);
  });
});
