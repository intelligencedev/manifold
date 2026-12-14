import { describe, it, expect, vi, beforeEach } from "vitest";
import { mount, flushPromises } from "@vue/test-utils";

// vi.mock factories are hoisted, so shared spies must live on vi.hoisted state.
const { replace, markSetupComplete } = vi.hoisted(() => ({
  replace: vi.fn(),
  markSetupComplete: vi.fn(),
}));

vi.mock("vue-router", () => ({ useRouter: () => ({ replace }) }));
vi.mock("@/router/index", () => ({
  markSetupComplete,
  default: { replace },
}));

vi.mock("@/api/client", () => ({
  fetchSetupStatus: vi.fn(async () => ({ ready: false, provider: "openai" })),
  completeSetup: vi.fn(async () => ({ ready: true })),
}));

import SetupView from "@/views/SetupView.vue";
import { completeSetup, fetchSetupStatus } from "@/api/client";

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
    expect(replace).toHaveBeenCalledWith({ name: "chat" });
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
