import { it, expect, vi } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";
import ChatSafari from "@/components/chat/ChatSafari.vue";
import { apiClient } from "@/api/clientCore";
vi.mock("@/api/clientCore", () => ({ apiClient: { request: vi.fn() } }));
it("isolates the one-time code from chat and stops access", async () => {
  const request = vi.mocked(apiClient.request);
  request.mockResolvedValue({
    status: 200,
    data: { project: "p", active: false },
  });
  const wrapper = mount(ChatSafari, {
    props: { chat: "chat", disabled: false },
  });
  await flushPromises();
  const panel = wrapper.get("dialog").element as HTMLDialogElement;
  panel.showModal = vi.fn();
  panel.close = vi.fn();
  await wrapper.get("button").trigger("click");
  await flushPromises();
  await wrapper.get("input").setValue("12345678");
  request.mockResolvedValueOnce({
    status: 200,
    data: { project: "p", active: true },
  });
  await wrapper.get("form").trigger("submit");
  await flushPromises();
  expect(request).toHaveBeenLastCalledWith({
    url: "/browser/safari/session",
    signal: expect.any(AbortSignal),
    method: "POST",
    params: { session_id: "chat" },
    data: { project: "p", code: "12345678" },
    headers: { "X-Manifold-Browser": "1" },
  });
  expect(wrapper.html()).not.toContain("12345678");
  expect(wrapper.text()).toContain("Safari counts active");
  request.mockResolvedValueOnce({ status: 204 });
  await wrapper.get("dialog button").trigger("click");
  await flushPromises();
  expect(request).toHaveBeenLastCalledWith(
    expect.objectContaining({ method: "DELETE", data: undefined }),
  );
  expect(wrapper.text()).not.toContain("counts active");
  wrapper.unmount();
});
