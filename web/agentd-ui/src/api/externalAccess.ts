import { apiClient } from "./clientCore";

export type ExternalAccessPreset =
  | "observer"
  | "agent_runner"
  | "project_automation"
  | "configuration_manager"
  | "full_automation"
  | "custom";

export interface ExternalAccessStatus {
  listening: boolean;
  listen_addr?: string;
  http_base_url?: string;
  mcp_endpoint?: string;
  openapi_url?: string;
  last_error?: string;
  paused: boolean;
  enabled: boolean;
  port: number;
  db_generation?: string;
  auto_disabled?: boolean;
}

export interface ExternalAccessSettingsResponse {
  status: ExternalAccessStatus;
  supported_permissions: string[];
}

export interface ExternalResourceGrants {
  agents?: string[];
  teams?: string[];
  projects?: string[];
  max_concurrent_runs?: number;
  max_steps?: number;
  allow_delegation?: boolean;
  max_delegation_depth?: number;
}

export interface ExternalAccessPrincipal {
  id: string;
  label: string;
  preset: ExternalAccessPreset;
  permissions: string[];
  grants?: ExternalResourceGrants;
  grant_revision: number;
  token_lookup_id: string;
  created_at: string;
  expires_at: string;
  last_used_at?: string;
  revoked_at?: string;
}

export interface CreateExternalTokenPayload {
  label: string;
  preset: ExternalAccessPreset;
  permissions?: string[];
  grants?: ExternalResourceGrants;
  ttl_days?: number;
}

export interface CreatedExternalTokenResponse {
  principal: ExternalAccessPrincipal;
  token: string;
}

export interface ExternalAccessAuditEvent {
  event_id: string;
  occurred_at: string;
  principal_id?: string;
  principal_label?: string;
  operation: string;
  transport: string;
  resource_type?: string;
  resource_id?: string;
  decision: string;
  result_code: string;
  duration_ms: number;
  correlation_id?: string;
}

export interface ExternalAccessApproval {
  approval_id: string;
  principal_id: string;
  principal_label: string;
  operation: string;
  resource_type?: string;
  resource_id?: string;
  summary: string;
  state:
    | "pending"
    | "approved"
    | "executing"
    | "committed"
    | "failed"
    | "denied"
    | "expired"
    | "revoked"
    | "superseded";
  error_message?: string;
  created_at: string;
  expires_at: string;
  decided_at?: string;
  executed_at?: string;
}

export interface ExternalSecretBinding {
  secret_name: string;
  purpose: string;
  allowed_origin: string;
  approved_by: string;
  approved_at: string;
}

export async function getExternalAccessSettings(): Promise<ExternalAccessSettingsResponse> {
  const { data } = await apiClient.get<ExternalAccessSettingsResponse>(
    "/settings/external-access",
  );
  return data;
}

export async function updateExternalAccessSettings(payload: {
  enabled: boolean;
  paused: boolean;
  port: number;
}): Promise<ExternalAccessSettingsResponse> {
  const { data } = await apiClient.put<ExternalAccessSettingsResponse>(
    "/settings/external-access",
    payload,
  );
  return data;
}

export async function listExternalAccessTokens(): Promise<
  ExternalAccessPrincipal[]
> {
  const { data } = await apiClient.get<{ tokens: ExternalAccessPrincipal[] }>(
    "/settings/external-access/tokens",
  );
  return data.tokens ?? [];
}

export async function createExternalAccessToken(
  payload: CreateExternalTokenPayload,
): Promise<CreatedExternalTokenResponse> {
  const { data } = await apiClient.post<CreatedExternalTokenResponse>(
    "/settings/external-access/tokens",
    payload,
  );
  return data;
}

export async function revokeExternalAccessToken(id: string): Promise<void> {
  await apiClient.delete(
    `/settings/external-access/tokens/${encodeURIComponent(id)}`,
  );
}

export async function listExternalAccessAudit(
  limit = 50,
): Promise<ExternalAccessAuditEvent[]> {
  const { data } = await apiClient.get<{ events: ExternalAccessAuditEvent[] }>(
    "/settings/external-access/audit",
    { params: { limit } },
  );
  return data.events ?? [];
}

export async function listExternalAccessApprovals(
  status?: string,
): Promise<ExternalAccessApproval[]> {
  const { data } = await apiClient.get<{ approvals: ExternalAccessApproval[] }>(
    "/settings/external-access/approvals",
    { params: status ? { status } : undefined },
  );
  return data.approvals ?? [];
}

export async function approveExternalAccessRequest(
  approvalId: string,
): Promise<ExternalAccessApproval | undefined> {
  const { data } = await apiClient.post<{ approval?: ExternalAccessApproval }>(
    `/settings/external-access/approvals/${encodeURIComponent(approvalId)}/approve`,
  );
  return data.approval;
}

export async function denyExternalAccessRequest(
  approvalId: string,
): Promise<ExternalAccessApproval | undefined> {
  const { data } = await apiClient.post<{ approval?: ExternalAccessApproval }>(
    `/settings/external-access/approvals/${encodeURIComponent(approvalId)}/deny`,
  );
  return data.approval;
}

export async function listExternalSecretBindings(): Promise<
  ExternalSecretBinding[]
> {
  const { data } = await apiClient.get<{ bindings: ExternalSecretBinding[] }>(
    "/settings/external-access/secret-bindings",
  );
  return data.bindings ?? [];
}
