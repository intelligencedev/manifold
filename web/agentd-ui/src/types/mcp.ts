export interface MCPServer {
  id?: number;
  name: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  /** Names of env vars stored as secrets. Values are never sent to the client. */
  envSecretKeys?: string[];
  url?: string;
  headers?: Record<string, string>;
  /** Names of headers stored as secrets. Values are never sent to the client. */
  headerSecretKeys?: string[];
  origin?: string;
  protocolVersion?: string;
  keepAliveSeconds?: number;
  disabled: boolean;
  oauthClientId?: string;
  oauthConfigured?: boolean;
  source: "config" | "db";
  status: "connected" | "error" | "needs_auth" | "disabled";
  hasToken: boolean;
}

export interface CreateMCPServerRequest {
  name: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  envSecretKeys?: string[];
  url?: string;
  headers?: Record<string, string>;
  headerSecretKeys?: string[];
  origin?: string;
  protocolVersion?: string;
  keepAliveSeconds?: number;
  disabled?: boolean;
  oauthClientId?: string;
}
