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

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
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
  async (kind) => {
    for (const reason of ["terminal", "cancel", "error", "dispose"]) {
      const cancel = vi.fn();
      const stream = new ReadableStream({
        start(c) {
          if (reason === "error") {
            c.error(new Error("offline"));
            return;
          }
          const line = (type: string, id = "id", sequence = 1) =>
            "data: " +
            JSON.stringify({ type, run_id: id, sequence }) +
            "\r\n\r\n";
          const frame =
            line("run_started", "other") +
            line("run_started") +
            line("run_started") +
            line(
              reason === "cancel" ? "run_cancelled" : "run_completed",
              "id",
              2,
            ) +
            line("run_started", "id", 3);
          const bytes = new TextEncoder().encode(frame);
          c.enqueue(bytes.slice(0, 43));
          c.enqueue(bytes.slice(43));
        },
        cancel,
      });
      const request = vi.fn(
        async (_url: string, _init: RequestInit) => new Response(stream),
      );
      vi.stubGlobal("fetch", request);
      const event = vi.fn(),
        done = vi.fn();
      const close =
        kind === "warpp"
          ? streamRunEvents("id", event, done)
          : streamCodeQARunEvents("id", event, done);
      if (reason === "dispose") close();
      await vi.waitFor(() => expect(request).toHaveBeenCalledOnce());
      const [url, init] = request.mock.calls[0];
      expect(url).toBe("/api/" + kind + "/runs/id/events");
      await vi.waitFor(() => expect(init.signal?.aborted).toBe(true));
      close();
      const terminal = reason === "terminal" || reason === "cancel";
      expect(event).toHaveBeenCalledTimes(terminal ? 2 : 0);
      expect(done).toHaveBeenCalledTimes(
        reason === "error" || (kind === "warpp" && terminal) ? 1 : 0,
      );
      if (terminal) expect(cancel).toHaveBeenCalledOnce();
    }
  },
);
