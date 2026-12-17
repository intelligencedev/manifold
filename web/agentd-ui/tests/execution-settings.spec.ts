import { mount, flushPromises } from "@vue/test-utils";
import { describe, expect, it, vi, beforeEach } from "vitest";
import ExecutionSettings from "@/components/settings/ExecutionSettings.vue";
import { Relaunch, resetNative } from "./support/native";

const { get, put, confirmDialog } = vi.hoisted(() => ({
  get: vi.fn(),
  put: vi.fn(),
  confirmDialog: vi.fn(),
}));
vi.mock("@/api/client", () => ({ apiClient: { get, put } }));
vi.mock("@/composables/dialogs", () => ({ confirmDialog }));
const active = { maxSteps: 10, maxToolParallelism: 0, sandbox: "enforced" };
const current = { data: { revision: 5, active, next: active } };
async function openPanel() {
  const panel = mount(ExecutionSettings);
  await flushPromises();
  return panel;
}
describe("execution preferences", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    get.mockResolvedValue(current);
  });
  it("keeps the current run unchanged when explicitly removing the step limit", async () => {
    const panel = await openPanel();
    for (const step of ["", "-1", "1.5"]) {
      await panel.get("#agent-max-steps").setValue(step);
      expect(panel.get("button").attributes("disabled")).toBeDefined();
    }
    await panel.get("#agent-max-steps").setValue("0");
    put.mockResolvedValueOnce({
      data: { revision: 6, active, next: { ...active, maxSteps: 0 } },
    });
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(put).toHaveBeenCalledWith(
      "/settings/execution",
      { revision: 5, maxSteps: 0, maxToolParallelism: 0, sandbox: "enforced" },
      expect.objectContaining({ signal: expect.anything() }),
    );
    expect(panel.findAll("dd").map((item) => item.text())).toEqual([
      "10 steps · No parallel limit · enforced",
      "Unlimited steps · No parallel limit · enforced",
    ]);
    expect(panel.get('[role="status"]').text()).toBe("Restart required");
    expect(panel.emitted("saved")).toEqual([[5, 6]]);
    panel.unmount();
  });
  it("validates the parallel limit, supports discard, and shows the pending restart", async () => {
    const panel = await openPanel();
    const field = panel.get("#agent-max-parallel");
    for (const invalid of ["", "-1", "2.2", "9007199254740992"]) {
      await field.setValue(invalid);
      expect(panel.get("button").attributes("disabled")).toBeDefined();
    }
    await field.setValue("4");
    await panel.findAll("button")[1].trigger("click");
    expect((field.element as HTMLInputElement).value).toBe("0");
    await field.setValue("1");
    const next = { ...active, maxToolParallelism: 1 };
    put.mockResolvedValueOnce({ data: { revision: 6, active, next } });
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(put.mock.calls.at(-1)?.[1]).toEqual({ ...next, revision: 5 });
    expect(panel.text()).toContain("One tool at a time");
    expect(panel.text()).toContain("Restart required");
    panel.unmount();
  });
  it("requires confirmation before disabling the sandbox", async () => {
    const panel = await openPanel();
    await panel.get("#agent-sandbox").setValue("off");
    confirmDialog.mockResolvedValueOnce(false);
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(confirmDialog).toHaveBeenCalledOnce();
    expect(put).not.toHaveBeenCalled();
    await panel.findAll("button")[1].trigger("click");
    expect(panel.find('[role="alert"]').exists()).toBe(false);
    panel.unmount();
  });
  it("allows retry on a storage failure and requires reload on conflict", async () => {
    const panel = await openPanel();
    await panel.get("#agent-max-steps").setValue("100");
    put
      .mockRejectedValueOnce(new Error("private path"))
      .mockRejectedValueOnce({ response: { status: 409 } });
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(panel.get('[role="alert"]').text()).toContain("Check storage");
    expect(panel.text()).not.toContain("private path");
    await panel.get("button").trigger("click");
    await flushPromises();
    expect(panel.get("button").attributes("disabled")).toBeDefined();
    expect(panel.get('[role="alert"]').text()).toContain("Reload");
    await panel.get("button.underline").trigger("click");
    await flushPromises();
    expect(get).toHaveBeenCalledTimes(2);
    expect(panel.find('[role="alert"]').exists()).toBe(false);
    panel.unmount();
  });
  it("aborts a pending load when leaving Settings", async () => {
    get.mockReturnValueOnce(new Promise(() => {}));
    const panel = await openPanel();
    const signal = get.mock.calls[0][1].signal;
    expect(signal.aborted).toBe(false);
    panel.unmount();
    expect(signal.aborted).toBe(true);
  });
  it("offers Restart now on the desktop once a saved change is pending", async () => {
    resetNative("desktop");
    Relaunch.Available.mockResolvedValue(true);
    get.mockResolvedValue({
      data: { revision: 6, active, next: { ...active, maxSteps: 11 } },
    });
    const panel = await openPanel();
    expect(panel.find('[data-testid="restart-now"]').exists()).toBe(true);
    await panel.get("#agent-max-steps").setValue(12);
    expect(panel.find('[data-testid="restart-now"]').exists()).toBe(false);
    panel.unmount();
    resetNative("web");
  });
});
