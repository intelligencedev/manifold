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
it("requires an explicit strategy and starts without network grants", async () => {
  const v = {
    Enabled: true,
    Ready: true,
    Selector: "selector",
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
  const buttons = wrapper.findAll("button");
  const start = buttons[buttons.length - 1]!;
  expect(start.attributes("disabled")).toBeDefined();
  await wrapper.get('[aria-label="Desktop strategy"]').setValue("hybrid");
  await start.trigger("click");
  await flushPromises();
  expect(ComputerUse.Start).toHaveBeenCalledWith(
    "local",
    "scratch",
    "hybrid",
    "selector",
    "vision",
    false,
    false,
  );
  wrapper.unmount();
});

it("routes local desktop requests only to the matching chat and requires Run", async () => {
  ComputerUse.Status.mockResolvedValue({
    Enabled: true,
    Ready: true,
    Phase: "idle",
    Selector: "selector",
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
    "",
    false,
  );
  wrapper.unmount();
  expect(send("here")).toBe(true);
});
