import { flushPromises, mount } from "@vue/test-utils";
import { it, expect, vi } from "vitest";
import ChatBrowserControls from "@/components/chat/ChatBrowserControls.vue";
import { apiClient } from "@/api/clientCore";
vi.mock("@/api/clientCore", () => ({ apiClient: { request: vi.fn() } }));
it("disposes all browser permissions on project changes and ignores late grants", async () => {
  const requests = vi.mocked(apiClient.request);
  type Response = Awaited<ReturnType<typeof apiClient.request>>;
  let complete!: (value: Response) => void;
  const promise = new Promise<Response>((resolve) => {
    complete = resolve;
  });
  requests.mockReturnValue(promise);
  const controls = mount(ChatBrowserControls, {
    props: { chat: "a", project: "p", saving: false, chromeOnly: false },
  });
  expect(requests).toHaveBeenCalledTimes(3);
  const signals = requests.mock.calls.map(([req]) => req.signal);
  await controls.setProps({ saving: true });
  expect(signals.every((signal) => signal?.aborted)).toBe(true);
  expect(controls.find("button").exists()).toBe(false);
  requests.mockResolvedValue({ status: 204, data: {} });
  await controls.setProps({ project: "new", saving: false });
  complete({
    status: 200,
    data: {
      origin: "https://fixture.invalid",
      origins: ["https://fixture.invalid"],
      project: "p",
      active: true,
    },
  });
  await flushPromises();
  expect(requests).toHaveBeenCalledTimes(6);
  expect(controls.text()).not.toContain("active");
  await controls.setProps({ project: "p" });
  expect(requests).toHaveBeenCalledTimes(9);
  await controls.setProps({ chat: "b" });
  expect(requests).toHaveBeenCalledTimes(12);
  // Switching chats only reads the new chat's state. It must not revoke or
  // grant anything for the chat the user left.
  const calls = requests.mock.calls.map(([req]) => req);
  expect(calls.every((req) => (req.method ?? "GET") === "GET")).toBe(true);
  expect(
    calls
      .slice(9)
      .map((req) => (req.params as { session_id?: string })?.session_id),
  ).toEqual(["b", "b", "b"]);
  controls.unmount();
  expect(requests.mock.calls.every(([req]) => req.signal?.aborted)).toBe(true);
});
