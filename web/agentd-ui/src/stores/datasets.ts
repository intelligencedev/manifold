import { computed, onScopeDispose, type Ref } from "vue";
import { skipToken, useQuery, useQueryClient } from "@tanstack/vue-query";
import {
  type Dataset,
  type DatasetRow,
  createDataset,
  deleteDataset,
  getDataset,
  listDatasets,
  updateDataset,
} from "@/api/playground";

const root = ["playground", "datasets"] as const;
const catalogKey = [...root, "list"] as const;
const detailKey = (id: string) => [...root, "detail", id] as const;
type Fields = { name: string; description?: string; tags: string[] };
const local = { retry: false, networkMode: "always" } as const;

export function useSelectedDataset(id: Ref<string | null>) {
  const detail = useQuery<Dataset>({
    queryKey: computed(() => detailKey(id.value ?? "")),
    queryFn: skipToken,
    enabled: false,
  });
  return computed(() =>
    id.value && detail.data.value?.id === id.value ? detail.data.value : null,
  );
}

export function useDatasets() {
  const client = useQueryClient();
  const catalog = useQuery<Dataset[]>({
    queryKey: catalogKey,
    queryFn: skipToken,
    enabled: false,
  });
  const datasets = computed(() => catalog.data.value ?? []);
  const datasetsLoading = computed(() => catalog.isFetching.value);
  const datasetsError = computed(() =>
    catalog.isError.value ? "Failed to load datasets." : null,
  );
  let disposed = false;
  onScopeDispose(() => {
    disposed = true;
    client.removeQueries({ queryKey: root });
  });

  async function loadDatasets() {
    try {
      await client.fetchQuery({
        queryKey: catalogKey,
        queryFn: ({ signal }) => listDatasets(signal),
        ...local,
      });
      const items = client.getQueryData<Dataset[]>(catalogKey);
      if (disposed || !items) return;
      const ids = new Set(items.map((item) => item.id));
      client.removeQueries({
        queryKey: [...root, "detail"],
        predicate: (query) => !ids.has(String(query.queryKey.at(-1))),
      });
    } catch {
      // The observer publishes a safe error and retains the last good list.
    }
  }

  async function ensureDataset(
    id: string,
    options?: { force?: boolean },
  ): Promise<Dataset | null> {
    const queryKey = detailKey(id);
    if (options?.force) void client.cancelQueries({ queryKey, exact: true });
    try {
      return await client.fetchQuery({
        queryKey,
        queryFn: async ({ signal }) => {
          const data = await getDataset(id, signal);
          if (data.id !== id) throw new Error("Wrong dataset");
          return { ...data, rows: data.rows ?? [] };
        },
        staleTime: options?.force ? 0 : Infinity,
        ...local,
      });
    } catch {
      return null;
    }
  }

  // In-flight reads may predate the mutation even if they finish after it.
  function publish(id: string, record?: Dataset) {
    if (disposed) return;
    void client.cancelQueries({ queryKey: catalogKey, exact: true });
    const key = detailKey(id);
    if (record) {
      void client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData(key, record);
    } else {
      client.removeQueries({ queryKey: key, exact: true });
    }
    client.setQueryData<Dataset[]>(catalogKey, (items = []) => {
      if (!record) return items.filter((item) => item.id !== id);
      const summary = { ...record };
      delete summary.rows;
      return items.some((item) => item.id === id)
        ? items.map((item) => (item.id === id ? summary : item))
        : [summary, ...items];
    });
  }

  async function addDataset(dataset: Fields, rows: DatasetRow[]) {
    const data = await createDataset({ dataset, rows });
    publish(data.id, { ...data, rows: data.rows ?? rows });
  }
  async function removeDataset(id: string) {
    await deleteDataset(id);
    publish(id);
  }
  async function saveDataset(id: string, dataset: Fields, rows: DatasetRow[]) {
    const data = await updateDataset(id, { dataset: { ...dataset, id }, rows });
    if (data.id !== id) throw new Error("Wrong dataset");
    const saved = { ...data, rows: data.rows ?? rows };
    publish(id, saved);
    return saved;
  }
  return {
    datasets,
    datasetsLoading,
    datasetsError,
    loadDatasets,
    ensureDataset,
    addDataset,
    removeDataset,
    saveDataset,
  };
}
