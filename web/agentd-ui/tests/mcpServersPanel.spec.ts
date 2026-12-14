import { MCPPrograms } from "@/lib/native";
import { describe, it, expect, vi, beforeEach } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";

const braveServer = {
  name: "brave",
  command: "docker",
  args: ["run", "-i", "--rm", "mcp/brave-search"],
  env: { BRAVE_MCP_TRANSPORT: "stdio" },
  envSecretKeys: ["BRAVE_API_KEY"],
  disabled: false,
  source: "db" as const,
  status: "connected" as const,
  hasToken: false,
};

vi.mock("@/api/mcp", async () => {
  const actual = await vi.importActual<typeof import("@/api/mcp")>("@/api/mcp");
  return {
    ...actual,
    listMCPServers: vi.fn(async () => [braveServer]),
    createMCPServer: vi.fn(async () => ({})),
    updateMCPServer: vi.fn(async () => ({})),
    deleteMCPServer: vi.fn(async () => ({})),
    validateMCPServer: vi.fn(async () => ({ ok: true, toolCount: 2 })),
  };
});

import MCPServersPanel from "@/components/settings/MCPServersPanel.vue";
import {
  listMCPServers,
  updateMCPServer,
  deleteMCPServer,
  validateMCPServer,
  SECRET_MASK,
} from "@/api/mcp";

