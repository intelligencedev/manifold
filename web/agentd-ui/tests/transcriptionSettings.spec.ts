import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SpeechModels } from "@/api/speechModels";

const api = vi.hoisted(() => ({
  fetchSpeechModels: vi.fn(),
  downloadSpeechModel: vi.fn(),
  cancelSpeechModel: vi.fn(),
  removeSpeechModel: vi.fn(),
}));
vi.mock("@/api/speechModels", async (importActual) => ({
  ...(await importActual<typeof import("@/api/speechModels")>()),
  ...api,
}));

import TranscriptionSettings from "@/components/settings/TranscriptionSettings.vue";

const MB = 1 << 20;

function models(
  base: Partial<SpeechModels["models"][number]> = {},
): SpeechModels {
  return {
    directory: "/profile/speech",
    models: [
      {
        id: "moonshine-tiny",
        name: "Moonshine Tiny",
        state: "missing",
        received: 0,
        total: 100 * MB,
      },
      {
        id: "moonshine-base",
        name: "Moonshine Base",
        state: "missing",
        received: 0,
        total: 200 * MB,
        ...base,
      },
    ],
  };
}

function mountPanel(stt: Record<string, unknown>) {
  return mount(TranscriptionSettings, {
    props: { config: { stt }, secrets: [] },
  });
}

const status = (panel: ReturnType<typeof mountPanel>) =>
  panel.get('[data-test="model-status"]');

function button(panel: ReturnType<typeof mountPanel>, label: string) {
  const found = panel.findAll("button").find((b) => b.text().startsWith(label));
  if (!found) throw new Error(`no button ${label}`);
  return found;
}

beforeEach(() => {
  for (const fn of Object.values(api)) fn.mockReset();
  api.fetchSpeechModels.mockResolvedValue(models());
});
afterEach(() => {
  vi.useRealTimers();
});

