import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import TtsSettingsPanel from "@/components/settings/TtsSettingsPanel.vue";

function mountPanel(tts: Record<string, unknown> = {}) {
  return mount(TtsSettingsPanel, {
    props: {
      config: { tts },
      secrets: [{ name: "OPENROUTER_KEY", description: "shared LLM key" }],
    },
  });
}

describe("TTS settings panel", () => {
  it("shows endpoint and credential fields for the external speech service", () => {
    const wrapper = mountPanel({ engine: "openai" });

    expect(wrapper.find("#tts-base-url").exists()).toBe(true);
    expect(wrapper.find("#tts-api-key-secret").exists()).toBe(true);
    expect(wrapper.find("#tts-model").exists()).toBe(true);
    expect(wrapper.find("#tts-voice").exists()).toBe(true);
    expect(wrapper.find("#tts-lang").exists()).toBe(true);
    expect(wrapper.find("#tts-engine").exists()).toBe(false);
    expect(wrapper.find("#tts-model-dir").exists()).toBe(false);
    expect(wrapper.find("#tts-steps").exists()).toBe(false);
  });

  // The credential is chosen from Settings > Secrets; there is no inline field
  // to paste a raw key into.
  it("offers no free-text API key", () => {
    const wrapper = mountPanel({ engine: "openai" });

    expect(wrapper.find("#tts-api-key").exists()).toBe(false);
    const options = wrapper
      .get("select#tts-api-key-secret")
      .findAll("option")
      .map((option) => option.attributes("value"));
    expect(options).toEqual(["", "OPENROUTER_KEY"]);
  });

  it("normalizes legacy born config to openai on save", async () => {
    const wrapper = mountPanel({
      engine: "born",
      baseURL: "http://127.0.0.1:8890/v1",
      voice: "alloy",
    });

    await wrapper.get("button").trigger("click");
    const [group, value] = wrapper.emitted("save")?.[0] as [string, any];
    expect(group).toBe("tts");
    expect(value).toMatchObject({
      engine: "openai",
      baseURL: "http://127.0.0.1:8890/v1",
      voice: "alloy",
    });
  });

  // Self-hosted OpenAI-compatible servers take sampling controls (cfg, seed)
  // that OpenAI's own API does not, and they name them differently per server —
  // hence a pass-through table rather than named fields.
  describe("extra request parameters", () => {
    it("round-trips saved parameters into editable rows", () => {
      const wrapper = mountPanel({
        engine: "openai",
        extraParams: { cfg: 1.3, seed: 42 },
      });

      const values = wrapper
        .findAll('input[aria-label^="Extra parameter"]')
        .map((input) => (input.element as HTMLInputElement).value);
      expect(values).toEqual(["cfg", "1.3", "seed", "42"]);
    });

    it("sends numbers as numbers and prose as a string", async () => {
      const wrapper = mountPanel({ engine: "openai" });

      await wrapper
        .get('button[aria-label="Add extra request parameter"]')
        .trigger("click");
      await wrapper
        .get('input[aria-label="Extra parameter 1 name"]')
        .setValue("seed");
      await wrapper
        .get('input[aria-label="Extra parameter 1 value"]')
        .setValue("42");
      await wrapper
        .get('button[aria-label="Add extra request parameter"]')
        .trigger("click");
      await wrapper
        .get('input[aria-label="Extra parameter 2 name"]')
        .setValue("instructions");
      await wrapper
        .get('input[aria-label="Extra parameter 2 value"]')
        .setValue("speak slowly");

      await wrapper.get("button").trigger("click");
      const [, value] = wrapper.emitted("save")?.at(-1) as [string, any];
      expect(value.extraParams).toEqual({
        seed: 42,
        instructions: "speak slowly",
      });
    });

    it("skips a row whose name is still blank", async () => {
      const wrapper = mountPanel({ engine: "openai" });

      await wrapper
        .get('button[aria-label="Add extra request parameter"]')
        .trigger("click");
      await wrapper
        .get('input[aria-label="Extra parameter 1 value"]')
        .setValue("1.3");

      await wrapper.get("button").trigger("click");
      const [, value] = wrapper.emitted("save")?.at(-1) as [string, any];
      expect(value.extraParams).toEqual({});
    });
  });

  it("emits the tts group on save", async () => {
    const wrapper = mountPanel({ engine: "openai", baseURL: "https://x/v1" });

    await wrapper.get("select#tts-api-key-secret").setValue("OPENROUTER_KEY");
    await wrapper.get("button").trigger("click");

    const [group, value] = wrapper.emitted("save")?.[0] as [string, unknown];
    expect(group).toBe("tts");
    expect(value).toMatchObject({
      engine: "openai",
      baseURL: "https://x/v1",
      apiKeySecret: "OPENROUTER_KEY",
    });
  });
});
