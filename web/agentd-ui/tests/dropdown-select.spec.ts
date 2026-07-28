import { render } from "@testing-library/vue";
import { describe, expect, it } from "vitest";

import DropdownSelect from "@/components/DropdownSelect.vue";

describe("DropdownSelect", () => {
  it("selects an option added in the same render as the model update", async () => {
    const existing = { id: "existing", label: "Existing", value: "existing" };
    const mounted = { id: "mounted", label: "Mounted", value: "mounted" };
    const view = render(DropdownSelect, {
      props: {
        ariaLabel: "Project",
        modelValue: existing.value,
        options: [existing],
      },
    });

    await view.rerender({
      ariaLabel: "Project",
      modelValue: mounted.value,
      options: [mounted, existing],
    });

    const select = view.getByRole("combobox", {
      name: "Project",
    }) as HTMLSelectElement;
    expect(select.value).toBe(mounted.value);
    expect(select.selectedOptions[0]?.textContent).toContain(mounted.label);
  });
});
