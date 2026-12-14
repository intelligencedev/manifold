import { mount } from "@vue/test-utils";
import { it, expect } from "vitest";
import TranscriptionSettings from "@/components/settings/TranscriptionSettings.vue";
it("does not transfer credentials when changing transcription destinations", async () => {
  const panel = mount(TranscriptionSettings, {
    props: {
      config: {
        stt: {
          engine: "openai",
          model: "small",
          baseURL: "https://example.invalid",
          apiKeySecret: "voice",
        },
      },
      secrets: [],
    },
  });
  expect(panel.text()).toContain("voice");
  await panel.get('input[type="url"]').setValue("https://other.invalid");
  await panel.get("button").trigger("click");
  expect(panel.emitted("save")?.[0]).toEqual([
    "stt",
    {
      engine: "openai",
      model: "small",
      baseURL: "https://other.invalid",
      apiKeySecret: "",
      modelDir: "",
    },
  ]);
  await panel.get("select").setValue("moonshine");
  expect(panel.get("button").attributes("disabled")).toBeDefined();
  await panel.get("input").setValue("/models/stt");
  await panel.get("button").trigger("click");
  expect(panel.emitted("save")?.[1]).toEqual([
    "stt",
    {
      engine: "moonshine",
      modelDir: "/models/stt",
      model: "",
      baseURL: "",
      apiKeySecret: "",
    },
  ]);
});
