import { fireEvent, render } from "@testing-library/vue";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import Scratchpad from "@/components/Scratchpad.vue";

const storageKey = "agentd.ui.scratchpad";

describe("Scratchpad", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  afterEach(() => {
    localStorage.clear();
  });

  it("opens and closes from the notes button", async () => {
    const view = render(Scratchpad);
    const button = view.getByRole("button", { name: "Toggle scratchpad" });

    await fireEvent.click(button);
    expect(view.getByRole("dialog", { name: "Scratchpad" })).toBeVisible();

    await fireEvent.click(button);
    expect(
      view.queryByRole("dialog", { name: "Scratchpad" }),
    ).not.toBeInTheDocument();
  });

  it("restores and persists notes in local storage", async () => {
    localStorage.setItem(storageKey, "Remember this");
    const view = render(Scratchpad);

    await fireEvent.click(
      view.getByRole("button", { name: "Toggle scratchpad" }),
    );
    const editor = view.getByRole("textbox", { name: "Scratchpad notes" });
    expect(editor).toHaveValue("Remember this");

    await fireEvent.update(editor, "Saved for the next restart");
    expect(localStorage.getItem(storageKey)).toBe("Saved for the next restart");
  });
});
