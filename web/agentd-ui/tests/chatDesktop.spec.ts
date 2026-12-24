import { mount, flushPromises } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import ChatDesktop from "@/components/chat/ChatDesktop.vue";
import { ComputerUse } from "./support/native";

it("keeps disabled desktop controls out of the existing chat", async () => {
  ComputerUse.Status.mockResolvedValueOnce({ Enabled: false });
  const wrapper = mount(ChatDesktop, { props: { chat: "chat" } });
  await flushPromises();
  expect(wrapper.find("button").exists()).toBe(false);
  wrapper.unmount();
});
it("starts only after an instruction is given", async () => {
  const v = {
    Enabled: true,
    Ready: true,
    Chat: "local",
    SelectorCalls: 3,
    SelectorClicks: 1,
    SelectorFallback: "low_confidence",
    Vision: "vision",
    Phase: "idle",
  };
  ComputerUse.Status.mockResolvedValue(v);
  const wrapper = mount(ChatDesktop, { props: { chat: "local" } });
  await flushPromises();
  const dialog = wrapper.get("dialog").element as HTMLDialogElement;
  dialog.showModal = vi.fn();
  await wrapper.get("button").trigger("click");
  await flushPromises();
  expect(wrapper.text()).toContain("Decisions calls 3 · Clicks 1");
  expect(wrapper.text()).toContain("Last handoff low confidence");
  const buttons = wrapper.findAll("button");
  const start = buttons[buttons.length - 1]!;
  expect(start.attributes("disabled")).toBeDefined();
  await wrapper.get('[aria-label="Desktop instruction"]').setValue("Calculator: 2+3");
  await start.trigger("click");
  await flushPromises();
  expect(ComputerUse.StartDesktop).toHaveBeenCalledWith(
    "local",
    "Calculator: 2+3",
    "vision",
    true,
  );
  ComputerUse.StartDesktop.mockClear();
  wrapper.unmount();
});

it("routes local desktop requests only to the matching chat and requires Run", async () => {
  ComputerUse.Status.mockResolvedValue({
    Enabled: true,
    Ready: true,
    Phase: "idle",
    Vision: "vision",
  });
  const wrapper = mount(ChatDesktop, { props: { chat: "here" } });
  await flushPromises();
  const dialog = wrapper.get("dialog").element as HTMLDialogElement;
  dialog.showModal = vi.fn();
  const send = (chat: string) =>
    window.dispatchEvent(
      new CustomEvent("manifold:desktop-request", {
        cancelable: true,
        detail: { chat, request: "Calculator: 2+3" },
      }),
    );
  expect(send("other")).toBe(true);
  expect(send("here")).toBe(false);
  await flushPromises();
  expect(ComputerUse.StartDesktop).not.toHaveBeenCalled();
  await wrapper
    .findAll("button")
    .find((b) => b.text() === "Run on Mac")!
    .trigger("click");
  expect(ComputerUse.StartDesktop).toHaveBeenCalledWith(
    "here",
    "Calculator: 2+3",
    "vision",
    true,
  );
  wrapper.unmount();
  expect(send("here")).toBe(true);
});

it("shows approvals above the composer without opening the dialog", async () => {
  const dock = document.createElement("div");
  ComputerUse.Status.mockResolvedValue({
    Enabled: true,
    Ready: true,
    Active: true,
    Chat: "here",
    Phase: "waiting",
    Preview: "Send the draft",
    Approval: "once",
    Expires: Date.now() + 30000,
  });
  const wrapper = mount(ChatDesktop, { props: { chat: "here", dock } });
  await flushPromises();
  expect(wrapper.get("dialog").element.open).toBeFalsy();
  expect(dock.textContent).toContain("Send the draft");
  dock.querySelector("button")!.click();
  await flushPromises();
  expect(ComputerUse.Decide).toHaveBeenCalledWith("here", "once", true);
  wrapper.unmount();
});
