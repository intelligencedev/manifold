import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import ExecutionPolicyEditor from "@/components/settings/ExecutionPolicyEditor.vue";

const execConfig = {
  maxCommandSeconds: 30,
  blockBinaries: ["curl"],
  commandRules: [
    {
      id: "default:cat",
      decision: "allow",
      pattern: ["cat"],
      contexts: ["cli", "terminal"],
      justification: "safe",
    },
  ],
  sandbox: { enabled: true },
};

describe("ExecutionPolicyEditor", () => {
  it("renders one row per rule instead of index-labelled boxes", () => {
    const wrapper = mount(ExecutionPolicyEditor, {
      props: { config: execConfig },
    });

    expect(wrapper.findAll("tbody tr")).toHaveLength(1);
    const patternInput = wrapper.get('input[aria-label="Rule 1 pattern"]');
    expect((patternInput.element as HTMLInputElement).value).toBe("cat");
    const contexts = wrapper.get('input[aria-label="Rule 1 contexts"]');
    expect((contexts.element as HTMLInputElement).value).toBe("cli, terminal");
  });

  it("emits only the keys it owns so the server merge keeps the rest", async () => {
    const wrapper = mount(ExecutionPolicyEditor, {
      props: { config: execConfig },
    });

    await wrapper
      .get('input[aria-label="Rule 1 pattern"]')
      .setValue("cat, bat");
    await wrapper.get("header button").trigger("click");

    const saves = wrapper.emitted("save");
    expect(saves).toHaveLength(1);
    const [group, value] = saves![0] as [string, Record<string, unknown>];
    expect(group).toBe("exec");
    expect(Object.keys(value).sort()).toEqual([
      "blockBinaries",
      "commandRules",
    ]);
    const rules = value.commandRules as { pattern: string[] }[];
    expect(rules[0].pattern).toEqual(["cat", "bat"]);
  });

  it("adds and removes rules", async () => {
    const wrapper = mount(ExecutionPolicyEditor, {
      props: { config: execConfig },
    });

    const addButton = wrapper
      .findAll("button")
      .find((button) => button.text() === "Add rule")!;
    await addButton.trigger("click");
    expect(wrapper.findAll("tbody tr")).toHaveLength(2);

    await wrapper.get('button[aria-label="Remove rule 2"]').trigger("click");
    expect(wrapper.findAll("tbody tr")).toHaveLength(1);
  });
});