describe("MCPServersPanel", () => {
  beforeEach(() => vi.clearAllMocks());

  it("lists configured servers", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    expect(listMCPServers).toHaveBeenCalled();
    expect(wrapper.text()).toContain("brave");
    expect(wrapper.text()).toContain("docker");
  });

  it("reports that a secret is configured without revealing a value", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    expect(wrapper.text()).toContain("BRAVE_API_KEY");
  });

  it("omits an untouched secret when saving so the server preserves it", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="edit-brave"]').trigger("click");
    await wrapper.find('[data-test="save"]').trigger("click");
    await flushPromises();

    expect(updateMCPServer).toHaveBeenCalledTimes(1);
    const [name, payload] = vi.mocked(updateMCPServer).mock.calls[0];
    expect(name).toBe("brave");
    expect(payload.env).toEqual({ BRAVE_MCP_TRANSPORT: "stdio" });
    expect(payload.env).not.toHaveProperty("BRAVE_API_KEY");
    expect(JSON.stringify(payload)).not.toContain(SECRET_MASK);
  });

  it("surfaces a validation result", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="edit-brave"]').trigger("click");
    await wrapper.find('[data-test="validate"]').trigger("click");
    await flushPromises();

    expect(validateMCPServer).toHaveBeenCalled();
    expect(wrapper.find('[data-test="validation-result"]').text()).toContain(
      "2 tools",
    );
  });

  it("switches to the remote transport form", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="add-server"]').trigger("click");
    await wrapper.find('[data-test="transport-remote"]').trigger("change");
    expect(wrapper.find('[data-test="url"]').exists()).toBe(true);
    expect(wrapper.find('[data-test="command"]').exists()).toBe(false);
  });

  it("does not offer OAuth for an unauthenticated HTTP server", async () => {
    vi.mocked(listMCPServers).mockResolvedValueOnce([
      {
        ...braveServer,
        command: "",
        url: "http://127.0.0.1:32182/mcp",
        oauthConfigured: false,
      },
    ]);
    const wrapper = mount(MCPServersPanel);
    await flushPromises();

    expect(wrapper.find('[data-test="connect-brave"]').exists()).toBe(false);
  });

  it("preserves newlines while entering local arguments", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="add-server"]').trigger("click");

    const args = wrapper.find('[data-test="args"]');
    const textarea = args.element as HTMLTextAreaElement;
    textarea.value = "--first\n";
    await args.trigger("input");

    expect(textarea.value).toBe("--first\n");

    textarea.value = "--first\n--second";
    await args.trigger("input");

    expect(textarea.value).toBe("--first\n--second");
  });

  // Switching an existing local server to Remote must not submit its stale
  // command alongside the new URL.
  it("clears command when saving a server switched to remote", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="edit-brave"]').trigger("click");
    await wrapper.find('[data-test="transport-remote"]').trigger("change");
    await wrapper.find('[data-test="save"]').trigger("click");
    await flushPromises();

    const [, payload] = vi.mocked(updateMCPServer).mock.calls[0];
    expect(payload.command).toBe("");
    expect(payload.args).toEqual([]);
  });

  it("clears url when saving a local server", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="edit-brave"]').trigger("click");
    await wrapper.find('[data-test="save"]').trigger("click");
    await flushPromises();

    const [, payload] = vi.mocked(updateMCPServer).mock.calls[0];
    expect(payload.url).toBe("");
    expect(payload.command).toBe("docker");
  });

  it("deletes a server when Delete is clicked", async () => {
    vi.mocked(listMCPServers)
      .mockResolvedValueOnce([braveServer])
      .mockResolvedValueOnce([]);
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="remove-brave"]').trigger("click");
    await flushPromises();

    expect(deleteMCPServer).toHaveBeenCalledWith("brave");
    expect(listMCPServers).toHaveBeenCalledTimes(2);
    expect(wrapper.find('[data-test="empty"]').exists()).toBe(true);
  });

  it("restores the row only when DELETE fails", async () => {
    vi.mocked(listMCPServers).mockResolvedValueOnce([braveServer]);
    vi.mocked(deleteMCPServer).mockRejectedValueOnce(new Error("boom"));
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="remove-brave"]').trigger("click");
    await flushPromises();

    expect(wrapper.find('[data-test="server-brave"]').exists()).toBe(true);
    expect(wrapper.find('[data-test="error"]').text()).toMatch(
      /boom|Failed to remove/i,
    );
  });

  it("keeps optimistic removal if reload fails after a successful DELETE", async () => {
    vi.mocked(listMCPServers)
      .mockResolvedValueOnce([braveServer])
      .mockRejectedValueOnce(new Error("list down"));
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="remove-brave"]').trigger("click");
    await flushPromises();

    expect(deleteMCPServer).toHaveBeenCalledWith("brave");
    expect(wrapper.find('[data-test="empty"]').exists()).toBe(true);
    expect(wrapper.find('[data-test="error"]').text()).toMatch(
      /list down|reload/i,
    );
  });

  it("refuses to delete a config-backed server and explains why", async () => {
    const configServer = { ...braveServer, source: "config" as const };
    vi.mocked(listMCPServers).mockResolvedValueOnce([configServer]);
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.find('[data-test="remove-brave"]').trigger("click");
    await flushPromises();

    expect(deleteMCPServer).not.toHaveBeenCalled();
    expect(wrapper.find('[data-test="error"]').text()).toMatch(/config/i);
  });

  // Parking a server that is temporarily down should not mean deleting it and
  // retyping the whole configuration when it comes back.
  it("disables a server in place, preserving its configuration", async () => {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();

    await wrapper.find('[data-test="toggle-brave"]').trigger("click");
    await flushPromises();

    expect(updateMCPServer).toHaveBeenCalledTimes(1);
    const [name, payload] = vi.mocked(updateMCPServer).mock.calls[0];
    expect(name).toBe("brave");
    expect(payload.disabled).toBe(true);
    // Everything else must round-trip, or the toggle silently guts the record.
    expect(payload.command).toBe("docker");
    expect(payload.args).toEqual(["run", "-i", "--rm", "mcp/brave-search"]);
    expect(payload.env).toEqual({ BRAVE_MCP_TRANSPORT: "stdio" });
  });

  it("re-enables a disabled server", async () => {
    vi.mocked(listMCPServers).mockResolvedValue([
      { ...braveServer, disabled: true, status: "disabled" as const },
    ]);
    const wrapper = mount(MCPServersPanel);
    await flushPromises();

    expect(wrapper.find('[data-test="toggle-brave"]').text()).toBe("Enable");
    await wrapper.find('[data-test="toggle-brave"]').trigger("click");
    await flushPromises();

    expect(vi.mocked(updateMCPServer).mock.calls[0][1].disabled).toBe(false);
  });

  // A config-file server has no DB row to write, so the toggle must not pretend
  // otherwise — the same reason Delete refuses it.
  it("refuses to toggle a config-defined server", async () => {
    vi.mocked(listMCPServers).mockResolvedValue([
      { ...braveServer, source: "config" as const },
    ]);
    const wrapper = mount(MCPServersPanel);
    await flushPromises();

    expect(
      wrapper.find('[data-test="toggle-brave"]').attributes("disabled"),
    ).toBeDefined();
    expect(updateMCPServer).not.toHaveBeenCalled();
  });
});

