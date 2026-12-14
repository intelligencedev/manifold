import { mount, flushPromises } from "@vue/test-utils";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import ProviderAccounts from "@/components/settings/ProviderAccounts.vue";
const api = vi.hoisted(() => ({
  fetchProviderOAuthAccounts: vi.fn(),
  startProviderOAuth: vi.fn(),
  fetchProviderOAuthStatus: vi.fn(),
  cancelProviderOAuth: vi.fn(),
  signOutProviderOAuth: vi.fn(),
}));
const open = vi.hoisted(() => vi.fn());
vi.mock("@/api/client", () => api);
vi.mock("@/lib/providerSignIn", () => ({ openProviderSignIn: open }));
const account = {
  provider: "openai-account",
  signed_in: true,
  email: "member@example.invalid",
};
beforeEach(() => {
  vi.useFakeTimers();
  api.fetchProviderOAuthAccounts.mockResolvedValue([]);
  api.startProviderOAuth.mockResolvedValue({
    id: "flow",
    provider: "openai-account",
    auth_url: "https://auth.openai.com/oauth/authorize",
    expires_at: new Date(Date.now() + 60000).toISOString(),
  });
  api.fetchProviderOAuthStatus.mockResolvedValue({
    id: "flow",
    state: "pending",
  });
  api.cancelProviderOAuth.mockResolvedValue(undefined);
});
afterEach(() => {
  vi.useRealTimers();
  vi.resetAllMocks();
});
it("serializes login and polling, then refreshes and signs out once", async () => {
  const panel = mount(ProviderAccounts);
  await panel.vm.$nextTick();
  expect(panel.text()).toContain("Loading");
  await flushPromises();
  const btn = panel.findAll("button").find((b) => b.text() === "Connect")!;
  await Promise.all([btn.trigger("click"), btn.trigger("click")]);
  await flushPromises();
  expect(api.startProviderOAuth).toHaveBeenCalledOnce();
  expect(open).toHaveBeenCalledOnce();
  api.fetchProviderOAuthAccounts.mockResolvedValueOnce([account]);
  api.fetchProviderOAuthStatus.mockResolvedValueOnce({
    id: "flow",
    state: "complete",
    status: account,
  });
  await vi.advanceTimersByTimeAsync(1600);
  await flushPromises();
  expect(panel.text()).toContain(account.email);
  const off = panel.findAll("button").find((b) => b.text() === "Sign out")!;
  await Promise.all([off.trigger("click"), off.trigger("click")]);
  await flushPromises();
  expect(api.signOutProviderOAuth).toHaveBeenCalledTimes(1);
  expect(panel.text()).not.toContain(account.email);
  panel.unmount();
  expect(vi.getTimerCount()).toBe(0);
});
it("cancels a late flow without opening a browser", async () => {
  let resolve!: (v: unknown) => void;
  api.startProviderOAuth.mockReturnValueOnce(
    new Promise((r) => {
      resolve = r;
    }),
  );
  const panel = mount(ProviderAccounts);
  await flushPromises();
  await panel.findAll("button")[1]!.trigger("click");
  panel.unmount();
  resolve({ id: "late", auth_url: "secret" });
  await flushPromises();
  expect(open).not.toHaveBeenCalled();
  expect(api.cancelProviderOAuth).toHaveBeenCalledWith("late");
});
it("keeps private errors out of the UI, offers retry and stops the pending flow", async () => {
  api.fetchProviderOAuthAccounts.mockRejectedValueOnce(new Error("secret"));
  const panel = mount(ProviderAccounts);
  await flushPromises();
  expect(panel.text()).toContain("Unable to load");
  await panel.get("button").trigger("click");
  await flushPromises();
  open.mockRejectedValueOnce(new Error("secret"));
  await panel.findAll("button")[1]!.trigger("click");
  await flushPromises();
  expect(panel.text()).toContain("Unable to start");
  expect(panel.text()).not.toContain("secret");
  expect(api.cancelProviderOAuth).toHaveBeenCalledWith("flow");
  await panel.findAll("button")[1]!.trigger("click");
  await flushPromises();
  panel.unmount();
  expect(api.cancelProviderOAuth).toHaveBeenCalledTimes(2);
  expect(vi.getTimerCount()).toBe(0);
});
it("expires a stalled status request and ignores delayed success", async () => {
  let deliver!: (value: unknown) => void;
  api.fetchProviderOAuthStatus.mockReturnValueOnce(
    new Promise((resolve) => {
      deliver = resolve;
    }),
  );
  const panel = mount(ProviderAccounts);
  await flushPromises();
  await panel.findAll("button")[1]!.trigger("click");
  await flushPromises();
  await vi.advanceTimersByTimeAsync(61000);
  expect(api.fetchProviderOAuthStatus).toHaveBeenCalledOnce();
  expect(panel.text()).toContain("timed out");
  deliver({ id: "flow", state: "complete", status: account });
  await flushPromises();
  expect(api.fetchProviderOAuthAccounts).toHaveBeenCalledOnce();
  panel.unmount();
});

it("shows recovery for an incomplete account response", async () => {
  api.fetchProviderOAuthAccounts.mockResolvedValueOnce(undefined);
  const panel = mount(ProviderAccounts);
  await flushPromises();
  expect(panel.text()).toContain("Unable to load");
  panel.unmount();
});
