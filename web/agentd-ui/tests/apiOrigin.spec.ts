import { expect,it,vi } from "vitest";

it("keeps API traffic on the app origin regardless of build variables", async () => {
  vi.stubEnv("VITE_AGENT_API_BASE_URL", "https://example.invalid/api");
  try {
    vi.resetModules();
    const { baseURL, apiClient } = await import("@/api/clientCore");
    expect(baseURL).toBe("/api");
    expect(apiClient.defaults.baseURL).toBe("/api");
  } finally {
    vi.unstubAllEnvs();
    vi.resetModules();
  }
});
