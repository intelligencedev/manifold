import { describe, expect, it } from "vitest";
import type { Agent } from "@/api/client";
import { newAgentModel } from "@/lib/agentDefaults";

const sp = (name: string, provider: string, model: string) =>
  ({ name, provider, model }) as Agent;
const defaults = {
  openai: { provider: "openai", baseURL: "", model: "gpt-5" },
  openrouter: { provider: "openrouter", baseURL: "", model: "" },
};

describe("newAgentModel", () => {
  it("starts on the orchestrator's provider and model", () => {
    expect(
      newAgentModel(
        [
          sp("coder", "openai", "x"),
          sp("orchestrator", "openrouter", "deepseek/v4"),
        ],
        ["openai", "openrouter"],
        defaults,
      ),
    ).toEqual({ provider: "openrouter", model: "deepseek/v4" });
  });

  it("falls back to the first provider's default model", () => {
    expect(newAgentModel([], ["openai", "openrouter"], defaults)).toEqual({
      provider: "openai",
      model: "gpt-5",
    });
  });

  it("ignores an orchestrator on a provider that is not offered", () => {
    expect(
      newAgentModel(
        [sp("orchestrator", "retired", "m")],
        ["openai"],
        defaults,
      ),
    ).toEqual({ provider: "openai", model: "gpt-5" });
  });
});
