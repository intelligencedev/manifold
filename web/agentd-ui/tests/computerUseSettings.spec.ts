import { flushPromises, mount } from "@vue/test-utils";
import { expect, it, vi } from "vitest";
import ComputerUseSettingsPanel from "@/components/settings/ComputerUseSettingsPanel.vue";
import { ComputerUse } from "./support/native";

const realtimeMock = vi.hoisted(() => ({
  fetchRealtimeSettings: vi.fn(async () => ({
    revision: 1,
    config: {
      mode: "native",
      activeProfileId: "omni-1",
      profiles: [
        {
          id: "omni-1",
          name: "MiniCPM-o (llama.cpp-omni)",
          adapter: "llamacpp_omni",
          endpoint: "ws://192.168.1.7:19095/backend",
        },
        {
          id: "openai-1",
          name: "OpenAI Realtime",
          adapter: "openai_realtime",
          endpoint: "wss://api.openai.com/v1/realtime",
        },
      ],
    },
    adapters: [],
  })),
}));

vi.mock("@/api/realtimeNative", async () => {
  const actual = await vi.importActual<typeof import("@/api/realtimeNative")>(
    "@/api/realtimeNative",
  );
  return {
    ...actual,
    fetchRealtimeSettings: realtimeMock.fetchRealtimeSettings,
  };
});

it("keeps Decisions opt-in and distinguishes comparison from active clicks", async () => {
  const previous = document.documentElement.dataset.host;
  document.documentElement.dataset.host = "desktop";
  const saved = { enabled: true, decisionsFirst: false, decisionsShadow: false, decisionsView: "" };
  ComputerUse.GetSettings.mockResolvedValueOnce({ saved });
  ComputerUse.SaveSettings.mockImplementation(async (value) => ({ saved: { ...value } }));
  const wrapper = mount(ComputerUseSettingsPanel, {
    global: { stubs: { ScreenAccess: true, RestartNowButton: true } },
  });
  try {
    await flushPromises();
    const input = (name: string) =>
      wrapper.findAll("label").find((label) => label.text().includes(name))!.get("input");
    const active = input("Use Decisions first");
    const shadow = input("Compare Decisions");
    expect(active.element.checked).toBe(false);
    expect(shadow.element.checked).toBe(false);
    await shadow.setValue(true);
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(ComputerUse.SaveSettings).toHaveBeenCalledWith({ ...saved, decisionsShadow: true });
    await active.setValue(true);
    expect(shadow.element.disabled).toBe(true);
    expect(shadow.element.checked).toBe(false);
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(ComputerUse.SaveSettings).toHaveBeenLastCalledWith({ ...saved, decisionsFirst: true });
    const view = wrapper.get("select");
    expect(view.element.value).toBe("");
    expect(view.element.disabled).toBe(false);
    await view.setValue("screenshot");
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(ComputerUse.SaveSettings).toHaveBeenLastCalledWith({
      ...saved,
      decisionsFirst: true,
      decisionsView: "screenshot",
    });

    const visionSelect = wrapper.get('select[aria-label="Desktop vision model"]');
    const options = visionSelect.findAll("option").map((opt) => opt.attributes("value"));
    expect(options).toEqual(["", "omni-1"]);
    await visionSelect.setValue("omni-1");
    await wrapper.get("button").trigger("click");
    await flushPromises();
    expect(ComputerUse.SaveSettings).toHaveBeenLastCalledWith({
      ...saved,
      decisionsFirst: true,
      decisionsView: "screenshot",
      visionProfileId: "omni-1",
    });
  } finally {
    wrapper.unmount();
    if (previous === undefined) delete document.documentElement.dataset.host;
    else document.documentElement.dataset.host = previous;
  }
});
