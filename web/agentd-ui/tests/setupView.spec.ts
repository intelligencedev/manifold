import { describe, it, expect, vi, beforeEach } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";

// vi.mock factories are hoisted, so shared spies must live on vi.hoisted state.
const { replace, markSetupComplete } = vi.hoisted(() => ({
  replace: vi.fn(),
  markSetupComplete: vi.fn(),
}));

const currentRoute = vi.hoisted(() => ({
  value: { query: {} as Record<string, string> },
}));
vi.mock("vue-router", () => ({ useRouter: () => ({ replace, currentRoute }) }));
vi.mock("@/router/index", () => ({
  markSetupComplete,
  default: { replace },
}));

vi.mock("@/api/client", () => ({
  fetchSetupStatus: vi.fn(async () => ({ ready: false, provider: "openai" })),
  completeSetup: vi.fn(async () => ({ ready: true })),
  fetchSetupModels: vi.fn(async () => ["alpha", "beta"]),
  cancelProviderOAuth: vi.fn(),
  startProviderOAuth: vi.fn(),
  fetchProviderOAuthStatus: vi.fn(),
}));

import SetupView from "@/views/SetupView.vue";
import {
  completeSetup,
  fetchSetupStatus,
  fetchSetupModels,
} from "@/api/client";

describe("SetupView", () => {
  beforeEach(() => vi.clearAllMocks());

  // Completing onboarding previously left the router guard's cached state at
  // "not ready", so the app bounced back to setup until it was restarted.
  it("clears the cached setup guard and navigates to chat on success", async () => {
    const wrapper = mount(SetupView);
    await flushPromises();

    await wrapper.find("#api-key").setValue("sk-test-123");
    await wrapper.find("form").trigger("submit");
    await flushPromises();

    expect(completeSetup).toHaveBeenCalled();
    expect(markSetupComplete).toHaveBeenCalled();
    expect(replace).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain("Change provider");
    expect(wrapper.text()).toContain("Diagnostics");
    await wrapper.get('[data-testid="start-chat"]').trigger("click");
    expect(replace).toHaveBeenCalledWith({ name: "chat" });
    wrapper.unmount();
  });
});

it("protects a configured offline install from resubmission and permits retry", async () => {
  vi.mocked(fetchSetupStatus).mockRejectedValueOnce(new Error("private-path"));
  const w = mount(SetupView);
  await flushPromises();
  expect(w.find("form").exists()).toBe(false);
  expect(w.text()).not.toContain("private-path");
  expect(w.text()).toContain("Diagnostics");
  await w.get('[data-testid="retry-setup"]').trigger("click");
  await flushPromises();
  expect(w.find("form").exists()).toBe(true);
  w.unmount();
});

it("clears credentials, consent and stale models when destinations change", async () => {
  const w = mount(SetupView);
  await flushPromises();
  await w.get("#api-key").setValue("synthetic-secret");
  await w.get("#provider").setValue("local");
  expect((w.get("#api-key").element as HTMLInputElement).value).toBe("");
  await w.get("#base-url").setValue("http://localhost:8123/v1");
  await w.get("#api-key").setValue("new-key");
  await w.get('[data-testid="list-models"]').trigger("click");
  await flushPromises();
  expect(fetchSetupModels).toHaveBeenCalled();
  expect(w.findAll("datalist option")).toHaveLength(2);
  await w.get("#base-url").setValue("http://localhost:8124/v1");
  expect((w.get("#api-key").element as HTMLInputElement).value).toBe("");
  expect(w.findAll("datalist option")).toHaveLength(0);
  await w.get("#provider").setValue("openai-account");
  expect(w.find("#api-key").exists()).toBe(false);
  expect(w.find("#base-url").exists()).toBe(false);
  w.unmount();
});

it("requires express consent before an inference probe and resets it on model edit", async () => {
  const w = mount(SetupView);
  await flushPromises();
  vi.mocked(completeSetup).mockRejectedValueOnce({
    response: { data: { inferenceRequired: true, error: "No catalog" } },
  });
  await w.get("#api-key").setValue("fixture");
  await w.get("form").trigger("submit");
  await flushPromises();
  expect(vi.mocked(completeSetup).mock.calls.at(-1)?.[0].allowInference).toBe(
    false,
  );
  expect(w.text()).toContain("charge");
  await w.get("#allow-inference").setValue(true);
  await w.get("#model").setValue("other");
  expect((w.get("#allow-inference").element as HTMLInputElement).checked).toBe(
    false,
  );
  await w.get("#allow-inference").setValue(true);
  await w.get("form").trigger("submit");
  await flushPromises();
  expect(vi.mocked(completeSetup).mock.calls.at(-1)?.[0].allowInference).toBe(
    true,
  );
  w.unmount();
});