describe("transcription settings", () => {
  it("does not transfer credentials when changing transcription destinations", async () => {
    const panel = mountPanel({
      engine: "openai",
      model: "small",
      baseURL: "https://example.invalid",
      apiKeySecret: "voice",
    });
    expect(panel.text()).toContain("voice");
    expect(api.fetchSpeechModels).not.toHaveBeenCalled();
    await panel.get('input[type="url"]').setValue("https://other.invalid");
    await panel.get('[data-test="save-transcription"]').trigger("click");
    expect(panel.emitted("save")?.[0]).toEqual([
      "stt",
      {
        engine: "openai",
        model: "small",
        baseURL: "https://other.invalid",
        apiKeySecret: "",
        modelDir: "",
      },
    ]);

    // Choosing Moonshine needs no folder: the app manages the model.
    await panel.get("select").setValue("moonshine");
    await flushPromises();
    expect(api.fetchSpeechModels).toHaveBeenCalledTimes(1);
    const save = panel.get('[data-test="save-transcription"]');
    expect(save.attributes("disabled")).toBeUndefined();
    await panel.get('[data-test="local-model"]').setValue("moonshine-tiny");
    await save.trigger("click");
    expect(panel.emitted("save")?.[1]).toEqual([
      "stt",
      {
        engine: "moonshine",
        modelDir: "",
        model: "moonshine-tiny",
        baseURL: "",
        apiKeySecret: "",
      },
    ]);
  });

  it("keeps a folder saved by an earlier version until it is cleared", async () => {
    const panel = mountPanel({ engine: "moonshine", modelDir: "/models/stt" });
    await flushPromises();
    const folder = panel.get('[data-test="legacy-folder"]');
    expect((folder.element as HTMLInputElement).value).toBe("/models/stt");
    expect(panel.find('[data-test="model-status"]').exists()).toBe(false);
    await panel.get('[data-test="save-transcription"]').trigger("click");
    expect(panel.emitted("save")?.[0]?.[1]).toMatchObject({
      engine: "moonshine",
      modelDir: "/models/stt",
      model: "",
    });

    await folder.setValue("");
    expect(panel.find('[data-test="model-status"]').exists()).toBe(true);
    await panel.get('[data-test="save-transcription"]').trigger("click");
    expect(panel.emitted("save")?.[1]?.[1]).toMatchObject({
      engine: "moonshine",
      modelDir: "",
      model: "moonshine-base",
    });
  });

  it("downloads with progress, polls, and can cancel", async () => {
    vi.useFakeTimers();
    api.downloadSpeechModel.mockResolvedValue(
      models({ state: "downloading", received: 50 * MB }),
    );
    api.cancelSpeechModel.mockResolvedValue(models());
    const panel = mountPanel({ engine: "moonshine", model: "moonshine-base" });
    await flushPromises();
    expect(status(panel).text()).toContain("Not downloaded.");
    expect(status(panel).text()).toContain("Stored in /profile/speech");

    await button(panel, "Download").trigger("click");
    await flushPromises();
    expect(api.downloadSpeechModel).toHaveBeenCalledWith("moonshine-base");
    expect(status(panel).text()).toContain(
      "Downloading… 25% (50 MB of 200 MB)",
    );
    expect(panel.get("progress").attributes("value")).toBe("25");

    api.fetchSpeechModels.mockResolvedValue(
      models({ state: "downloading", received: 100 * MB }),
    );
    await vi.advanceTimersByTimeAsync(1000);
    expect(status(panel).text()).toContain("50%");

    await button(panel, "Cancel download").trigger("click");
    await flushPromises();
    expect(api.cancelSpeechModel).toHaveBeenCalledWith("moonshine-base");
    expect(status(panel).text()).toContain("Not downloaded.");
    // Polling stops once nothing is downloading.
    const calls = api.fetchSpeechModels.mock.calls.length;
    await vi.advanceTimersByTimeAsync(5000);
    expect(api.fetchSpeechModels.mock.calls.length).toBe(calls);
  });

  it("shows the server's failure and offers a retry", async () => {
    api.fetchSpeechModels.mockResolvedValue(
      models({
        state: "error",
        error: "A downloaded file did not match its checksum.",
      }),
    );
    api.downloadSpeechModel.mockRejectedValue({
      response: {
        data: { error: "Not enough free disk space for this speech model." },
      },
    });
    const panel = mountPanel({ engine: "moonshine" });
    await flushPromises();
    expect(status(panel).text()).toContain("did not match its checksum");
    await button(panel, "Retry download").trigger("click");
    await flushPromises();
    expect(status(panel).text()).toContain("Not enough free disk space");
  });

  it("asks before removing a downloaded model", async () => {
    api.fetchSpeechModels.mockResolvedValue(
      models({ state: "ready", received: 200 * MB }),
    );
    api.removeSpeechModel.mockResolvedValue(models());
    const panel = mountPanel({ engine: "moonshine" });
    await flushPromises();
    expect(status(panel).text()).toContain("Downloaded and verified.");
    await button(panel, "Remove model").trigger("click");
    expect(api.removeSpeechModel).not.toHaveBeenCalled();
    await button(panel, "Keep").trigger("click");
    expect(status(panel).text()).toContain("Remove model");
    await button(panel, "Remove model").trigger("click");
    expect(status(panel).text()).toContain("Delete 200 MB from this device?");
    await button(panel, "Remove").trigger("click");
    await flushPromises();
    expect(api.removeSpeechModel).toHaveBeenCalledWith("moonshine-base");
    expect(status(panel).text()).toContain("Not downloaded.");
  });

  it("reports an unreachable model list without blocking the panel", async () => {
    api.fetchSpeechModels.mockRejectedValue(new Error("offline"));
    const panel = mountPanel({ engine: "moonshine" });
    await flushPromises();
    expect(status(panel).text()).toContain("The speech model request failed");
    expect(
      panel.get('[data-test="save-transcription"]').attributes("disabled"),
    ).toBeUndefined();
  });

  it("stops polling when unmounted", async () => {
    vi.useFakeTimers();
    api.fetchSpeechModels.mockResolvedValue(
      models({ state: "downloading", received: MB }),
    );
    const panel = mountPanel({ engine: "moonshine" });
    await flushPromises();
    const calls = api.fetchSpeechModels.mock.calls.length;
    panel.unmount();
    await vi.advanceTimersByTimeAsync(5000);
    expect(api.fetchSpeechModels.mock.calls.length).toBe(calls);
  });
});
