import { fireEvent, render } from "@testing-library/vue";
import { expect, it, vi } from "vitest";
import ChatComposerPanel from "@/components/chat/ChatComposerPanel.vue";
import type { ChatComposerPanelModel } from "@/composables/chat/useChatViewController";

it("keeps Stop and the command warning available while drafting a follow-up", async () => {
  const sendCurrentPrompt = vi.fn();
  const stopStreaming = vi.fn();
  const model = {
    sessionActive: true,
    isStreaming: true,
    commandPolicyAllowAllActive: true,
    draft: "Include the source links",
    pendingAttachments: [],
    sendCurrentPrompt,
    stopStreaming,
  } as unknown as ChatComposerPanelModel;
  const { getByRole, getByText } = render(ChatComposerPanel, {
    props: { model, contextLabel: "87 / 100", contextPercent: 87 },
  });
  await fireEvent.focus(getByRole("textbox"));
  expect(getByText("All commands allowed")).toBeTruthy();
  await fireEvent.click(getByRole("button", { name: "Send message" }));
  expect(sendCurrentPrompt).toHaveBeenCalledTimes(1);
  expect(stopStreaming).not.toHaveBeenCalled();
  await fireEvent.click(getByRole("button", { name: "Stop generating" }));
  expect(stopStreaming).toHaveBeenCalledTimes(1);
});
