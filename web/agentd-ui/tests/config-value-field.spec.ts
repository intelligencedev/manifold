import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import ConfigValueField from "@/components/settings/ConfigValueField.vue";
import { llmProviderBackend } from "@/constants/llmProviders";

describe("ConfigValueField LLM clients", () => {
  it("routes OpenRouter settings through the OpenAI Responses config", () => {
    expect(llmProviderBackend("openrouter")).toBe("openai");
  });

  it("shows one supported provider configuration at a time", async () => {
    const wrapper = mount(ConfigValueField, {
      props: {
        label: "Evolving memory client",
        modelValue: {
          provider: "openai",
          openai: { model: "gpt-5-mini", apiKey: "[REDACTED]" },
          anthropic: { model: "claude-sonnet-4-6", maxTokens: 4096 },
          google: { model: "gemini-2.5-pro", timeoutSeconds: 30 },
        },
      },
    });

    const provider = wrapper.get("select[data-llm-provider]");
    expect(
      provider.findAll("option").map((option) => option.attributes("value")),
    ).toEqual([
      "openai",
      "openai-account",
      "anthropic",
      "anthropic-account",
      "google",
      "openrouter",
      "llamacpp",
      "local",
    ]);
    expect(wrapper.find("#config-maxtokens").exists()).toBe(false);

    await provider.setValue("anthropic");
    await wrapper.setProps({
      modelValue: {
        provider: "anthropic",
        openai: { model: "gpt-5-mini", apiKey: "[REDACTED]" },
        anthropic: { model: "claude-sonnet-4-6", maxTokens: 4096 },
        google: { model: "gemini-2.5-pro", timeoutSeconds: 30 },
      },
    });

    expect(wrapper.find("#config-maxtokens").exists()).toBe(true);
    expect(wrapper.findAll("#config-model")).toHaveLength(1);
  });
});

describe("ConfigValueField flattening", () => {
  const nested = {
    enabled: true,
    reactor: { confidenceFloor: 0.35, confidenceDropDelta: 0.3 },
    retrieval: { maxNodes: 10, hops: { defaultHops: 2 } },
  };

  it("renders nested config without stacked bordered fieldsets", () => {
    const wrapper = mount(ConfigValueField, {
      props: { label: "Context archaeology", modelValue: nested, root: true },
    });

    // The old editor wrapped every object in <fieldset><legend>, which is what
    // produced boxes inside boxes repeating the same words.
    expect(wrapper.findAll("fieldset")).toHaveLength(0);
    expect(wrapper.findAll("legend")).toHaveLength(0);
  });

  it("does not repeat the group title the container already shows", () => {
    const wrapper = mount(ConfigValueField, {
      props: { label: "Context archaeology", modelValue: nested, root: true },
    });

    expect(wrapper.text()).not.toContain("Context archaeology");
  });

  it("flattens beyond one nested level instead of nesting further", () => {
    const wrapper = mount(ConfigValueField, {
      props: { label: "Context archaeology", modelValue: nested, root: true },
    });

    // hops lives two levels down; its leaf is hoisted into the retrieval grid.
    expect(wrapper.find("#config-defaulthops").exists()).toBe(true);
  });

  it("hides its provider select when an outer control owns the provider", () => {
    const wrapper = mount(ConfigValueField, {
      props: {
        label: "Provider capabilities",
        modelValue: {
          provider: "openai",
          openai: { model: "gpt-5-mini" },
          anthropic: { model: "claude-sonnet-4-6", maxTokens: 4096 },
        },
        root: true,
        providerOverride: "anthropic",
      },
    });

    expect(wrapper.find("select[data-llm-provider]").exists()).toBe(false);
    // Follows the outer provider rather than the stored one.
    expect(wrapper.find("#config-maxtokens").exists()).toBe(true);
  });
});
