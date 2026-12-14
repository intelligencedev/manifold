import { mount } from "@vue/test-utils";
import { expect, it } from "vitest";
import ContextWindows from "@/components/settings/ContextWindows.vue";

it("adds a model, keeps edits through an unrelated save and clears the last override", async () => {
  const value = { contextWindows: null, defaultContextWindowTokens: 0 };
  const panel = mount(ContextWindows, { props: { value, saving: false } });
  await panel.get("[data-add]").trigger("click");
  await panel.get('input[type="text"]').setValue(" sample ");
  await panel.get('[aria-label="Window 1 in tokens"]').setValue(64000);
  await panel.setProps({ value: { ...value } });
  await panel.get("form").trigger("submit");
  expect(panel.emitted("save")?.[0]).toEqual([
    "models",
    { contextWindows: { sample: 64000 }, defaultContextWindowTokens: 0 },
  ]);
  await panel.get('[aria-label="Remove model 1"]').trigger("click");
  await panel.get("form").trigger("submit");
  expect(panel.emitted("save")?.[1]).toEqual([
    "models",
    { contextWindows: {}, defaultContextWindowTokens: 0 },
  ]);
});

it("blocks duplicate model names, fractional sizes and concurrent submits", async () => {
  const panel = mount(ContextWindows, {
    props: {
      value: { contextWindows: { a: 2048 }, defaultContextWindowTokens: 1000 },
      saving: false,
    },
  });
  await panel.get("[data-add]").trigger("click");
  const model = panel.get('[aria-label="Model 2"]');
  const count = panel.get('[aria-label="Window 2 in tokens"]');
  await model.setValue("a ");
  await count.setValue("4000");
  await panel.get("form").trigger("submit");
  expect(panel.get('[role="alert"]').text()).toContain("once");
  await model.setValue("b");
  await count.setValue("1.25");
  await panel.get("form").trigger("submit");
  expect(panel.get('[role="alert"]').text()).toContain("whole");
  await count.setValue("3500");
  await panel.setProps({ saving: true });
  await panel.get("form").trigger("submit");
  expect(panel.emitted("save")).toBeUndefined();
});
