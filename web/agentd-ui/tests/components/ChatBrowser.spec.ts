import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, expect, it, vi } from "vitest";
import { browserSession } from "@/api/browser";
import ChatBrowser from "@/components/chat/ChatBrowser.vue";

vi.mock("@/api/browser", () => ({ browserSession: vi.fn() }));
beforeEach(() => {
  vi.mocked(browserSession).mockReset();
});
it("requires explicit site consent and stops a grant", async () => {
  const site = "https://fixture.invalid";
  const state = { origin: "", origins: [site], project: "p", last: "" };
  const api = vi
    .mocked(browserSession)
    .mockResolvedValueOnce(state)
    .mockResolvedValueOnce({ ...state, origin: site })
    .mockResolvedValueOnce(state);
  const w = mount(ChatBrowser, { props: { chat: "one" } });
  await flushPromises();
  expect(api).toHaveBeenCalledTimes(1);
  await w.findAll("dialog button")[1].trigger("click");
  await flushPromises();
  expect(api).toHaveBeenCalledWith(
    "one",
    "POST",
    {
      project: "p",
      origin: site,
    },
    false,
    expect.any(AbortSignal),
  );
  expect(w.text()).toContain("Browser active");
  await w.findAll("dialog button")[1].trigger("click");
  await flushPromises();
  expect(api).toHaveBeenCalledWith(
    "one",
    "DELETE",
    undefined,
    false,
    expect.any(AbortSignal),
  );
  w.unmount();
});
it("hides the control if the route is unavailable", async () => {
  vi.mocked(browserSession).mockResolvedValueOnce(undefined);
  const w = mount(ChatBrowser, { props: { chat: "one" } });
  await flushPromises();
  expect(w.find("button").exists()).toBe(false);
  w.unmount();
});

it("binds the displayed draft decision to its opaque review ID", async () => {
  const site = "https://fixture.invalid";
  const state = {
    origin: site,
    origins: [site],
    project: "p",
    last: "observe",
    edits: true,
  };
  const api = vi
    .mocked(browserSession)
    .mockResolvedValueOnce({
      ...state,
      review: {
        id: "review-one",
        label: "City",
        action: "fill",
        value: "Paris",
      },
    })
    .mockResolvedValueOnce(state);
  const w = mount(ChatBrowser, { props: { chat: "one" } });
  await flushPromises();
  expect(w.text()).toContain("Paris");
  await w
    .findAll("button")
    .find((b) => b.text() === "Approve this edit")
    ?.trigger("click");
  await flushPromises();
  expect(api).toHaveBeenCalledWith(
    "one",
    "POST",
    {
      review: "review-one",
      project: "p",
      accept: true,
    },
    false,
    expect.any(AbortSignal),
  );
  expect(w.text()).not.toContain("Paris");
  w.unmount();
});

it("offers a read-only next turn only after Chrome consent", async () => {
  const site = "https://fixture.invalid";
  const unarmed = { origins: [site], origin: "", project: "p", last: "" };
  const api = vi
    .mocked(browserSession)
    .mockResolvedValueOnce(unarmed)
    .mockResolvedValueOnce({ ...unarmed, origin: site });
  const w = mount(ChatBrowser, {
    props: { chat: "one", chrome: true, chromeOnly: false },
  });
  await flushPromises();
  expect(w.find('input[type="checkbox"]').exists()).toBe(false);
  await w
    .findAll("button")
    .find((b) => b.text() === "Allow")!
    .trigger("click");
  await flushPromises();
  await w.get('input[type="checkbox"]').setValue(true);
  expect(w.emitted("update:chromeOnly")).toEqual([[true]]);
  expect(api).toHaveBeenCalledTimes(2);
  w.unmount();
});
