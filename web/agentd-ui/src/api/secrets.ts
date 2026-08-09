import { apiClient } from "./clientCore";

export interface NamedSecret {
  id?: number;
  name: string;
  description?: string;
  hasValue?: boolean;
  createdAt?: string;
  updatedAt?: string;
}

export interface NamedSecretWrite {
  name: string;
  description?: string;
  value?: string;
}

export async function listNamedSecrets(): Promise<NamedSecret[]> {
  const { data } = await apiClient.get<NamedSecret[]>("/secrets");
  return data ?? [];
}

export async function createNamedSecret(
  payload: NamedSecretWrite,
): Promise<NamedSecret> {
  const { data } = await apiClient.post<NamedSecret>("/secrets", payload);
  return data;
}

export async function updateNamedSecret(
  name: string,
  payload: NamedSecretWrite,
): Promise<NamedSecret> {
  const { data } = await apiClient.put<NamedSecret>(
    `/secrets/${encodeURIComponent(name)}`,
    payload,
  );
  return data;
}

export async function deleteNamedSecret(name: string): Promise<void> {
  await apiClient.delete(`/secrets/${encodeURIComponent(name)}`);
}
