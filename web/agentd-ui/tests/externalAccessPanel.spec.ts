import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ExternalAccessPanel from "@/components/settings/ExternalAccessPanel.vue";
import * as api from "@/api/externalAccess";

vi.mock("@/api/externalAccess", () => ({
  getExternalAccessSettings: vi.fn(),
  updateExternalAccessSettings: vi.fn(),
  listExternalAccessTokens: vi.fn(),
  createExternalAccessToken: vi.fn(),
  revokeExternalAccessToken: vi.fn(),
  listExternalAccessAudit: vi.fn(),
  listExternalAccessApprovals: vi.fn(),
  approveExternalAccessRequest: vi.fn(),
  denyExternalAccessRequest: vi.fn(),
  listExternalSecretBindings: vi.fn(),
}));

describe("ExternalAccessPanel", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(api.getExternalAccessSettings).mockResolvedValue({
      status: {
        listening: false,
        paused: false,
        enabled: false,
        port: 41900,
        db_generation: "manifold.db",
      },
      supported_permissions: [
        "status:read",
        "agents:read",
        "projects:read",
        "pricing:read",
        "pricing:write",
        "runs:create",
      ],
    });
    vi.mocked(api.listExternalAccessTokens).mockResolvedValue([]);
    vi.mocked(api.listExternalAccessAudit).mockResolvedValue([]);
    vi.mocked(api.listExternalAccessApprovals).mockResolvedValue([]);
    vi.mocked(api.listExternalSecretBindings).mockResolvedValue([]);
  });

  it("enables the loopback gateway, toggles stdio snippet, creates a token with one-time reveal, and revokes it", async () => {
    vi.mocked(api.updateExternalAccessSettings).mockResolvedValue({
      status: {
        listening: true,
        listen_addr: "127.0.0.1:41900",
        http_base_url: "http://127.0.0.1:41900/api/v1",
        mcp_endpoint: "http://127.0.0.1:41900/mcp",
        openapi_url: "http://127.0.0.1:41900/openapi.json",
        paused: false,
        enabled: true,
        port: 41900,
      },
      supported_permissions: ["status:read", "agents:read"],
    });

    const createdPrincipal = {
      id: "prn_1234",
      label: "Claude Code",
      preset: "observer" as const,
      permissions: ["status:read", "agents:read"],
      grant_revision: 1,
      token_lookup_id: "lookup-1",
      created_at: "2026-12-24T10:00:00Z",
      expires_at: "2027-03-24T10:00:00Z",
    };
    vi.mocked(api.createExternalAccessToken).mockResolvedValue({
      principal: createdPrincipal,
      token: "mf1.test-id.secret-value-123456789012345678901234",
    });
    vi.mocked(api.listExternalAccessTokens)
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([createdPrincipal])
      .mockResolvedValueOnce([
        { ...createdPrincipal, revoked_at: "2026-12-24T10:05:00Z" },
      ]);
    vi.mocked(api.revokeExternalAccessToken).mockResolvedValue();

    const wrapper = mount(ExternalAccessPanel);
    await flushPromises();

    // Toggle enable on
    await wrapper.get('input[type="checkbox"]').setValue(true);
    await flushPromises();
    expect(api.updateExternalAccessSettings).toHaveBeenCalledWith({
      enabled: true,
      paused: false,
      port: 41900,
    });
    expect(wrapper.text()).toContain("Listening on 127.0.0.1:41900");
    expect(wrapper.get('[data-testid="mcp-client-snippet"]').text()).toContain(
      "http://127.0.0.1:41900/mcp",
    );

    // Toggle to Stdio Bridge snippet
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Stdio Bridge")!
      .trigger("click");
    expect(wrapper.get('[data-testid="mcp-client-snippet"]').text()).toContain(
      '"args": [\n        "mcp"\n      ]',
    );

    // Open form & create token
    await wrapper
      .findAll("button")
      .find((b) => b.text().includes("New token"))!
      .trigger("click");
    await wrapper.get('input[placeholder="e.g. Claude Code"]').setValue("Claude Code");
    await wrapper.get("form").trigger("submit");
    await flushPromises();

    expect(wrapper.get('[data-testid="revealed-external-token"]').text()).toBe(
      "mf1.test-id.secret-value-123456789012345678901234",
    );

    // Dismiss one-time reveal clears secret from DOM
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Done")!
      .trigger("click");
    expect(wrapper.find('[data-testid="revealed-external-token"]').exists()).toBe(
      false,
    );

    // Revoke token
    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Revoke")!
      .trigger("click");
    await flushPromises();
    expect(api.revokeExternalAccessToken).toHaveBeenCalledWith("prn_1234");
    expect(wrapper.text()).toContain("Revoked");
  });

  it("approves and denies queued approval requests and shows secret bindings", async () => {
    const pendingApproval: api.ExternalAccessApproval = {
      approval_id: "apr_1",
      principal_id: "prn_1",
      principal_label: "Codex CLI",
      operation: "secrets.bind",
      summary: "Bind secret OPENAI_KEY to https://api.openai.com",
      state: "pending",
      created_at: "2026-12-24T10:00:00Z",
      expires_at: "2026-12-24T10:05:00Z",
    };
    const pendingDeny: api.ExternalAccessApproval = {
      approval_id: "apr_2",
      principal_id: "prn_1",
      principal_label: "Codex CLI",
      operation: "relaunch.request",
      summary: "Relaunch Manifold Desktop",
      state: "pending",
      created_at: "2026-12-24T10:01:00Z",
      expires_at: "2026-12-24T10:06:00Z",
    };

    vi.mocked(api.listExternalAccessApprovals)
      .mockResolvedValueOnce([pendingApproval, pendingDeny])
      .mockResolvedValueOnce([
        { ...pendingApproval, state: "committed" },
        pendingDeny,
      ])
      .mockResolvedValueOnce([
        { ...pendingApproval, state: "committed" },
        { ...pendingDeny, state: "denied" },
      ]);
    vi.mocked(api.approveExternalAccessRequest).mockResolvedValue({
      ...pendingApproval,
      state: "committed",
    });
    vi.mocked(api.denyExternalAccessRequest).mockResolvedValue({
      ...pendingDeny,
      state: "denied",
    });
    vi.mocked(api.listExternalSecretBindings)
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([
        {
          secret_name: "OPENAI_KEY",
          purpose: "decisions",
          allowed_origin: "https://api.openai.com",
          approved_by: "desktop",
          approved_at: "2026-12-24T10:02:00Z",
        },
      ]);

    const wrapper = mount(ExternalAccessPanel);
    await flushPromises();

    expect(wrapper.text()).toContain("2 pending");
    expect(wrapper.text()).toContain("Bind secret OPENAI_KEY");

    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Approve")!
      .trigger("click");
    await flushPromises();
    expect(api.approveExternalAccessRequest).toHaveBeenCalledWith("apr_1");
    expect(wrapper.text()).toContain("https://api.openai.com");

    await wrapper
      .findAll("button")
      .find((b) => b.text() === "Deny")!
      .trigger("click");
    await flushPromises();
    expect(api.denyExternalAccessRequest).toHaveBeenCalledWith("apr_2");
    expect(wrapper.text()).toContain("denied");
  });

  it("displays occupied-port and auto-disabled alerts clearly", async () => {
    vi.mocked(api.getExternalAccessSettings).mockResolvedValue({
      status: {
        listening: false,
        paused: true,
        enabled: false,
        port: 41900,
        auto_disabled: true,
        last_error: "Could not bind 127.0.0.1:41900: port may already be in use.",
      },
      supported_permissions: ["status:read"],
    });

    const wrapper = mount(ExternalAccessPanel);
    await flushPromises();

    expect(wrapper.text()).toContain("automatically disabled");
    expect(wrapper.text()).toContain("port may already be in use");
  });
});
