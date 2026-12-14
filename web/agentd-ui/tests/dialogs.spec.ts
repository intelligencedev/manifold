import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import MDialogHost from "@/components/ui/MDialogHost.vue";
import {
  activeDialog,
  alertDialog,
  confirmDialog,
  promptDialog,
} from "@/composables/dialogs";

// The host teleports to document.body, so assertions read the real DOM rather
// than the wrapper subtree.
function click(text: string) {
  const button = Array.from(
    document.body.querySelectorAll<HTMLButtonElement>(
      "[role=alertdialog] button",
    ),
  ).find((candidate) => candidate.textContent?.trim() === text);
  expect(button, `no "${text}" button`).toBeTruthy();
  button!.click();
  return flushPromises();
}

function buttonLabels() {
  return Array.from(
    document.body.querySelectorAll<HTMLButtonElement>(
      "[role=alertdialog] button",
    ),
  ).map((button) => button.textContent?.trim());
}

function dialogInput() {
  const input = document.body.querySelector<HTMLInputElement>(
    "[role=alertdialog] input",
  );
  expect(input).toBeTruthy();
  return input!;
}

describe("app dialogs", () => {
  let host: ReturnType<typeof mount>;

  beforeEach(() => {
    host = mount(MDialogHost, { attachTo: document.body });
  });

  afterEach(() => {
    host.unmount();
    expect(activeDialog.value).toBeNull();
  });

  it("resolves confirm dialogs from the host without window.confirm", async () => {
    // The desktop WKWebView never shows window.confirm(), so the host is the
    // only thing that can settle the promise.
    const pending = confirmDialog("Delete specialist scout?", {
      confirmLabel: "Delete",
    });
    await flushPromises();

    expect(activeDialog.value?.message).toBe("Delete specialist scout?");
    await click("Delete");

    await expect(pending).resolves.toBe(true);
    expect(activeDialog.value).toBeNull();
  });

  it("returns false when a confirm dialog is cancelled", async () => {
    const pending = confirmDialog("Delete team core?");
    await flushPromises();

    await click("Cancel");

    await expect(pending).resolves.toBe(false);
  });

  it("returns prompt input and null on cancel", async () => {
    const accepted = promptDialog("Folder name?", { defaultValue: "notes" });
    await flushPromises();

    const input = dialogInput();
    expect(input.value).toBe("notes");
    input.value = "designs";
    input.dispatchEvent(new Event("input"));
    await flushPromises();
    await click("OK");
    await expect(accepted).resolves.toBe("designs");

    const cancelled = promptDialog("Folder name?");
    await flushPromises();
    await click("Cancel");
    await expect(cancelled).resolves.toBeNull();
  });

  it("queues dialogs and shows them one at a time", async () => {
    const first = confirmDialog("First?");
    const second = alertDialog("Second.");
    await flushPromises();

    expect(activeDialog.value?.message).toBe("First?");
    await click("OK");
    await expect(first).resolves.toBe(true);

    expect(activeDialog.value?.message).toBe("Second.");
    // Alerts are acknowledge-only: no cancel affordance.
    expect(buttonLabels()).toEqual(["OK"]);
    await click("OK");
    await expect(second).resolves.toBeUndefined();
  });
});
