import { mount } from "@vue/test-utils";
import { nextTick } from "vue";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import ChatResponseText from "@/components/chat/ChatResponseText.vue";
import { renderMarkdown } from "@/utils/markdown";

let now = 0;
let frame: FrameRequestCallback | undefined;
beforeEach(() => {
  now = 0;
  frame = undefined;
  vi.spyOn(performance, "now").mockImplementation(() => now);
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => {
    frame = cb;
    return 1;
  });
  vi.stubGlobal("cancelAnimationFrame", () => {
    frame = undefined;
  });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function advance(ms: number) {
  now += ms;
  const cb = frame;
  frame = undefined;
  cb?.(now);
  await nextTick();
}

function start(text = "") {
  return mount(ChatResponseText, {
    props: {
      text,
      streaming: true,
      immediate: false,
      render: (value: string, streaming: boolean) =>
        renderMarkdown(value, { streaming }),
    },
  });
}

it("shows the first grapheme immediately and finishes a burst within a bounded time", async () => {
  const wrapper = start();
  const text = "👩🏽‍💻 writing a short answer with **emphasis**";
  await wrapper.setProps({ text });
  expect(wrapper.text()).toBe("👩🏽‍💻");
  await advance(32);
  expect(wrapper.text().length).toBeGreaterThan("👩🏽‍💻".length);
  expect(wrapper.text().length).toBeLessThan(text.length);
  await wrapper.setProps({ streaming: false });
  await advance(76);
  expect(wrapper.get("strong").text()).toBe("emphasis");
  expect(wrapper.emitted("progress")).toBeTruthy();
  expect(frame).toBeUndefined();
});

it("adapts the same burst to fast and slow arrivals", async () => {
  async function sample(interval: number) {
    const wrapper = start();
    let text = "";
    for (const letter of "abcde") {
      await wrapper.setProps({ text: (text += letter) });
      await advance(interval);
    }
    await wrapper.setProps({ text: text + "x".repeat(100) });
    await advance(32);
    const length = wrapper.text().length;
    await advance(180);
    expect(wrapper.text()).toBe(text + "x".repeat(100));
    wrapper.unmount();
    return length;
  }
  expect(await sample(20)).toBeGreaterThan(await sample(180));
});

it("keeps moving when deltas arrive faster than frames, then discards rolled back text", async () => {
  const wrapper = start("History");
  expect(wrapper.text()).toBe("History");
  for (let i = 1; i <= 45; i++) {
    now += 3;
    await wrapper.setProps({ text: "History" + "x".repeat(i) });
    if (i % 5 === 0) await advance(1);
  }
  expect(wrapper.text().length).toBeGreaterThan(30);
  await wrapper.setProps({ text: "History" });
  expect(wrapper.text()).toBe("History");
  expect(frame).toBeUndefined();
  await wrapper.setProps({ text: "History with a new ending" });
  await wrapper.setProps({ immediate: true, streaming: false });
  expect(wrapper.text()).toBe("History with a new ending");
  expect(frame).toBeUndefined();
});

it("respects reduced motion and cancels work on navigation", async () => {
  vi.stubGlobal("matchMedia", () => ({ matches: true }));
  const reduced = start();
  await reduced.setProps({ text: "Show all of this immediately" });
  expect(reduced.text()).toBe("Show all of this immediately");
  expect(frame).toBeUndefined();
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  const live = start();
  await live.setProps({ text: "An unfinished message" });
  expect(frame).toBeDefined();
  live.unmount();
  expect(frame).toBeUndefined();
});

it("keeps a pending Markdown line stable across spaces until completion", async () => {
  const wrapper = start();
  await wrapper.setProps({ text: "Hello\n## Weekly update " });
  await advance(190);
  expect(wrapper.get(".md-streaming-pending").text()).toBe("## Weekly update");
  await wrapper.setProps({ streaming: false });
  expect(wrapper.get("h2").text()).toBe("Weekly update");
});
