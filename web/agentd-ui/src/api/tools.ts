import { apiClient } from "./clientCore";

export interface ToolCatalogEntry {
  name: string;
  description?: string;
  parameters?: Record<string, unknown>;
}

// fetchToolCatalog returns every registered tool schema, for building
// specialist tool allow-lists.
export async function fetchToolCatalog(): Promise<ToolCatalogEntry[]> {
  const { data } = await apiClient.get<ToolCatalogEntry[]>("/tools/catalog");
  return data;
}
