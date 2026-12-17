import { describe, expect, it } from "vitest";
import type { Specialist } from "@/api/client";
import { newSpecialistModel } from "@/lib/specialistDefaults";

const sp = (name: string, provider: string, model: string) =>
  ({ name, provider, model }) as Specialist;
const defaults = {
  openai: { provider: "openai", baseURL: "", model: "gpt-5" },
  openrouter: { provider: "openrouter", baseURL: "", model: "" },
};

describe("newSpecialistModel", () => {
  it("starts on the orchestrator's provider and model", () => {
    expect(
      newSpecialistModel(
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
    expect(newSpecialistModel([], ["openai", "openrouter"], defaults)).toEqual({
      provider: "openai",
      model: "gpt-5",
    });
  });

  it("ignores an orchestrator on a provider that is not offered", () => {
    expect(
      newSpecialistModel(
        [sp("orchestrator", "retired", "m")],
        ["openai"],
        defaults,
      ),
    ).toEqual({ provider: "openai", model: "gpt-5" });
  });
});
