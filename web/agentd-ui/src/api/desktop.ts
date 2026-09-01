import { apiClient } from "@/api/client";

export interface DesktopRuntimeInfo {
  host: string;
  port: string;
}

export async function getDesktopRuntimeInfo(): Promise<DesktopRuntimeInfo> {
  const { data } = await apiClient.get<DesktopRuntimeInfo>("/desktop/runtime");
  return data;
}
