import { createApp } from "vue";
import { createPinia } from "pinia";
import { VueQueryPlugin } from "@tanstack/vue-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { queryClient } from "../setupTests";
import { usePlaygroundStore } from "@/stores/playground";
import type { Dataset } from "@/api/playground";

const api = vi.hoisted(() => ({
  listDatasets: vi.fn(),
  getDataset: vi.fn(),
  updateDataset: vi.fn(),
  deleteDataset: vi.fn(),
  createDataset: vi.fn(),
  listExperimentRuns: vi.fn(),
}));
vi.mock("@/api/playground", () => api);
const item = { id: "fixture", name: "demo", createdAt: "today", tags: [] };
const row = { id: "a", inputs: { question: "red" } };
function pending<T>() {
  let resolve!: (result: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}
describe("playground records", () => {
  beforeEach(() => {
    vi.resetAllMocks();
    createApp({}).use(createPinia()).use(VueQueryPlugin, { queryClient });
    api.listDatasets.mockResolvedValue([item]);
    api.getDataset.mockResolvedValue({ ...item, rows: [row] });
  });
  it("joins list and detail reads and evicts rows after a deletion", async () => {
    const store = usePlaygroundStore();
    await Promise.all([store.loadDatasets(), store.loadDatasets()]);
    expect(api.listDatasets).toHaveBeenCalledTimes(1);
    await Promise.all([
      store.ensureDataset(item.id),
      store.ensureDataset(item.id),
    ]);
    expect(api.getDataset).toHaveBeenCalledTimes(1);
    api.listDatasets.mockResolvedValueOnce([]);
    await store.loadDatasets();
    api.getDataset.mockRejectedValueOnce(new Error("gone"));
    expect(await store.ensureDataset(item.id)).toBeNull();
  });
  it("ignores a stale detail after save and a stale list after delete", async () => {
    const store = usePlaygroundStore();
    await store.loadDatasets();
    const detail = pending<Dataset>();
    api.getDataset.mockReturnValueOnce(detail.promise);
    const reading = store.ensureDataset(item.id);
    const update = { ...item, name: "changed", rows: [] };
    api.updateDataset.mockResolvedValueOnce(update);
    await store.saveDataset(item.id, update, []);
    detail.resolve({ ...item, rows: [row] });
    await reading;
    expect(await store.ensureDataset(item.id)).toMatchObject(update);
    const listing = pending<Dataset[]>();
    api.listDatasets.mockReturnValueOnce(listing.promise);
    const waiting = store.loadDatasets();
    await store.removeDataset(item.id);
    listing.resolve([item]);
    await waiting;
    expect(store.datasets).toEqual([]);
  });
  it("keeps a usable record after a failed refresh and clears the error on retry", async () => {
    const store = usePlaygroundStore();
    await store.loadDatasets();
    api.listDatasets.mockRejectedValueOnce(new Error("private path"));
    await store.loadDatasets();
    expect(store.datasets).toEqual([item]);
    expect(store.datasetsError).toBe("Failed to load datasets.");
    await store.loadDatasets();
    expect(store.datasetsError).toBeNull();
  });
  it("polls only the latest run list and stops polling when disposed", async () => {
    vi.useFakeTimers();
    const store = usePlaygroundStore();
    const old = pending<unknown[]>();
    api.listExperimentRuns
      .mockReturnValueOnce(old.promise)
      .mockResolvedValue([{ id: "new", status: "running" }]);
    const first = store.refreshExperimentRuns("e");
    await store.refreshExperimentRuns("e");
    old.resolve([{ id: "old", status: "running" }]);
    await first;
    expect(store.runsByExperiment.e[0].id).toBe("new");
    store.$dispose();
    await vi.advanceTimersByTimeAsync(2100);
    expect(api.listExperimentRuns).toHaveBeenCalledTimes(2);
  });
});