it("picks a local program only into the active unsaved draft", async () => {
  document.documentElement.dataset.host = "desktop";
  try {
    const wrapper = mount(MCPServersPanel);
    await flushPromises();
    await wrapper.get('[data-test="edit-brave"]').trigger("click");
    const choose = wrapper.get('[data-test="choose-program"]');
    const path = () =>
      (wrapper.get('[data-test="command"]').element as HTMLInputElement).value;
    vi.mocked(MCPPrograms.Choose).mockResolvedValueOnce("");
    await choose.trigger("click");
    await flushPromises();
    expect(path()).toBe("docker");
    vi.mocked(MCPPrograms.Choose).mockResolvedValueOnce("/fixture/my program");
    await choose.trigger("click");
    await flushPromises();
    expect(path()).toBe("/fixture/my program");
    vi.mocked(MCPPrograms.Choose).mockRejectedValueOnce(
      new Error("private-file"),
    );
    await choose.trigger("click");
    await flushPromises();
    expect(wrapper.text()).not.toContain("private-file");
    expect(path()).toBe("/fixture/my program");
    wrapper.unmount();
  } finally {
    delete document.documentElement.dataset.host;
  }
});

it("cancels the old test when the draft changes and ignores a late success", async () => {
  let finish!: () => void;
  vi.mocked(validateMCPServer).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = () => resolve({ ok: true, toolCount: 22 });
      }),
  );
  const wrapper = mount(MCPServersPanel);
  await flushPromises();
  await wrapper.get('[data-test="edit-brave"]').trigger("click");
  await wrapper.get('[data-test="validate"]').trigger("click");
  const signal = vi.mocked(validateMCPServer).mock.calls.at(-1)?.[1];
  expect(signal?.aborted).toBe(false);
  await wrapper.get('[data-test="command"]').setValue("changed");
  expect(signal?.aborted).toBe(true);
  finish();
  await flushPromises();
  expect(wrapper.find('[data-test="validation-result"]').exists()).toBe(false);
  vi.mocked(validateMCPServer).mockRejectedValueOnce({
    response: { status: 409, data: "private-token" },
  });
  await wrapper.get('[data-test="validate"]').trigger("click");
  await flushPromises();
  expect(wrapper.text()).toContain("new connection name");
  expect(wrapper.text()).not.toContain("private-token");
  wrapper.unmount();
});

it("sends explicit deletions without deleting a focused secret", async () => {
  vi.clearAllMocks();
  const wrapper = mount(MCPServersPanel);
  await flushPromises();
  await wrapper.get('[data-test="edit-brave"]').trigger("click");
  const key = wrapper.get(
    '[data-test="row-BRAVE_API_KEY"] input[type=password]',
  );
  await key.trigger("focus");
  await key.setValue("replacement");
  await key.setValue("");
  await wrapper
    .get('[data-test="remove-BRAVE_MCP_TRANSPORT"]')
    .trigger("click");
  await wrapper.get('[data-test="save"]').trigger("click");
  await flushPromises();
  expect(vi.mocked(updateMCPServer).mock.calls.at(-1)?.[1].env).toEqual({
    BRAVE_MCP_TRANSPORT: "",
  });
  wrapper.unmount();
});