it("ignores a late result after cancellation", async () => {
  const w = mount(SetupView);
  await flushPromises();
  let finish!: (m: string[]) => void;
  vi.mocked(fetchSetupModels).mockReturnValueOnce(
    new Promise((resolve) => {
      finish = resolve;
    }),
  );
  await w.get("#api-key").setValue("fixture");
  await w.get('[data-testid="list-models"]').trigger("click");
  const signal = vi.mocked(fetchSetupModels).mock.calls.at(-1)?.[1];
  await w.get('[data-testid="cancel-check"]').trigger("click");
  expect(signal?.aborted).toBe(true);
  finish(["stale"]);
  await flushPromises();
  expect(w.findAll("datalist option")).toHaveLength(0);
  w.unmount();
});

it("replaces an existing provider only at its displayed revision", async () => {
  currentRoute.value.query.change = "provider";
  vi.mocked(fetchSetupStatus).mockResolvedValueOnce({
    ready: true,
    provider: "local",
    endpoint: "http://localhost:8181/v1",
    model: "local-model",
    revision: 7,
  } as Awaited<ReturnType<typeof fetchSetupStatus>>);
  const w = mount(SetupView);
  await flushPromises();
  expect(w.get("h1").text()).toBe("Change provider");
  expect((w.get("#base-url").element as HTMLInputElement).value).toBe(
    "http://localhost:8181/v1",
  );
  await w.get("form").trigger("submit");
  await flushPromises();
  expect(vi.mocked(completeSetup).mock.calls.at(-1)?.[0].expectedRevision).toBe(
    7,
  );
  delete currentRoute.value.query.change;
  w.unmount();
});

it("keeps the verified destination for repair and rejects inconsistent success", async () => {
  vi.clearAllMocks();
  vi.mocked(fetchSetupStatus).mockResolvedValueOnce({
    ready: false,
    state: "repair_required",
    verified: true,
    revision: 9,
    provider: "openai",
    model: "saved",
  } as Awaited<ReturnType<typeof fetchSetupStatus>>);
  const w = mount(SetupView);
  await flushPromises();
  expect(w.get("h1").text()).toBe("Reconnect provider");
  expect((w.get("#api-key").element as HTMLInputElement).value).toBe("");
  vi.mocked(completeSetup).mockResolvedValueOnce({
    ready: true,
    state: "repair_required",
  } as Awaited<ReturnType<typeof completeSetup>>);
  await w.get("#api-key").setValue("fixture");
  await w.get("form").trigger("submit");
  await flushPromises();
  expect(completeSetup).toHaveBeenCalledWith(
    expect.objectContaining({ model: "saved", expectedRevision: 9 }),
    expect.anything(),
  );
  expect(markSetupComplete).not.toHaveBeenCalled();
  expect(w.text()).toContain("Setup did not complete");
  w.unmount();
});

it("keeps the previous key out of the page and revokes consent on edits", async () => {
  vi.clearAllMocks();
  currentRoute.value.query.change = "provider";
  vi.mocked(fetchSetupStatus).mockResolvedValueOnce({
    ready: true,
    provider: "openai",
    legacyKey: true,
    endpoint: "https://api.openai.com/v1",
    model: "fixture",
    revision: 4,
  } as Awaited<ReturnType<typeof fetchSetupStatus>>);
  const w = mount(SetupView);
  delete currentRoute.value.query.change;
  await flushPromises();
  const check = () => w.get("#reuse-previous-key");
  expect(w.findAll("#reuse-previous-key")).toHaveLength(1);
  expect((check().element as HTMLInputElement).checked).toBe(false);
  await check().setValue(true);
  expect(w.get("#api-key").attributes("disabled")).toBeDefined();
  expect(
    w.get('[data-testid="list-models"]').attributes("disabled"),
  ).toBeDefined();
  await w.get("#model").setValue("changed");
  expect(w.find("#reuse-previous-key").exists()).toBe(false);
  expect(w.get("#api-key").attributes("disabled")).toBeUndefined();
  await w.get("form").trigger("submit");
  expect(completeSetup).not.toHaveBeenCalled();
  await w.get("#model").setValue("fixture");
  expect((check().element as HTMLInputElement).checked).toBe(false);
  await check().setValue(true);
  await w.get("form").trigger("submit");
  await flushPromises();
  expect(completeSetup).toHaveBeenCalledWith(
    expect.objectContaining({
      expectedRevision: 4,
      useLegacyKey: true,
      apiKey: "",
      baseUrl: "https://api.openai.com/v1",
      model: "fixture",
    }),
    expect.anything(),
  );
  w.unmount();
});

