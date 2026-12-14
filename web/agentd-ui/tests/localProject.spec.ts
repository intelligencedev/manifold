import { afterEach, expect, it, vi } from "vitest";
import { resetNative } from "./support/native";
import { getUserPreferences, setActiveProject } from "@/api/client";
import { fetchCurrentUser } from "@/api/account";
const { get, put, post } = vi.hoisted(() => ({
  get: vi.fn(),
  put: vi.fn(),
  post: vi.fn(),
}));
vi.mock("@/api/clientCore", () => ({
  apiClient: { get, put, post },
  baseURL: "/api",
}));
afterEach(() => resetNative("web"));
it("uses the local selection and never looks up an account on desktop", async () => {
  resetNative("desktop");
  get.mockResolvedValue({ data: { activeProjectId: "work" } });
  expect(await fetchCurrentUser()).toBeNull();
  expect(get).not.toHaveBeenCalled();
  expect(await getUserPreferences()).toEqual({ activeProjectId: "work" });
  expect(get).toHaveBeenCalledWith("/settings/active-project");
  await setActiveProject("work");
  expect(put).toHaveBeenCalledWith("/settings/active-project", {
    activeProjectId: "work",
  });
  expect(post).not.toHaveBeenCalled();
});
