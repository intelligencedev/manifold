import { isDesktop } from "@/lib/native";
import { apiClient } from "./clientCore";

export interface CurrentUser {
  name?: string;
  email?: string;
  picture?: string;
}

export async function fetchCurrentUser(): Promise<CurrentUser | null> {
  if (isDesktop()) return null;
  try {
    const { data } = await apiClient.get<CurrentUser>("/me");
    return data;
  } catch {
    return (
      (window as Window & { __MANIFOLD_USER__?: CurrentUser })
        .__MANIFOLD_USER__ ?? null
    );
  }
}
