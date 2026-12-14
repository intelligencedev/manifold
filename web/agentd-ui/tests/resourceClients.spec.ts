import { afterEach, expect, it, vi } from "vitest";
import { apiClient } from "@/api/clientCore";
import { fetchToolCatalog } from "@/api/tools";
import { fetchCurrentUser } from "@/api/account";
import {
  deleteWorkflow,
  getWorkflow,
  saveWorkflow,
  streamRunEvents,
  WarppValidationError,
} from "@/api/warpp";
import { streamCodeQARunEvents } from "@/api/codeqa";

afterEach(() => vi.restoreAllMocks());
it("uses the shared client for account and catalog requests", async () => {
  const get = vi
    .spyOn(apiClient, "get")
    .mockResolvedValueOnce({ data: [{ name: "read" }] })
    .mockResolvedValueOnce({ data: { name: "test" } });
  expect(await fetchToolCatalog()).toEqual([{ name: "read" }]);
  expect(await fetchCurrentUser()).toEqual({ name: "test" });
  expect(get.mock.calls.map(([url]) => url)).toEqual(["/tools/catalog", "/me"]);
  expect(apiClient.defaults.withCredentials).toBe(true);
  expect(apiClient.defaults.timeout).toBe(30000);
});
it("accepts an empty deletion and preserves encoded workflow IDs", async () => {
  const get = vi
    .spyOn(apiClient, "get")
    .mockResolvedValue({ data: { id: "a/b" } });
  const del = vi.spyOn(apiClient, "delete").mockResolvedValue({ status: 204 });
  await getWorkflow("a/b");
  await expect(deleteWorkflow("a/b")).resolves.toBeUndefined();
  expect(get.mock.calls[0][0]).toBe("/warpp/workflows/a%2Fb");
  expect(del.mock.calls[0][0]).toBe("/warpp/workflows/a%2Fb");
});
it("preserves workflow validation diagnostics only on a structured 400", async () => {
  const diagnostics = [{ message: "incomplete" }];
  const error = {
    isAxiosError: true,
    response: { status: 400, data: { diagnostics } },
  };
  const put = vi.spyOn(apiClient, "put").mockRejectedValueOnce(error);
  const payload = {} as Parameters<typeof saveWorkflow>[1];
  await expect(saveWorkflow("a", payload)).rejects.toMatchObject({
    name: WarppValidationError.name,
    diagnostics,
  });
  const timeout = new Error("timeout");
  put.mockRejectedValueOnce(timeout);
  await expect(saveWorkflow("a", payload)).rejects.toBe(timeout);
});
it.each(["warpp", "codeqa"])(
  "closes %s once on terminal, error or disposal",
  (kind) => {
    for (const reason of ["terminal", "error", "dispose"]) {
      const source = { close: vi.fn(), onmessage: vi.fn(), onerror: vi.fn() };
      vi.stubGlobal(
        "EventSource",
        class {
          constructor() {
            return source;
          }
        },
      );
      const event = vi.fn(),
        done = vi.fn();
      const close =
        kind === "warpp"
          ? streamRunEvents("id", event, done)
          : streamCodeQARunEvents("id", event, done);
      if (reason === "terminal")
        source.onmessage({ data: '{"type":"run_completed"}' });
      if (reason === "error") source.onerror(new Event("error"));
      if (reason === "dispose") close();
      expect(source.close).toHaveBeenCalledTimes(1);
      close();
      source.onerror(new Event("error"));
      expect(source.close).toHaveBeenCalledTimes(1);
      expect(done).toHaveBeenCalledTimes(
        reason === "error" || (kind === "warpp" && reason === "terminal")
          ? 1
          : 0,
      );
    }
  },
);
