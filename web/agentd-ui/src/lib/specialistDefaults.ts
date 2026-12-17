import type { Specialist, SpecialistProviderDefaults } from "@/api/client";

/**
 * Provider and model for a new specialist. It starts on the orchestrator's
 * provider and model, which already work for chat; otherwise on the first
 * provider and that provider's default model, so the form can be saved as is.
 */
export function newSpecialistModel(
  specialists: Specialist[],
  providers: string[],
  defaults?: Record<string, SpecialistProviderDefaults>,
): { provider: string; model: string } {
  const orchestrator = specialists.find(
    (s) => s.name?.toLowerCase() === "orchestrator",
  );
  const provider = (orchestrator?.provider || "").trim();
  const model = (orchestrator?.model || "").trim();
  if (provider && model && providers.includes(provider)) {
    return { provider, model };
  }
  const fallback = providers[0] || "openai";
  return { provider: fallback, model: defaults?.[fallback]?.model || "" };
}
