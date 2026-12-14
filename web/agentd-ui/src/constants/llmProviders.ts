import catalog from "../../../../internal/config/providers.json";

export const llmProviderOptions = catalog;

export function llmProviderBackend(
  provider: string,
): "openai" | "anthropic" | "google" {
  const backend = catalog.find((option) => option.value === provider)?.backend;
  return backend === "anthropic" || backend === "google" ? backend : "openai";
}
