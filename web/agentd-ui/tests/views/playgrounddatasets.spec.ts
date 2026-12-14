import { fireEvent, render } from "@testing-library/vue";
import { describe, expect, it, vi } from "vitest";
import PlaygroundDatasetsView from "@/views/playground/PlaygroundDatasetsView.vue";

import { PlaygroundExports } from "@/lib/native";
import { usePlaygroundStore } from "@/stores/playground";
const catalog = vi.hoisted(() => ({ list: vi.fn(), detail: vi.fn() }));
vi.mock("@/api/playground", () => ({
  createPrompt: async (payload: any) => payload,
  getPrompt: async (id: string) => ({ id, name: "Prompt", createdAt: "" }),
  deletePrompt: async () => {},
  createPromptVersion: async (_id: string, payload: any) => payload,
  listPrompts: async () => [],
  listPromptVersions: async () => [],
  createDataset: async (payload: any) => ({
    id: "dataset-1",
    name: payload.dataset.name,
    rows: payload.rows,
    createdAt: "2026-05-19T00:00:00Z",
  }),
  updateDataset: async (id: string, payload: any) => ({
    id,
    name: payload.dataset.name,
    rows: payload.rows,
    createdAt: "2026-05-19T00:00:00Z",
  }),
  getDataset: catalog.detail,
  deleteDataset: async () => {},
  listDatasets: catalog.list,
  listExperiments: async () => [],
  createExperiment: async (spec: any) => spec,
  getExperiment: async (id: string) => ({
    id,
    name: "Experiment",
    datasetId: "dataset-1",
    variants: [],
    createdAt: "2026-05-19T00:00:00Z",
  }),
  deleteExperiment: async () => {},
  startExperimentRun: async () => ({
    id: "run-1",
    experimentId: "experiment-1",
    plan: { shards: [] },
    status: "completed",
    createdAt: "2026-05-19T00:00:00Z",
  }),
  listExperimentRuns: async () => [],
  listRunResults: async () => [],
}));

describe("PlaygroundDatasetsView", () => {
  it("shows a validation error when an imported dataset file is invalid", async () => {
    catalog.list.mockResolvedValueOnce([]);
    const { findByLabelText, findByRole, findByText } = render(
      PlaygroundDatasetsView,
    );

    await fireEvent.click(
      await findByRole("button", { name: /Upload your first dataset/i }),
    );

    const input = (await findByLabelText(/Import file/)) as HTMLInputElement;
    const file = new File(["id\nrow-1"], "bad.csv", { type: "text/csv" });

    Object.defineProperty(input, "files", { value: [file] });
    await fireEvent.update(input);

    expect(await findByText(/Row 1 must include inputs/)).toBeInTheDocument();
  });

  it("imports a JSON rows file into the local draft", async () => {
    catalog.list.mockResolvedValueOnce([]);
    const view = render(PlaygroundDatasetsView);
    await fireEvent.click(
      await view.findByRole("button", { name: /Upload your first dataset/i }),
    );
    const input = await view.findByLabelText(/Import file/);
    const file = new File(
      ['[{"id":"sample","inputs":{"text":"roundtrip"}}]'],
      "dataset.json",
      { type: "application/json" },
    );
    Object.defineProperty(input, "files", { value: [file] });
    await fireEvent.update(input);
    expect(
      await view.findByText("Imported 1 row from dataset.json."),
    ).toBeInTheDocument();
    expect(
      (
        (await view.findByLabelText(
          /Rows \(normalized JSON/,
        )) as HTMLTextAreaElement
      ).value,
    ).toContain("roundtrip");
    expect(usePlaygroundStore().datasetCount).toBe(0);
  });

  it("pages the preview but saves all rows and closes a deleted selection", async () => {
    const item = {
      id: "demo",
      name: "Example",
      createdAt: "2026-05-19T00:00:00Z",
    };
    const rows = Array.from({ length: 51 }, (_, i) => ({
      id: String(i),
      inputs: { message: "row-" + i },
    }));
    catalog.list.mockResolvedValueOnce([item]).mockResolvedValueOnce([]);
    catalog.detail.mockResolvedValueOnce({ ...item, rows });
    const view = render(PlaygroundDatasetsView);
    await fireEvent.click(
      await view.findByRole("button", { name: "Open dataset Example" }),
    );
    expect(await view.findByText(/row-0/)).toBeInTheDocument();
    expect(view.queryByText(/row-50/)).toBeNull();
    await fireEvent.click(
      await view.findByRole("button", { name: "Next rows" }),
    );
    expect(await view.findByText(/row-50/)).toBeInTheDocument();
    expect(view.queryByText(/row-0/)).toBeNull();
    const save = vi.mocked(PlaygroundExports.Save);
    save.mockResolvedValueOnce(true);
    await fireEvent.click(
      await view.findByRole("button", { name: "Export rows" }),
    );
    expect(save.mock.calls[0][0]).toBe("dataset.json");
    expect(JSON.parse(save.mock.calls[0][1])).toEqual(rows);
    await usePlaygroundStore().loadDatasets();
    expect(
      await view.findByRole("button", { name: /Upload your first dataset/i }),
    ).toBeInTheDocument();
  });
});
