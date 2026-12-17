import { beforeEach, describe, expect, it, vi } from "vitest";

const client = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  delete: vi.fn(),
}));
vi.mock("@/api/clientCore", () => ({ apiClient: client }));

import {
  cancelSpeechModel,
  downloadSpeechModel,
  fetchSpeechModels,
  normalizeSpeechModels,
  removeSpeechModel,
  speechModelError,
} from "@/api/speechModels";

const payload = {
  directory: "/profile/speech",
  models: [
    {
      id: "moonshine-base",
      name: "Base",
      state: "ready",
      received: 5,
      total: 5,
    },
  ],
};

beforeEach(() => {
  for (const fn of Object.values(client)) {
    fn.mockReset();
    fn.mockResolvedValue({ data: payload });
  }
});

describe("speech models api", () => {
  it("uses the private settings route with model and action parameters", async () => {
    await fetchSpeechModels();
    expect(client.get).toHaveBeenCalledWith("/stt/models");
    await downloadSpeechModel("moonshine-tiny");
    expect(client.post).toHaveBeenCalledWith("/stt/models", null, {
      params: { model: "moonshine-tiny" },
    });
    await cancelSpeechModel("moonshine-tiny");
    expect(client.delete).toHaveBeenLastCalledWith("/stt/models", {
      params: { model: "moonshine-tiny", action: "cancel" },
    });
    const result = await removeSpeechModel("moonshine-tiny");
    expect(client.delete).toHaveBeenLastCalledWith("/stt/models", {
      params: { model: "moonshine-tiny", action: "remove" },
    });
    expect(result.models[0].state).toBe("ready");
  });

  it("normalizes unexpected server data", () => {
    expect(normalizeSpeechModels(null)).toEqual({ directory: "", models: [] });
    expect(
      normalizeSpeechModels({
        directory: 3,
        models: [
          null,
          { id: "" },
          { id: "x", state: "exploded", received: -1, total: Number.NaN },
          { id: "y", name: "Y", state: "error", error: "Retry", total: 9 },
        ],
      }),
    ).toEqual({
      directory: "",
      models: [
        { id: "x", name: "x", state: "missing", received: 0, total: 0 },
        {
          id: "y",
          name: "Y",
          state: "error",
          received: 0,
          total: 9,
          error: "Retry",
        },
      ],
    });
  });

  it("prefers the server's message and falls back to a generic one", () => {
    expect(
      speechModelError({ response: { data: { error: "No space." } } }),
    ).toBe("No space.");
    expect(speechModelError(new Error("socket hang up"))).toMatch(
      /speech model request failed/,
    );
    expect(speechModelError({ response: { data: "<html>" } })).toMatch(
      /speech model request failed/,
    );
  });
});
