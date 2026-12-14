import { apiClient } from "./client";
import type { MCPServer, CreateMCPServerRequest } from "@/types/mcp";

export const listMCPServers = async () =>
  (await apiClient.get<MCPServer[]>("/mcp/servers")).data;
export const createMCPServer = async (data: CreateMCPServerRequest) =>
  (await apiClient.post<MCPServer>("/mcp/servers", data)).data;
export const updateMCPServer = async (
  name: string,
  data: CreateMCPServerRequest,
) =>
  (
    await apiClient.put<MCPServer>(
      `/mcp/servers/${encodeURIComponent(name)}`,
      data,
    )
  ).data;
// 204 No Content: do not read response.data (empty body).
export const deleteMCPServer = async (name: string): Promise<void> => {
  await apiClient.delete(`/mcp/servers/${encodeURIComponent(name)}`);
};
/**
 * Placeholder shown for a secret that exists on the server but whose value is
 * never sent to the client.
 */
export const SECRET_MASK = "••••••••";

/**
 * Removes secret entries the user did not modify. The API preserves any key it
 * does not receive, so omitting the mask keeps the stored secret intact, while
 * an explicit empty string still deletes it.
 */
export const stripUnchangedSecrets = (
  values: Record<string, string>,
  secretKeys: string[] = [],
): Record<string, string> => {
  const secrets = new Set(secretKeys);
  const out: Record<string, string> = {};
  for (const [key, value] of Object.entries(values)) {
    if (secrets.has(key) && value === SECRET_MASK) continue;
    out[key] = value;
  }
  return out;
};

export const validateMCPServer = async (
  data: CreateMCPServerRequest,
  signal?: AbortSignal,
) =>
  (
    await apiClient.post<{ ok: boolean; error?: string; toolCount: number }>(
      "/mcp/servers/validate",
      data,
      { signal },
    )
  ).data;

export const startMCPOAuth = async (
  serverId: number | undefined,
  url: string,
) =>
  (
    await apiClient.post<{ redirectUrl: string }>("/mcp/oauth/start", {
      serverId,
      url,
    })
  ).data;
