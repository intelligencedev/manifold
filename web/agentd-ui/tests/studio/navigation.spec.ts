import { config, flushPromises, mount } from "@vue/test-utils";
import { defineComponent, h, ref } from "vue";
import { createMemoryHistory, createRouter, RouterView } from "vue-router";
import { describe, expect, it, vi } from "vitest";
import { useStudioNavigation } from "@/router/studioNavigation";

describe("Studio navigation saves", () => {
  async function harness() {
    const studio = {
      save: vi.fn(async () => {}),
      close: vi.fn(async () => {}),
      hasUnsaved: vi.fn(() => true),
    };
    const view = defineComponent({
      setup() {
        const error = ref("");
        useStudioNavigation(studio, error);
        return () => h("p", error.value || "song");
      },
    });
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/studio/:projectId", component: view },
        { path: "/other", component: { render: () => h("p", "other") } },
      ],
    });
    await router.push("/studio/a");
    const plugins = config.global.plugins;
    config.global.plugins = [];
    let wrapper;
    try {
      wrapper = mount(RouterView, { global: { plugins: [router] } });
    } finally {
      config.global.plugins = plugins;
    }
    await router.isReady();
    return { studio, router, wrapper };
  }

  it("waits for a save before leaving and closes on unmount", async () => {
    const { studio, router, wrapper } = await harness();
    let resolve!: () => void;
    studio.save.mockImplementationOnce(
      () =>
        new Promise<void>((r) => {
          resolve = r;
        }),
    );
    const leaving = router.push("/other");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/studio/a");
    expect(studio.close).not.toHaveBeenCalled();
    resolve();
    await leaving;
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/other");
    expect(studio.close).toHaveBeenCalledTimes(1);
    wrapper.unmount();
  });

  it.each(["/other", "/studio/b"])(
    "blocks %s on save failure, retaining the current editor",
    async (target) => {
      const { studio, router, wrapper } = await harness();
      studio.save.mockRejectedValueOnce(new Error("offline"));
      await router.push(target);
      expect(router.currentRoute.value.path).toBe("/studio/a");
      expect(wrapper.text()).toContain("Navigation cancelled");
      expect(studio.close).not.toHaveBeenCalled();
      await router.push(target);
      expect(router.currentRoute.value.path).toBe(target);
      wrapper.unmount();
    },
  );

  it("warns on tab close only with unacknowledged work", async () => {
    const { studio, wrapper } = await harness();
    const dirty = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(dirty);
    expect(dirty.defaultPrevented).toBe(true);
    studio.hasUnsaved.mockReturnValue(false);
    const clean = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(clean);
    expect(clean.defaultPrevented).toBe(false);
    wrapper.unmount();
  });
});
