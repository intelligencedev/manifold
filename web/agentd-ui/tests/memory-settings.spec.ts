import { mount } from "@vue/test-utils";
import { describe, expect, it, vi } from "vitest";
import MemorySettingsPanel from "@/components/settings/MemorySettingsPanel.vue";
import type { AgentdSettings } from "@/api/client";
vi.mock("@/api/client", () => ({
  listSpecialists: vi.fn().mockResolvedValue([]),
}));
function panel() {
  const settings = {
    memoryEnabled: true,
    serverConfig: {
      memory: {
        retrieval: {
          includeRecent: false,
          timeoutMs: 500,
          maxTokensPerPrompt: 20,
        },
      },
      decisions: { endpoint: "https://example.invalid/v1/systemone" },
    },
  } as unknown as AgentdSettings;
  return mount(MemorySettingsPanel, {
    props: { settings },
    global: { stubs: { DropdownSelect: true } },
  });
}
describe("memory limits", () => {
  it("previews the saved limits and rejects incomplete and fractional drafts", async () => {
    const view = panel();
    const save = view.get("button");
    expect(view.text()).toContain("20 estimated tokens");
    for (const invalid of ["", "0", "-1", "1.5"]) {
      await view.get("#memory-token-limit").setValue(invalid);
      expect(save.attributes("disabled")).toBeDefined();
    }
    await view.get("#memory-token-limit").setValue("10");
    await view.get("#memory-retrieval-timeout").setValue("");
    expect(save.attributes("disabled")).toBeDefined();
    await view.get("#memory-retrieval-timeout").setValue("250");
    expect(view.text()).toContain("250 ms per retrieval");
    await save.trigger("click");
    const event = view.emitted("save")?.[0]?.[0];
    expect(event).toMatchObject({
      configPatch: {
        memory: {
          enabled: true,
          retrieval: { maxTokensPerPrompt: 10, timeoutMs: 250, includeRecent: false },
        },
      },
    });
    expect(event).not.toHaveProperty("memoryEnabled");
  });
  it("requires a separate choice to send saved episodes to the configured remote evaluator", async () => {
    const view = panel();
    await view.get("#memory-shadow").setValue(true);
    const optIn = view.get("#memory-shadow-remote");
    expect((optIn.element as HTMLInputElement).checked).toBe(false);
    await view.get("button").trigger("click");
    expect(view.emitted("save")?.[0]?.[0]).toMatchObject({
      configPatch: {
        memory: { evolving: { shadowWriteAllowedEndpoints: [] } },
      },
    });
    await optIn.setValue(true);
    await view.get("button").trigger("click");
    expect(view.emitted("save")?.[1]?.[0]).toMatchObject({
      configPatch: {
        memory: {
          evolving: {
            shadowWriteAllowedEndpoints: [
              "https://example.invalid/v1/systemone",
            ],
          },
        },
      },
    });
  });
});
