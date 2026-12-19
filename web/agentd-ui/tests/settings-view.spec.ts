import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { desktopMCPOAuthCompletedEvent } from "@/lib/desktopMCPOAuth";
import {
  DesktopNotifications,
  emitNative,
  nativeListeners,
  openURL,
  resetNative,
} from "./support/native";

const mcpMocks = vi.hoisted(() => ({
  createMCPServer: vi.fn(),
  deleteMCPServer: vi.fn(),
  listMCPServers: vi.fn().mockResolvedValue([]),
  startMCPOAuth: vi.fn(),
}));

vi.hoisted(() => {
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: () => ({
      matches: false,
      addEventListener: () => {},
      removeEventListener: () => {},
    }),
  });
});

vi.mock("@/api/client", () => ({
  fetchAgentdSettings: vi.fn().mockResolvedValue({
    serverConfig: { memory: { enabled: true, retrieval: { timeoutMs: 50 } } },
    configSource: "memory:\n  enabled: true\n",
  }),
  updateAgentdSettings: vi.fn(),
  fetchPromptPreview: vi.fn(),
  listSpecialists: vi.fn().mockResolvedValue([]),
  listSpecialistDefaults: vi.fn().mockResolvedValue({
    openai: { baseURL: "https://api.openai.com/v1" },
    anthropic: { baseURL: "https://api.anthropic.com" },
  }),
}));

vi.mock("@/api/secrets", () => ({
  listNamedSecrets: vi
    .fn()
    .mockResolvedValue([{ name: "anthropic-key", description: "Summary" }]),
}));

vi.mock("@/api/mcp", () => ({
  ...mcpMocks,
}));

import SettingsView from "@/views/SettingsView.vue";
import {
  fetchAgentdSettings,
  fetchPromptPreview,
  updateAgentdSettings,
} from "@/api/client";

afterEach(() => {
  document.documentElement.removeAttribute("data-host");
  window.localStorage.clear();
  vi.clearAllMocks();
  mcpMocks.listMCPServers.mockResolvedValue([]);
});

function settingsNavButton(wrapper: ReturnType<typeof mount>, label: string) {
  const button = wrapper
    .findAll("aside nav button")
    .find((candidate) => candidate.text() === label);
  if (!button) throw new Error(`Missing settings navigation item: ${label}`);
  return button;
}