it("explains why model lookup is unavailable before a key is entered", async () => {
  const w = mount(SetupView);
  await flushPromises();
  const button = () => w.get('[data-testid="list-models"]');
  expect(button().attributes("disabled")).toBeDefined();
  expect(w.get('[data-testid="list-models-hint"]').text()).toContain(
    "Enter the API key",
  );
  expect(button().attributes("aria-describedby")).toBe("list-models-hint");
  await w.get("#api-key").setValue("sk-test-123");
  expect(button().attributes("disabled")).toBeUndefined();
  expect(w.find('[data-testid="list-models-hint"]').exists()).toBe(false);
  w.unmount();
});

// llama.cpp lists its one loaded file under a long path and answers to any
// name, so a typed short name used to fail verification with no visible way
// to pick the listed model.
it("uses the only listed model of a keyless local server", async () => {
  const listed = "F:\\models\\fixture-00001-of-00002.gguf";
  vi.mocked(fetchSetupModels).mockResolvedValueOnce([listed]);
  const w = mount(SetupView);
  await flushPromises();
  await w.get("#provider").setValue("llamacpp");
  await w.get("#base-url").setValue("http://192.0.2.7:8080/v1");
  await w.get("#model").setValue("fixture-short");
  await w.get('[data-testid="list-models"]').trigger("click");
  await flushPromises();
  expect(fetchSetupModels).toHaveBeenCalledWith(
    expect.objectContaining({ provider: "llamacpp", apiKey: "" }),
    expect.anything(),
  );
  expect((w.get("#model").element as HTMLInputElement).value).toBe(listed);
  const choice = w.get('[data-testid="found-models"] button');
  expect(choice.text()).toBe(listed);
  expect(choice.attributes("aria-pressed")).toBe("true");
  w.unmount();
});

it("shows found models as choices and keeps a typed name that is listed", async () => {
  const w = mount(SetupView);
  await flushPromises();
  await w.get("#api-key").setValue("sk-test-123");
  await w.get("#model").setValue("beta");
  await w.get('[data-testid="list-models"]').trigger("click");
  await flushPromises();
  const choices = w.findAll('[data-testid="found-models"] button');
  expect(choices.map((c) => c.text())).toEqual(["alpha", "beta"]);
  expect((w.get("#model").element as HTMLInputElement).value).toBe("beta");
  await choices[0].trigger("click");
  expect((w.get("#model").element as HTMLInputElement).value).toBe("alpha");
  expect(choices[0].attributes("aria-pressed")).toBe("true");
  w.unmount();
});

// macOS capitalized a typed model ID ("qwen…" became "Qwen…"), which the
// server then reported as an unknown model.
it("leaves typed model IDs and addresses exactly as entered", async () => {
  const w = mount(SetupView);
  await flushPromises();
  for (const id of ["#model", "#base-url"]) {
    const input = w.get(id);
    expect(input.attributes("autocapitalize")).toBe("off");
    expect(input.attributes("autocorrect")).toBe("off");
    expect(input.attributes("spellcheck")).toBe("false");
  }
  w.unmount();
});

// Verify and save used to stay disabled with no explanation when a key
// provider had no key, so clicking it appeared to do nothing.
it("explains why Verify and save is disabled", async () => {
  const w = mount(SetupView);
  await flushPromises();
  const submit = () => w.get('button[type="submit"]');
  const hint = () => w.find('[data-testid="submit-hint"]');
  expect(submit().attributes("disabled")).toBeDefined();
  expect(hint().text()).toContain("Enter the API key to verify and save");
  expect(submit().attributes("aria-describedby")).toBe("submit-hint");

  await w.get("#api-key").setValue("sk-test-123");
  await w.get("#model").setValue("");
  expect(hint().text()).toBe("Enter a model ID to verify and save.");

  await w.get("#provider").setValue("local");
  await w.get("#model").setValue("test-model");
  expect(hint().text()).toBe(
    "Enter the server's base URL to verify and save.",
  );
  await w.get("#base-url").setValue("http://localhost:8080/v1");
  expect(submit().attributes("disabled")).toBeUndefined();
  expect(hint().exists()).toBe(false);
  expect(submit().attributes("aria-describedby")).toBeUndefined();
  w.unmount();
});
