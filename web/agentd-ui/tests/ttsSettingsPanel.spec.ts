import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";

import TtsSettingsPanel from "@/components/settings/TtsSettingsPanel.vue";

const fetchTtsBornInfo = vi.fn();
vi.mock("@/api/tts", () => ({
  fetchTtsBornInfo: () => fetchTtsBornInfo(),
}));

const bornReady = {
  modelDir: "/home/u/.cache/manifold/supertonic-models",
  source: "discovered",
  voices: ["F1", "M1", "M2"],
  ready: true,
  problem: "",
};

function mountPanel(tts: Record<string, unknown> = {}) {
  return mount(TtsSettingsPanel, {
    props: {
      config: { tts },
      secrets: [{ name: "OPENROUTER_KEY", description: "shared LLM key" }],
    },
  });
}

beforeEach(() => {
  fetchTtsBornInfo.mockReset();
  fetchTtsBornInfo.mockResolvedValue(bornReady);
});

describe("TTS settings panel", () => {
  it("shows endpoint and credential fields for a proxy engine", () => {
    const wrapper = mountPanel({ engine: "openai" });

    expect(wrapper.find("#tts-base-url").exists()).toBe(true);
    expect(wrapper.find("#tts-api-key-secret").exists()).toBe(true);
    // Nothing about a local model directory applies to a hosted endpoint.
    expect(wrapper.find("#tts-model-dir").exists()).toBe(false);
    expect(wrapper.find("#tts-steps").exists()).toBe(false);
  });

  // The credential is chosen from Settings > Secrets; there is no inline field
  // to paste a raw key into any more.
  it("offers no free-text API key", () => {
    const wrapper = mountPanel({ engine: "openai" });

    expect(wrapper.find("#tts-api-key").exists()).toBe(false);
    const options = wrapper
      .get("select#tts-api-key-secret")
      .findAll("option")
      .map((option) => option.attributes("value"));
    expect(options).toEqual(["", "OPENROUTER_KEY"]);
  });

  // The whole point: picking born should leave a working configuration without
  // the operator having to remember a model path, a voice id, or the ranges.
  it("fills in born's fields from server-side discovery", async () => {
    const wrapper = mountPanel({ engine: "openai" });

    await wrapper.get("select#tts-engine").setValue("born");
    await flushPromises();

    expect(
      (wrapper.get("#tts-model-dir").element as HTMLInputElement).value,
    ).toBe(bornReady.modelDir);
    expect(
      (wrapper.get("select#tts-voice-born").element as HTMLSelectElement).value,
    ).toBe("F1");
    expect(
      (wrapper.get("select#tts-lang-born").element as HTMLSelectElement).value,
    ).toBe("en");
    expect((wrapper.get("#tts-steps").element as HTMLInputElement).value).toBe(
      "5",
    );
    expect((wrapper.get("#tts-speed").element as HTMLInputElement).value).toBe(
      "1.05",
    );
    // Endpoint and credential are meaningless for an in-process engine.
    expect(wrapper.find("#tts-base-url").exists()).toBe(false);
  });

  it("lists the voices the model directory actually ships", async () => {
    const wrapper = mountPanel({
      engine: "born",
      modelDir: bornReady.modelDir,
    });
    await flushPromises();

    const voices = wrapper
      .get("select#tts-voice-born")
      .findAll("option")
      .map((option) => option.attributes("value"));
    expect(voices).toEqual(["F1", "M1", "M2"]);
  });

  // A saved voice the directory does not ship must stay selected on open:
  // quietly swapping it would rewrite the operator's config on the next save.
  // Switching engines is the one case where replacing it is right, covered
  // below.
  it("keeps an unknown saved voice selectable", async () => {
    const wrapper = mountPanel({ engine: "born", voice: "vivian" });
    await flushPromises();

    const labels = wrapper
      .get("select#tts-voice-born")
      .findAll("option")
      .map((option) => option.text());
    expect(labels[0]).toBe("vivian (not in this model directory)");
  });

  // The reported failure: a config already on born with a blank model directory
  // opened, was saved unchanged, and every utterance then 503'd as silence.
  it("fills a blank model directory on open, not just on engine change", async () => {
    const wrapper = mountPanel({ engine: "born", voice: "F1" });
    await flushPromises();

    expect(
      (wrapper.get("#tts-model-dir").element as HTMLInputElement).value,
    ).toBe(bornReady.modelDir);
  });

  it("does not overwrite a model directory the operator already set", async () => {
    const wrapper = mountPanel({ engine: "openai", modelDir: "/models/mine" });

    await wrapper.get("select#tts-engine").setValue("born");
    await flushPromises();

    expect(
      (wrapper.get("#tts-model-dir").element as HTMLInputElement).value,
    ).toBe("/models/mine");
  });

  it("says so when no model directory can be found", async () => {
    fetchTtsBornInfo.mockResolvedValue({
      modelDir: "",
      source: "",
      voices: [],
      ready: false,
      problem: "",
    });
    const wrapper = mountPanel({ engine: "born" });
    await flushPromises();

    expect(wrapper.text()).toContain("No Supertonic model directory found");
  });

  // Switching to born from a proxy engine is different: the voice on record
  // ("alloy") belongs to the backend being left behind and born cannot load it.
  it("replaces a foreign voice when switching engines", async () => {
    const wrapper = mountPanel({ engine: "openai", voice: "alloy" });

    await wrapper.get("select#tts-engine").setValue("born");
    await flushPromises();

    expect(
      (wrapper.get("select#tts-voice-born").element as HTMLSelectElement).value,
    ).toBe("F1");
  });

  // Self-hosted OpenAI-compatible servers take sampling controls (cfg, seed)
  // that OpenAI's own API does not, and they name them differently per server —
  // hence a pass-through table rather than named fields.
  describe("extra request parameters", () => {
    // No parameter gets a field of its own: cfg is cfg_scale elsewhere, and a
    // named field would be right for one backend and wrong for the next.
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

    // A server wanting an integer seed rejects "42", so typed text has to reach
    // the wire with its JSON type intact.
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

    // born has no endpoint to send them to: its only knobs are steps and speed.
    it("is not offered for the local engine", async () => {
      const wrapper = mountPanel({ engine: "born" });
      await flushPromises();

      expect(wrapper.text()).not.toContain("Extra request parameters");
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
