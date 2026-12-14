import { describe, it, expect } from "vitest";
import { mount } from "@vue/test-utils";
import KeyValueSecretEditor from "@/components/settings/KeyValueSecretEditor.vue";
import { SECRET_MASK } from "@/api/mcp";

const mountEditor = (props: {
  modelValue: Record<string, string>;
  secretKeys?: string[];
}) =>
  mount(KeyValueSecretEditor, {
    props: { label: "Environment variables", ...props },
  });

describe("KeyValueSecretEditor", () => {
  it("shows a masked, password-typed row for a server-held secret", () => {
    const wrapper = mountEditor({
      modelValue: { MODE: "stdio" },
      secretKeys: ["BRAVE_API_KEY"],
    });
    const secretInput = wrapper
      .findAll("input")
      .find((i) => i.attributes("placeholder") === SECRET_MASK);
    expect(secretInput).toBeTruthy();
    expect(secretInput!.attributes("type")).toBe("password");
  });

  it("renders non-secret values in the clear", () => {
    const wrapper = mountEditor({ modelValue: { MODE: "stdio" } });
    const input = wrapper
      .findAll("input")
      .find((i) => (i.element as HTMLInputElement).value === "stdio");
    expect(input!.attributes("type")).toBe("text");
  });

  it("emits an added row", async () => {
    const wrapper = mountEditor({ modelValue: {} });
    await wrapper.find('[data-test="add-row"]').trigger("click");
    expect(wrapper.emitted("update:modelValue")).toBeTruthy();
  });

  it("emits removal of a row", async () => {
    const wrapper = mountEditor({ modelValue: { MODE: "stdio" } });
    await wrapper.find('[data-test="remove-MODE"]').trigger("click");
    const emitted = wrapper.emitted("update:modelValue");
    expect(emitted![0][0]).toEqual({});
  });

  it("preserves stored values on focus and removes them only by request", async () => {
    const wrapper = mountEditor({
      modelValue: {},
      secretKeys: ["BRAVE_API_KEY"],
    });
    const secretInput = wrapper
      .findAll("input")
      .find((i) => i.attributes("placeholder") === SECRET_MASK);
    await secretInput!.trigger("focus");
    await secretInput!.trigger("blur");
    expect(wrapper.emitted("update:modelValue")).toBeUndefined();
    await wrapper.get('[data-test="remove-BRAVE_API_KEY"]').trigger("click");
    const emitted = wrapper.emitted("update:modelValue");
    expect(emitted![0][0]).toEqual({ BRAVE_API_KEY: "" });
  });
});
