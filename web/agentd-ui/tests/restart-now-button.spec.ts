import { mount, flushPromises } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi, beforeEach } from "vitest";
import RestartNowButton from "@/components/settings/RestartNowButton.vue";
import { Relaunch, resetNative } from "./support/native";

const { confirmDialog } = vi.hoisted(() => ({ confirmDialog: vi.fn() }));
vi.mock("@/composables/dialogs", () => ({ confirmDialog }));

async function mountButton() {
  const w = mount(RestartNowButton);
  await flushPromises();
  return w;
}

describe("RestartNowButton", () => {
  beforeEach(() => {
    confirmDialog.mockReset();
    resetNative("desktop");
    Relaunch.Available.mockResolvedValue(true);
  });
  afterEach(() => resetNative("web"));

  it("stays hidden in a browser and where the host cannot reopen itself", async () => {
    resetNative("web");
    const web = await mountButton();
    expect(web.find('[data-testid="restart-now"]').exists()).toBe(false);
    expect(Relaunch.Available).not.toHaveBeenCalled();
    web.unmount();

    resetNative("desktop");
    Relaunch.Available.mockResolvedValue(false);
    const unsupported = await mountButton();
    expect(unsupported.find('[data-testid="restart-now"]').exists()).toBe(false);
    unsupported.unmount();

    Relaunch.Available.mockRejectedValue(new Error("no host"));
    const failed = await mountButton();
    expect(failed.find('[data-testid="restart-now"]').exists()).toBe(false);
    failed.unmount();
  });

  it("restarts only after confirmation", async () => {
    const w = await mountButton();
    confirmDialog.mockResolvedValueOnce(false);
    await w.get('[data-testid="restart-now"]').trigger("click");
    await flushPromises();
    expect(Relaunch.Restart).not.toHaveBeenCalled();

    confirmDialog.mockResolvedValueOnce(true);
    await w.get('[data-testid="restart-now"]').trigger("click");
    await flushPromises();
    expect(Relaunch.Restart).toHaveBeenCalledTimes(1);
    expect(w.get('[data-testid="restart-now"]').text()).toBe("Restarting…");
    expect(w.get('[data-testid="restart-now"]').attributes("disabled")).toBeDefined();
    w.unmount();
  });

  it("falls back to quit-and-reopen advice when restart fails", async () => {
    Relaunch.Restart.mockRejectedValueOnce(new Error("fork failed"));
    confirmDialog.mockResolvedValueOnce(true);
    const w = await mountButton();
    await w.get('[data-testid="restart-now"]').trigger("click");
    await flushPromises();
    expect(w.get('[role="alert"]').text()).toBe(
      "Could not restart. Quit and reopen Manifold instead.",
    );
    expect(w.get('[data-testid="restart-now"]').attributes("disabled")).toBeUndefined();
    w.unmount();
  });
});