describe("SettingsView", () => {
  it("filters sections and restores navigation without changing the selected section", async () => {
    const wrapper = mount(SettingsView);
    await flushPromises();
    const search = wrapper.get('input[aria-label="Search settings"]');
    await search.setValue("sandbox");
    expect(wrapper.findAll("aside nav button")).toHaveLength(1);
    await search.trigger("keydown", { key: "Enter" });
    await search.trigger("keydown", { key: "Escape" });
    expect(settingsNavButton(wrapper, "General").exists()).toBe(true);
    expect(
      settingsNavButton(wrapper, "Timeouts & Safety").attributes("aria-current"),
    ).toBe("page");
    wrapper.unmount();
  });

  it("lets the operator choose the next-start sandbox mode while reporting the running one", async () => {
    vi.mocked(fetchAgentdSettings).mockResolvedValueOnce({
      sandboxMode: "off",
      sandboxModeEffective: "off",
      sandboxModePending: "enforced",
      sandboxModeSource: "flag",
      sandboxEnabled: false,
    } as Awaited<ReturnType<typeof fetchAgentdSettings>>);
    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Timeouts & Safety").trigger("click");
    const mode = wrapper.find<HTMLSelectElement>("#sandbox-mode");
    // The select edits the next-start mode; it starts from the persisted
    // next-start value and is enabled for editing.
    expect(mode.element.disabled).toBe(false);
    expect(mode.element.value).toBe("enforced");
    expect(wrapper.text()).toContain("source: flag");
    expect(wrapper.text()).toContain("Running now: off");
    expect(wrapper.text()).toContain(
      "Saved next-start configuration: enforced",
    );
    expect(wrapper.text()).toContain("Restart required");

    await mode.setValue("permissive");
    expect(wrapper.text()).toContain("Unsaved mode: permissive");
    vi.mocked(updateAgentdSettings).mockResolvedValueOnce({
      openaiSummaryModel: "",
      sandboxMode: "off",
      sandboxModeEffective: "off",
      sandboxModePending: "permissive",
      sandboxModeSource: "flag",
    } as Awaited<ReturnType<typeof updateAgentdSettings>>);
    await wrapper
      .findAll("button")
      .find((button) => button.text() === "Save Changes")
      ?.trigger("click");
    await flushPromises();

    // The running-mode echo is untouched; the choice travels as the pending
    // next-start mode that the server persists to exec.sandbox.mode.
    expect(updateAgentdSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        sandboxMode: "off",
        sandboxModePending: "permissive",
      }),
    );
    expect(mode.element.value).toBe("permissive");
    expect(wrapper.text()).toContain(
      "Saved next-start configuration: permissive",
    );
    expect(wrapper.text()).toContain("Restart required");
    expect(wrapper.text()).toContain("Running now: off");
    expect(wrapper.text()).not.toContain("Unsaved mode");
    wrapper.unmount();
  });

  it("warns when off is selected and keeps a failed save unsaved", async () => {
    vi.mocked(fetchAgentdSettings).mockResolvedValueOnce({
      sandboxMode: "enforced",
      sandboxModeEffective: "enforced",
      sandboxModePending: "enforced",
    } as Awaited<ReturnType<typeof fetchAgentdSettings>>);
    const failure = new Error("Save failed");
    vi.mocked(updateAgentdSettings).mockRejectedValueOnce(failure);
    const logged = vi.spyOn(console, "error").mockImplementation(() => {});
    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Timeouts & Safety").trigger("click");
    const mode = wrapper.find<HTMLSelectElement>("#sandbox-mode");
    await mode.setValue("off");
    expect(wrapper.find('[role="alert"]').text()).toContain(
      "agents can modify any file this OS user can access",
    );
    expect(wrapper.find('[role="alert"]').text()).toContain(
      "including credentials",
    );
    await wrapper
      .findAll("button")
      .find((button) => button.text() === "Save Changes")
      ?.trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("Unsaved mode: off");
    expect(wrapper.text()).toContain("Running now: enforced");
    expect(logged).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain("Unable to save settings");
    wrapper.unmount();
  });

  it("uses the config default when launch flags selected off and leaves an untouched mode out of saves", async () => {
    vi.mocked(fetchAgentdSettings).mockResolvedValueOnce({
      sandboxMode: "off",
      sandboxModeEffective: "off",
      sandboxModeSource: "flag",
    } as Awaited<ReturnType<typeof fetchAgentdSettings>>);
    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Timeouts & Safety").trigger("click");
    expect(wrapper.find<HTMLSelectElement>("#sandbox-mode").element.value).toBe(
      "enforced",
    );
    await wrapper
      .findAll("button")
      .find((button) => button.text() === "Save Changes")
      ?.trigger("click");
    await flushPromises();
    expect(updateAgentdSettings).toHaveBeenCalled();
    expect(
      vi.mocked(updateAgentdSettings).mock.calls[0]?.[0],
    ).not.toHaveProperty("sandboxModePending");
    wrapper.unmount();
  });

  it("keeps runtime execution controls together in the safety section", async () => {
    const wrapper = mount(SettingsView);
    await flushPromises();

    await settingsNavButton(wrapper, "Timeouts & Safety").trigger("click");

    expect(wrapper.text()).toContain("Sandbox");
    expect(wrapper.text()).toContain("Terminal Sessions");
    expect(wrapper.text()).toContain("Network Domains");
    expect(wrapper.text()).toContain("Read Paths");
    expect(wrapper.find("#sandbox-read-paths").exists()).toBe(true);
  });
  it("shows the complete memory stack even when a subsystem is disabled", async () => {
    const wrapper = mount(SettingsView);
    await flushPromises();

    await settingsNavButton(wrapper, "Memory").trigger("click");

    // Headings follow MemorySettingsPanel: one master switch plus a card per
    // memory job, and Transit alongside them.
    expect(wrapper.text()).toContain("Agent memory");
    expect(wrapper.text()).toContain("Evolving");
    expect(wrapper.text()).toContain("Belief");
    expect(wrapper.text()).toContain("MAGMA");
    expect(wrapper.text()).toContain("Transit memory");
  });

  it("uses one canonical model and endpoint field for summarization", async () => {
    const wrapper = mount(SettingsView);
    await flushPromises();

    await settingsNavButton(wrapper, "Summarization").trigger("click");

    expect(wrapper.findAll("#summary-model")).toHaveLength(1);
    expect(wrapper.findAll("#summary-url")).toHaveLength(1);
  });

  it("offers the specialist provider list and a secret picker for summarization", async () => {
    const wrapper = mount(SettingsView);
    await flushPromises();

    await settingsNavButton(wrapper, "Summarization").trigger("click");
    await flushPromises();

    const optionValues = (id: string) =>
      wrapper
        .findAll(`select#${id} option`)
        .map((option) => (option.element as HTMLOptionElement).value);

    expect(optionValues("summary-provider")).toEqual(
      expect.arrayContaining(["anthropic", "openai"]),
    );

    // Switching providers seeds the endpoint with that provider's default.
    await wrapper.find("select#summary-provider").setValue("anthropic");
    await flushPromises();
    expect(
      (wrapper.find("#summary-url").element as HTMLInputElement).value,
    ).toBe("https://api.anthropic.com");

    expect(optionValues("summary-api-key-secret")).toEqual([
      "",
      "anthropic-key",
    ]);
  });

  // Archaeology is a memory lane, so it lives inside Memory rather than behind
  // its own nav entry.
  it("shows archaeology controls inside the memory settings view", async () => {
    const wrapper = mount(SettingsView);
    await flushPromises();

    const navLabels = wrapper
      .findAll("nav button, aside button")
      .map((button) => button.text());
    expect(navLabels).not.toContain("Archaeology");

    await settingsNavButton(wrapper, "Memory").trigger("click");

    expect(wrapper.text()).toContain("Context archaeology");
    expect(wrapper.find("pre").exists()).toBe(false);
  });

  it("deletes an MCP server from the MCP Servers section", async () => {
    mcpMocks.listMCPServers
      .mockResolvedValueOnce([
        {
          id: 7,
          name: "brave",
          command: "docker",
          source: "db",
          hasToken: false,
        },
      ])
      .mockResolvedValueOnce([]);
    mcpMocks.deleteMCPServer.mockResolvedValue(undefined);

    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "MCP Servers").trigger("click");
    await flushPromises();

    const removeButton = wrapper.find('[data-test="remove-brave"]');
    expect(removeButton.exists()).toBe(true);
    await removeButton.trigger("click");
    await flushPromises();

    expect(mcpMocks.deleteMCPServer).toHaveBeenCalledWith("brave");
    expect(wrapper.find('[data-test="empty"]').exists()).toBe(true);
  });

  it("does not advertise a server override or a reset that only disables notifications", async () => {
    resetNative("desktop");
    window.localStorage.setItem(
      "agentd.ui.settings",
      JSON.stringify({ apiUrl: "https://example.invalid/api" }),
    );
    const wrapper = mount(SettingsView);
    await flushPromises();
    expect(wrapper.find("#api-url").exists()).toBe(false);
    expect(window.localStorage.getItem("agentd.ui.settings")).toBeNull();
    expect(wrapper.text()).not.toContain("Reset App");
    expect(wrapper.text()).not.toContain("Save App");
    wrapper.unmount();
  });

  it("uses the system browser and refreshes after desktop MCP OAuth", async () => {
    resetNative("desktop");
    mcpMocks.listMCPServers.mockResolvedValue([
      {
        id: 42,
        name: "Remote tools",
        url: "https://mcp.example/tools",
        source: "db",
        hasToken: false,
        oauthConfigured: true,
      },
    ]);
    mcpMocks.startMCPOAuth.mockResolvedValue({
      redirectUrl: "https://auth.example/authorize?state=one",
    });
    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "MCP Servers").trigger("click");

    const connectButton = wrapper
      .findAll("button")
      .find((button) => button.text() === "Authorize");
    if (!connectButton) throw new Error("Missing MCP connect button");
    await Promise.all([connectButton.trigger("click"), connectButton.trigger("click")]);
    await flushPromises();

    expect(mcpMocks.startMCPOAuth).toHaveBeenCalledTimes(1);
    expect(openURL).toHaveBeenCalledWith(
      "https://auth.example/authorize?state=one",
    );
    expect(wrapper.text()).toContain("Complete authorization in your browser");

    window.dispatchEvent(new MessageEvent("message", {
      origin: window.location.origin, data: { type: "mcp-oauth-success" },
    }));
    emitNative(desktopMCPOAuthCompletedEvent, 15);
    await flushPromises();
    expect(mcpMocks.listMCPServers).toHaveBeenCalledTimes(1);
    emitNative(desktopMCPOAuthCompletedEvent, 42);
    await flushPromises();
    expect(mcpMocks.listMCPServers).toHaveBeenCalledTimes(2);
    expect(wrapper.text()).toContain("MCP authorization complete");

    wrapper.unmount();
    expect(nativeListeners(desktopMCPOAuthCompletedEvent)).toBe(0);
  });

  it("requests desktop notification permission only after an explicit click", async () => {
    resetNative("desktop");
    DesktopNotifications.AuthorizationStatus.mockResolvedValue(
      "not-authorized",
    );
    DesktopNotifications.RequestAuthorization.mockResolvedValue(true);

    const wrapper = mount(SettingsView);
    await flushPromises();

    expect(DesktopNotifications.AuthorizationStatus).toHaveBeenCalledOnce();
    expect(DesktopNotifications.RequestAuthorization).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain("Desktop Notifications");
    expect(wrapper.text()).toContain("Notifications are off");

    const enableButton = wrapper
      .findAll("button")
      .find((button) => button.text() === "Enable");
    if (!enableButton) throw new Error("Missing notification enable button");
    await enableButton.trigger("click");
    await flushPromises();

    expect(DesktopNotifications.RequestAuthorization).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("Manifold will let you know");
    expect(
      window.localStorage.getItem("manifold.desktop.notifications.enabled"),
    ).toBe("true");
  });
  it("shows the built-in prompt text in the override boxes", async () => {
    // Operators cannot judge whether to override a prompt they cannot read, so
    // an unset override renders the shipped default rather than an empty box.
    vi.mocked(fetchAgentdSettings).mockResolvedValueOnce({
      promptBaseSystem: "",
      promptMemoryInstructions: "",
      promptDefaults: {
        baseSystem: "Rules:\n- Answer directly when no tool is needed.",
        memoryInstructions: "[memory]\n- Use memory for continuity.\n[/memory]",
        toolDiscoveryInstructions:
          "[tool_discovery]\n- Prefer visible tools.\n[/tool_discovery]",
        toolDiscoveryDirective:
          "[tool_discovery_directive]\n- Search first.\n[/tool_discovery_directive]",
        skillDiscoveryInstructions:
          "[skill_discovery]\n- Prefer loaded skills.\n[/skill_discovery]",
      },
    } as never);

    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Prompts").trigger("click");

    const baseSystem = wrapper.get<HTMLTextAreaElement>("#prompt-base-system");
    expect(baseSystem.element.value).toBe(
      "Rules:\n- Answer directly when no tool is needed.",
    );
    const memory = wrapper.get<HTMLTextAreaElement>("#prompt-memory");
    expect(memory.element.value).toContain("[memory]");
    expect(wrapper.text()).toContain("Built-in default");
    expect(wrapper.text()).not.toContain("Overridden");
  });

  it("opens the summary editor and saves just its instructions", async () => {
    vi.mocked(fetchAgentdSettings).mockResolvedValueOnce({
      promptDefaults: { summaryInstructions: "Built-in summary" },
    } as never);
    const wrapper = mount(SettingsView, { attachTo: document.body });
    try {
      await flushPromises();
      await settingsNavButton(wrapper, "Summarization").trigger("click");
      await wrapper.get("button[type=button].text-accent").trigger("click");
      await flushPromises();
      const editor = wrapper.get<HTMLTextAreaElement>(
        "#prompt-summary-instructions",
      );
      expect(document.activeElement).toBe(editor.element);
      expect(editor.element.value).toBe("Built-in summary");
      await editor.setValue("Keep release IDs");
      await wrapper
        .findAll("button")
        .find((b) => b.text() === "Save Changes")!
        .trigger("click");
      await flushPromises();
      expect(updateAgentdSettings).toHaveBeenCalledWith({
        summaryInstructions: "Keep release IDs",
      });
    } finally {
      wrapper.unmount();
    }
  });

  it("marks an edited prompt as overridden and restores the default on reset", async () => {
    vi.mocked(fetchAgentdSettings).mockResolvedValueOnce({
      promptMemoryInstructions: "",
      promptDefaults: {
        baseSystem: "Base rules.",
        memoryInstructions: "[memory]\n- Built-in.\n[/memory]",
        toolDiscoveryInstructions:
          "[tool_discovery]\n- Built-in.\n[/tool_discovery]",
        toolDiscoveryDirective:
          "[tool_discovery_directive]\n- Built-in.\n[/tool_discovery_directive]",
        skillDiscoveryInstructions:
          "[skill_discovery]\n- Built-in.\n[/skill_discovery]",
      },
    } as never);

    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Prompts").trigger("click");

    const memory = wrapper.get<HTMLTextAreaElement>("#prompt-memory");
    await memory.setValue("[memory]\n- Remember the deploy target.\n[/memory]");
    expect(wrapper.text()).toContain("Overridden");

    // Only the edited block offers a live Reset; the rest stay disabled.
    const resetButtons = wrapper
      .findAll<HTMLButtonElement>("button")
      .filter(
        (button) => button.text() === "Reset" && !button.element.disabled,
      );
    expect(resetButtons).toHaveLength(1);
    await resetButtons[0].trigger("click");

    expect(memory.element.value).toBe("[memory]\n- Built-in.\n[/memory]");
    expect(wrapper.text()).not.toContain("Overridden");
  });
  it("warns when only one half of the tool-discovery pair is overridden", async () => {
    // Both blocks reach the model on the same request, so a lone override is
    // how the two start contradicting each other.
    vi.mocked(fetchAgentdSettings).mockResolvedValueOnce({
      promptDefaults: {
        baseSystem: "Base rules.",
        memoryInstructions: "[memory]\n- Built-in.\n[/memory]",
        toolDiscoveryInstructions:
          "[tool_discovery]\n- Built-in.\n[/tool_discovery]",
        toolDiscoveryDirective:
          "[tool_discovery_directive]\n- Built-in.\n[/tool_discovery_directive]",
        skillDiscoveryInstructions:
          "[skill_discovery]\n- Built-in.\n[/skill_discovery]",
      },
    } as never);

    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Prompts").trigger("click");

    expect(wrapper.find("[data-discovery-mismatch]").exists()).toBe(false);

    await wrapper
      .get<HTMLTextAreaElement>("#prompt-tool-discovery")
      .setValue(
        "[tool_discovery]\n- Only search when stuck.\n[/tool_discovery]",
      );
    expect(wrapper.find("[data-discovery-mismatch]").exists()).toBe(true);

    // Overriding the other half clears the warning: they are now edited together.
    await wrapper
      .get<HTMLTextAreaElement>("#prompt-tool-discovery-directive")
      .setValue(
        "[tool_discovery_directive]\n- Search first.\n[/tool_discovery_directive]",
      );
    expect(wrapper.find("[data-discovery-mismatch]").exists()).toBe(false);
  });

  it("shows the composed prompt and which blocks are live", async () => {
    vi.mocked(fetchPromptPreview).mockResolvedValueOnce({
      systemPrompt: "Base rules.\n\n[memory]\n- Built-in.\n[/memory]",
      userTurnContext:
        "[tool_discovery_directive]\n- Search first.\n[/tool_discovery_directive]",
      blocks: [
        {
          id: "baseSystem",
          label: "Base System",
          placement: "system",
          included: true,
          overridden: false,
        },
        {
          id: "memoryInstructions",
          label: "Memory Instructions",
          placement: "system",
          included: true,
          overridden: true,
        },
        {
          id: "toolDiscoveryInstructions",
          label: "Tool Discovery Instructions",
          placement: "system",
          included: false,
          overridden: false,
          note: "Included only while tools and auto-discovery are both on.",
        },
      ],
      systemPromptChars: 44,
      userTurnContextChars: 62,
      discoverableTools: 0,
    });

    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Prompts").trigger("click");

    expect(wrapper.find("[data-preview-system]").exists()).toBe(false);

    await wrapper.get("[data-prompt-preview-toggle]").trigger("click");
    await flushPromises();

    expect(fetchPromptPreview).toHaveBeenCalledOnce();
    expect(wrapper.get("[data-preview-system]").text()).toContain("[memory]");
    expect(wrapper.get("[data-preview-user]").text()).toContain(
      "[tool_discovery_directive]",
    );
    expect(wrapper.text()).toContain("Memory Instructions");
  });

  // The catalog is generated from the live registry, so the preview is the
  // only place an operator can see how many names the prompt is publishing for
  // tool_search. Loaded tools never appear: their definitions travel in the
  // request's tool array.
  it("reports the composed prompt's cost and the searchable-name catalog", async () => {
    vi.mocked(fetchPromptPreview).mockResolvedValueOnce({
      systemPrompt:
        "Base rules.\n\n[available_tools]\nmcp_a, mcp_b\n[/available_tools]",
      userTurnContext: "[tool_discovery_directive]\n- Search first.",
      blocks: [
        {
          id: "toolCatalog",
          label: "Available Tools",
          placement: "system",
          included: true,
          overridden: false,
          note: "2 tool name(s) published for tool_search.",
        },
        {
          id: "toolDiscoveryDirective",
          label: "Tool Discovery Directive",
          placement: "user",
          included: true,
          overridden: false,
        },
      ],
      systemPromptChars: 12480,
      userTurnContextChars: 41,
      discoverableTools: 2,
    });

    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Prompts").trigger("click");
    await wrapper.get("[data-prompt-preview-toggle]").trigger("click");
    await flushPromises();

    const cost = wrapper.get("[data-preview-cost]").text();
    expect(cost).toContain("12,480");
    expect(cost).toContain("2 tool(s) searchable by name");

    expect(wrapper.get("[data-preview-system]").text()).toContain(
      "[available_tools]",
    );
    expect(wrapper.get("[data-preview-user]").text()).not.toContain(
      "[available_tools]",
    );

    // Blocks are grouped by where they land, not listed flat.
    expect(wrapper.text()).toContain("Available Tools");
    expect(wrapper.text()).toContain("Each user turn");
  });

  it("reports an empty user turn instead of rendering a blank block", async () => {
    vi.mocked(fetchPromptPreview).mockResolvedValueOnce({
      systemPrompt: "Base rules.",
      userTurnContext: "   ",
      blocks: [],
      systemPromptChars: 11,
      userTurnContextChars: 0,
      discoverableTools: 0,
    });

    const wrapper = mount(SettingsView);
    await flushPromises();
    await settingsNavButton(wrapper, "Prompts").trigger("click");
    await wrapper.get("[data-prompt-preview-toggle]").trigger("click");
    await flushPromises();

    expect(wrapper.get("[data-preview-user]").text()).toContain(
      "nothing appended",
    );
  });
});
